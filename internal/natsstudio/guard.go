package natsstudio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

var needBackup = errors.New("backup-required")
var unsupported = errors.New("unsupported")
var unsafePeer = errors.New("unsafe-peer")

// The receipt exists only on this connection. A replacement archive, a
// recreated stream or any change in its reported state invalidates the plan.
type streamStamp struct {
	Name    string
	Created string
	Storage string
	State   string
	Config  string
}
type backupReceipt struct {
	file, sum string
	stamp     streamStamp
	// Only consumers that stood still while the snapshot was taken.
	consumers map[string]string
}

const maxConsumerPages = 32

// Acks do not always change the stream's own state, so consumer positions are
// compared on their own. Timestamps and waiting pulls are left out: they move
// without any progress.
func (s *session) positions(ctx context.Context, stream string) (map[string]string, error) {
	all := map[string]string{}
	for page := 0; page < maxConsumerPages; page++ {
		d, e := s.api(ctx, "CONSUMER.LIST."+stream, map[string]int{"offset": len(all)})
		if e != nil {
			return nil, e
		}
		var list struct {
			Total     *int
			Missing   []string
			Consumers []json.RawMessage
		}
		if json.Unmarshal(d, &list) != nil || list.Total == nil || len(list.Missing) > 0 {
			return nil, invalid
		}
		for _, raw := range list.Consumers {
			name, pos, e := consumerPosition(raw)
			if e != nil {
				return nil, e
			}
			if _, twice := all[name]; twice {
				return nil, changed
			}
			all[name] = pos
		}
		if len(all) == *list.Total {
			return all, nil
		}
		if len(list.Consumers) == 0 || len(all) > *list.Total {
			return nil, changed
		}
	}
	return nil, limit
}

func consumerPosition(raw json.RawMessage) (string, string, error) {
	type pair struct {
		Consumer *uint64 `json:"consumer_seq"`
		Stream   *uint64 `json:"stream_seq"`
	}
	var v struct {
		Name        string          `json:"name"`
		Created     string          `json:"created"`
		Config      json.RawMessage `json:"config"`
		Delivered   pair            `json:"delivered"`
		AckFloor    pair            `json:"ack_floor"`
		AckPending  uint64          `json:"num_ack_pending"`
		Redelivered uint64          `json:"num_redelivered"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Name == "" || v.Created == "" || len(v.Config) == 0 ||
		v.Delivered.Consumer == nil || v.Delivered.Stream == nil || v.AckFloor.Consumer == nil || v.AckFloor.Stream == nil {
		return "", "", invalid
	}
	b, e := json.Marshal(v)
	return v.Name, string(b), e
}

// Deleting a stream loses every consumer position, deleting or resetting a
// consumer loses its own. The backup has to hold exactly those.
func (s *session) checkPositions(ctx context.Context, c Command) (map[string]string, error) {
	switch c.Op {
	case "deleteStream", "deleteConsumer", "resetConsumer":
	default:
		return nil, nil
	}
	now, e := s.positions(ctx, c.Stream)
	if e != nil {
		return nil, e
	}
	saved := map[string]string{}
	if s.backup != nil {
		saved = s.backup.consumers
	}
	if c.Op != "deleteStream" {
		pos, ok := now[c.Name]
		if !ok || saved[c.Name] != pos {
			return nil, needBackup
		}
		return map[string]string{c.Name: pos}, nil
	}
	if !maps.Equal(now, saved) {
		return nil, needBackup
	}
	return now, nil
}

func (s *session) streamStamp(ctx context.Context, name string) (streamStamp, error) {
	d, e := s.api(ctx, "STREAM.INFO."+name, struct{}{})
	if e != nil {
		return streamStamp{}, e
	}
	var v struct {
		Created       string
		Config, State json.RawMessage
	}
	var conf struct{ Name, Storage string }
	if json.Unmarshal(d, &v) != nil || json.Unmarshal(v.Config, &conf) != nil || conf.Name != name || v.Created == "" || len(v.State) == 0 {
		return streamStamp{}, invalid
	}
	return streamStamp{name, v.Created, conf.Storage, string(v.State), string(v.Config)}, nil
}

func (s *session) checkBackup(ctx context.Context, stream string) (string, error) {
	now, e := s.streamStamp(ctx, stream)
	if e != nil {
		return "", e
	}
	if now.Storage == "memory" {
		return "memory stream - no server snapshot available", nil
	}
	rec := s.backup
	if rec == nil || rec.stamp != now {
		return "", needBackup
	}
	f, meta, sum, _, e := openArchive(Command{Stream: stream, file: rec.file})
	if e != nil {
		return "", needBackup
	}
	defer f.Close()
	type counts struct {
		Messages, Bytes uint64
		First           uint64 `json:"first_seq"`
		Last            uint64 `json:"last_seq"`
	}
	var a, b counts
	if rec.sum != sum || json.Unmarshal(meta.State, &a) != nil || json.Unmarshal([]byte(now.State), &b) != nil || a != b {
		return "", needBackup
	}
	return sum, nil
}

type position struct {
	Delivered  json.RawMessage `json:"delivered"`
	AckFloor   json.RawMessage `json:"ack_floor"`
	Pending    uint64          `json:"num_pending"`
	AckPending uint64          `json:"num_ack_pending"`
	Waiting    int             `json:"num_waiting"`
	Bound      bool            `json:"push_bound"`
}

func (s *session) protect(ctx context.Context, c Command, d json.RawMessage, check map[string]any) error {
	if c.Op == "resetConsumer" {
		var major, minor int
		if _, e := fmt.Sscanf(strings.TrimPrefix(s.Version, "v"), "%d.%d", &major, &minor); e != nil || major != 2 || minor < 15 {
			return unsupported
		}
	}
	if c.Op == "resetConsumer" || c.Op == "deleteConsumer" {
		var pos position
		if json.Unmarshal(d, &pos) != nil || pos.Delivered == nil || pos.AckFloor == nil {
			return invalid
		}
		check["consumer_state"] = pos
		if c.Op == "resetConsumer" {
			n, e := seq(c.Sequence)
			if e != nil || n == 0 {
				return invalid
			}
			if pos.Bound || pos.Waiting != 0 || pos.AckPending != 0 {
				return changed
			}
			m, e := s.get(ctx, c.Stream, map[string]any{"seq": n})
			if e != nil {
				return e
			}
			if m.Seq != n {
				return changed
			}
			check["new_start"] = n
		}
	}
	if c.Op == "limits" {
		var v struct{ State json.RawMessage }
		if json.Unmarshal(d, &v) != nil {
			return invalid
		}
		check["state"] = v.State
		check["impact"] = i18n.T("Existing messages may expire immediately. Stop concurrent writers before applying.")
	}
	sum, e := s.checkBackup(ctx, c.Stream)
	if e != nil {
		return e
	}
	check["backup"] = sum
	if stamp, e := s.streamStamp(ctx, c.Stream); e != nil {
		return e
	} else if stamp.Storage == "memory" {
		return nil
	}
	pos, e := s.checkPositions(ctx, c)
	if e != nil {
		return e
	}
	if pos != nil {
		check["consumers"] = pos
	}
	return nil
}

func (s *session) reset(ctx context.Context, c Command, n uint64) (Result, error) {
	d, e := s.api(ctx, "CONSUMER.RESET."+c.Stream+"."+c.Name, map[string]uint64{"seq": n})
	if e != nil {
		return Result{}, e
	}
	var ack struct {
		Reset  uint64 `json:"reset_seq"`
		Name   string
		Stream string `json:"stream_name"`
	}
	if json.Unmarshal(d, &ack) != nil || ack.Reset != n || ack.Name != c.Name || ack.Stream != c.Stream {
		return Result{}, changed
	}
	info, e := s.api(ctx, "CONSUMER.INFO."+c.Stream+"."+c.Name, struct{}{})
	if e != nil {
		return Result{}, e
	}
	var state struct {
		Delivered struct {
			Stream *uint64 `json:"stream_seq"`
		}
	}
	if json.Unmarshal(info, &state) != nil || state.Delivered.Stream == nil || *state.Delivered.Stream != n-1 {
		return Result{}, changed
	}
	return result(info)
}

type metaPeer struct {
	Name    string `json:"name"`
	Peer    string `json:"peer"`
	Offline bool   `json:"offline"`
	Current bool   `json:"current"`
	Pending bool   `json:"pending"`
	Lag     uint64 `json:"lag"`
}
type membership struct {
	Name     string     `json:"name"`
	Leader   string     `json:"leader"`
	Peer     string     `json:"peer"`
	Size     int        `json:"cluster_size"`
	Quorum   int        `json:"quorum_needed"`
	Rescue   bool       `json:"rescue"`
	Replicas []metaPeer `json:"replicas"`
}

func (s *session) membership(ctx context.Context) (membership, error) {
	var r struct {
		Server struct{ ID string }
		Data   struct {
			Meta membership `json:"meta_cluster"`
		}
	}
	raw, e := s.request(ctx, "$SYS.REQ.SERVER."+s.ServerID+".JSZ", struct{}{})
	if e != nil {
		return membership{}, e
	}
	if json.Unmarshal(raw, &r) != nil || r.Server.ID != s.ServerID {
		return membership{}, unsafePeer
	}
	meta := r.Data.Meta
	if meta.Name == "" || meta.Name != s.Cluster || meta.Leader != s.Name || meta.Peer == "" || meta.Size != len(meta.Replicas)+1 || meta.Rescue || meta.Quorum != meta.Size/2+1 {
		return membership{}, unsafePeer
	}
	sort.Slice(meta.Replicas, func(i, j int) bool { return meta.Replicas[i].Peer < meta.Replicas[j].Peer })
	return meta, nil
}

// Only one offline, non-leader metadata peer can be retired. Require a
// healthy surviving group of at least three. Never lower quorum or use rescue.
func (m membership) removable(name, id string) bool {
	if m.Size < 4 || m.Size-1 < m.Quorum || name == m.Leader || id == m.Peer || !token.MatchString(id) || name == "" {
		return false
	}
	found := false
	for _, p := range m.Replicas {
		if p.Pending || p.Peer == "" || p.Name == "" {
			return false
		}
		if p.Name == name || p.Peer == id {
			if found || p.Name != name || p.Peer != id || !p.Offline || p.Current {
				return false
			}
			found = true
		} else if p.Offline || !p.Current || p.Lag != 0 {
			return false
		}
	}
	return found
}

func (s *session) peerProof(ctx context.Context, c Command) (string, error) {
	if s.Domain != "" {
		return "", unsafePeer
	}
	m, e := s.membership(ctx)
	if e != nil {
		return "", e
	}
	if !m.removable(c.Name, c.Subject) {
		return "", unsafePeer
	}
	return m.preview()
}

// Streams of other accounts are not visible to the system account, and an
// offline node cannot report its own. The preview says so instead of guessing.
func (m membership) preview() (string, error) {
	b, e := json.Marshal(map[string]any{"membership": m, "impact": i18n.T("Studio cannot list streams or consumers kept as a single replica on this peer. NATS can recreate such streams empty on another peer, with the same name and creation time, so the loss is not visible afterwards. Check every account before removing it.")})
	return string(b), e
}

func (s *session) removePeer(ctx context.Context, c Command) (Result, error) {
	before, e := s.membership(ctx)
	if e != nil || !before.removable(c.Name, c.Subject) {
		return Result{}, unsafePeer
	}
	d, e := s.api(ctx, "SERVER.REMOVE", map[string]string{"peer": c.Name, "peer_id": c.Subject})
	if e != nil {
		return Result{}, e
	}
	var reply struct{ Success bool }
	if json.Unmarshal(d, &reply) != nil || !reply.Success {
		return Result{}, changed
	}
	for i := 0; i < 25; i++ {
		after, e := s.membership(ctx)
		if e == nil && after.Size == before.Size-1 && after.Peer == before.Peer {
			survivors := map[string]string{}
			for _, p := range before.Replicas {
				if p.Peer != c.Subject {
					survivors[p.Peer] = p.Name
				}
			}
			for _, p := range after.Replicas {
				if p.Name == "" || survivors[p.Peer] != p.Name {
					return Result{}, changed
				}
				delete(survivors, p.Peer)
			}
			if len(survivors) == 0 {
				return result(after)
			}
		}
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return Result{}, changed
}
