package natsstudio

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	js "github.com/nats-io/nats.go/jetstream"
)

var writes = map[string]bool{
	"limits": true, "resetConsumer": true, "removePeer": true,
	"restore": true, "pauseConsumer": true, "resumeConsumer": true,
	"publish": true, "request": true, "send": true, "replay": true,
	"createStream": true, "updateStream": true, "deleteStream": true, "purge": true, "deleteMessage": true,
	"createConsumer": true, "updateConsumer": true, "deleteConsumer": true,
	"createKV": true, "putKey": true, "deleteKey": true, "purgeKey": true,
	"createBucket": true, "putObject": true, "deleteObject": true,
	"streamLeader": true, "consumerLeader": true,
}

type preview struct {
	cmd       Command
	proof     string
	challenge string
	expires   time.Time
}

// Names with spaces or invisible characters are quoted so they can be read and
// typed.
func visible(name string) string {
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return strconv.Quote(name)
	}
	return name
}

func IsWrite(op string) bool { return writes[op] }

func data(c Command) ([]byte, error) {
	b := []byte(c.Body)
	if c.Binary {
		var e error
		b, e = base64.StdEncoding.Strict().DecodeString(c.Body)
		if e != nil {
			return nil, invalid
		}
	}
	if len(b) > 1<<20 {
		return nil, limit
	}
	return b, nil
}

func (s *session) prepare(ctx context.Context, c Command) (Result, error) {
	if !s.Write || s.Account == "" {
		return Result{}, errors.New("denied")
	}
	proof, e := s.proof(ctx, c)
	if e != nil {
		return Result{}, e
	}
	if c.Op == "restore" {
		var src struct{ SHA256 string }
		if json.Unmarshal([]byte(proof), &src) != nil || src.SHA256 == "" {
			return Result{}, invalid
		}
		c.Body = src.SHA256
	}
	target := c.Stream
	if target == "" {
		target = c.Subject
	}
	if c.Op == "removePeer" {
		target = c.Name + " " + c.Subject
	}
	// Typing the code confirms the exact record, not only its stream.
	switch c.Op {
	case "resetConsumer", "deleteConsumer":
		target += "." + c.Name
	case "putKey", "deleteKey", "purgeKey", "putObject", "deleteObject":
		target += " " + visible(c.Name)
	case "deleteMessage", "purge":
		target += " " + c.Sequence
	}
	challenge := c.Op + " " + target + " " + rand.Text()[:6]
	r, e := result(map[string]any{"server": s.ServerID, "endpoint": s.Address, "account": s.Account, "domain": s.Domain, "operation": c, "current": json.RawMessage(proof)})
	if e != nil {
		return Result{}, e
	}
	s.pending = &preview{c, proof, challenge, time.Now().Add(90 * time.Second)}
	r.Challenge = challenge
	return r, nil
}

// The confirmation only identifies a stored plan, never supplies a new body.
// The original NATS socket cannot reconnect. A re-read narrows the race on
// APIs without CAS but cannot make those writes atomic.
func (s *session) commit(ctx context.Context, c Command) (Result, error) {
	p := s.pending
	s.pending = nil
	if !s.Write || p == nil || p.challenge != c.Name || time.Now().After(p.expires) || s.nc.ConnectedServerId() != s.ServerID {
		return Result{}, changed
	}
	proof, e := s.proof(ctx, p.cmd)
	if e != nil || proof != p.proof || ctx.Err() != nil {
		return Result{}, changed
	}
	var r Result
	if p.cmd.Op == "deleteStream" {
		r, e = s.deleteStream(ctx, p.cmd.Stream, proof)
	} else {
		r, e = s.apply(ctx, p.cmd)
	}
	if e == kept || e == held || e == refused {
		return Result{}, e
	}
	if e != nil {
		return Result{}, errors.New("uncertain")
	}
	return r, nil
}

func (s *session) proof(ctx context.Context, c Command) (string, error) {
	if c.Op == "removePeer" {
		return s.peerProof(ctx, c)
	}
	if c.Op == "publish" || c.Op == "request" || c.Op == "send" || c.Op == "replay" {
		if !subject(c.Subject, false) || strings.HasPrefix(c.Subject, "$") || strings.HasPrefix(c.Subject, "_INBOX.") {
			return "", invalid
		}
		if _, e := data(c); e != nil {
			return "", e
		}
		if c.Op == "publish" || c.Op == "request" {
			return "null", nil
		}
		if c.Name == "" || !token.MatchString(c.Name) {
			return "", invalid
		}
		if _, e := seq(c.Sequence); e != nil {
			return "", e
		}
	}
	if !token.MatchString(c.Stream) {
		return "", invalid
	}
	if c.Op == "restore" {
		return s.restoreProof(ctx, c)
	}
	stream := c.Stream
	switch c.Op {
	case "createKV", "deleteKey", "purgeKey", "putKey":
		stream = "KV_" + c.Stream
	case "createBucket", "putObject", "deleteObject":
		stream = "OBJ_" + c.Stream
	default:
		if strings.HasPrefix(stream, "KV_") || strings.HasPrefix(stream, "OBJ_") {
			return "", invalid
		}
	}
	path := "STREAM.INFO." + stream
	if strings.HasSuffix(c.Op, "Consumer") || c.Op == "consumerLeader" {
		if !token.MatchString(c.Name) {
			return "", invalid
		}
		path = "CONSUMER.INFO." + stream + "." + c.Name
	}
	d, e := s.api(ctx, path, map[string]any{})
	if strings.HasPrefix(c.Op, "create") {
		if (c.Op == "createConsumer" && errors.Is(e, js.ErrConsumerNotFound)) || (c.Op != "createConsumer" && errors.Is(e, js.ErrStreamNotFound)) {
			if c.Op == "createConsumer" || c.Op == "createStream" {
				if _, e := configPatch(c, nil); e != nil {
					return "", e
				}
			}
			if c.Op == "createKV" {
				n, e := seq(c.Sequence)
				if e != nil || n == 0 || n > 64 {
					return "", invalid
				}
			}
			return "null", nil
		}
		if e != nil {
			return "", e
		}
		return "", changed
	}
	if e != nil {
		return "", e
	}
	var snap struct {
		Config  json.RawMessage `json:"config"`
		Created string          `json:"created"`
		State   struct {
			Last      uint64 `json:"last_seq"`
			First     uint64 `json:"first_seq"`
			Messages  uint64 `json:"messages"`
			Consumers uint64 `json:"consumer_count"`
		} `json:"state"`
		Cluster struct {
			Leader string `json:"leader"`
		} `json:"cluster"`
	}
	if json.Unmarshal(d, &snap) != nil || snap.Created == "" || len(snap.Config) == 0 {
		return "", invalid
	}
	check := map[string]any{"config": snap.Config, "created": snap.Created, "leader": snap.Cluster.Leader}
	switch c.Op {
	case "limits", "resetConsumer", "purge", "deleteStream", "deleteMessage", "deleteConsumer":
		if e := s.protect(ctx, c, d, check); e != nil {
			return "", e
		}
	}
	switch c.Op {
	case "pauseConsumer":
		until, e := time.Parse(time.RFC3339, c.Body)
		if e != nil || !until.After(time.Now()) {
			return "", invalid
		}
	case "updateStream", "updateConsumer", "limits":
		if _, e := configPatch(c, snap.Config); e != nil {
			return "", e
		}
	case "send", "purge":
		n, e := seq(c.Sequence)
		if e != nil || n != snap.State.Last || c.Op == "purge" && (n == 0 || n == ^uint64(0)) {
			return "", changed
		}
		check["state"] = snap.State
	case "deleteStream":
		check["state"] = snap.State
	case "deleteMessage", "replay":
		n, e := seq(c.Sequence)
		if e != nil || n == 0 {
			return "", invalid
		}
		m, e := s.get(ctx, stream, map[string]uint64{"seq": n})
		if e != nil {
			return "", e
		}
		if m.Seq != n {
			return "", changed
		}
		check["message"] = m
		if c.Op == "replay" {
			if !token.MatchString(c.Body) || strings.HasPrefix(c.Body, "KV_") || strings.HasPrefix(c.Body, "OBJ_") {
				return "", invalid
			}
			if _, e := seq(c.Offset); e != nil {
				return "", e
			}
			dest, e := s.proof(ctx, Command{Op: "send", Stream: c.Body, Subject: c.Subject, Sequence: c.Offset, Name: c.Name})
			if e != nil {
				return "", e
			}
			check["destination"] = json.RawMessage(dest)
		}
	case "putKey", "deleteKey", "purgeKey":
		n, e := seq(c.Sequence)
		if e != nil || !subject(c.Name, false) || n == 0 && c.Op != "putKey" {
			return "", invalid
		}
		if _, e := data(c); e != nil {
			return "", e
		}
		sub := "$KV." + c.Stream + "." + c.Name
		m, e := s.get(ctx, stream, map[string]string{"last_by_subj": sub})
		if !(errors.Is(e, js.ErrMsgNotFound) && n == 0) {
			if e != nil {
				return "", e
			}
			if m.Seq != n || m.Subject != sub {
				return "", changed
			}
			check["revision"] = n
		}
	case "putObject", "deleteObject":
		if c.Name == "" {
			return "", invalid
		}
		if _, e := data(c); e != nil {
			return "", e
		}
		info, e := s.objectInfo(ctx, c)
		if !(errors.Is(e, js.ErrMsgNotFound) && c.Op == "putObject") {
			if e != nil {
				return "", e
			}
			if info.Deleted && c.Op == "deleteObject" {
				return "", changed
			}
			check["object"] = info
		}
	}
	b, e := json.Marshal(check)
	return string(b), e
}

// Restrict changes to fields with simple semantics. Preserve unknown server
// fields and integers byte-for-byte as raw JSON. Never accept a new name.
func configPatch(c Command, old json.RawMessage) (map[string]json.RawMessage, error) {
	config := map[string]json.RawMessage{}
	if old != nil && json.Unmarshal(old, &config) != nil {
		return nil, invalid
	}
	var patch map[string]json.RawMessage
	if json.Unmarshal([]byte(c.Body), &patch) != nil || len(patch) == 0 {
		return nil, invalid
	}
	consumer := strings.HasSuffix(c.Op, "Consumer")
	allowed := map[string]bool{"description": true}
	if c.Op == "limits" {
		if old == nil {
			return nil, invalid
		}
		allowed = map[string]bool{"max_msgs": true, "max_bytes": true, "max_age": true, "max_msgs_per_subject": true}
		for k, v := range patch {
			var n int64
			if json.Unmarshal(v, &n) != nil || n < 1 && !(k == "max_age" && n == 0 || k != "max_age" && n == -1) {
				return nil, invalid
			}
		}
	} else if consumer {
		allowed["max_ack_pending"] = true
		allowed["ack_wait"] = true
		allowed["max_deliver"] = true
		if old == nil {
			allowed["filter_subject"] = true
			allowed["deliver_policy"] = true
			allowed["opt_start_seq"] = true
			allowed["opt_start_time"] = true
			config["durable_name"], _ = json.Marshal(c.Name)
			config["ack_policy"] = json.RawMessage(`"explicit"`)
		}
	} else if old == nil {
		for _, k := range []string{"subjects", "storage", "retention", "max_msgs", "max_bytes", "max_age", "num_replicas", "discard"} {
			allowed[k] = true
		}
		config["name"], _ = json.Marshal(c.Stream)
		var subs []string
		if json.Unmarshal(patch["subjects"], &subs) != nil || len(subs) == 0 {
			return nil, invalid
		}
		for _, sub := range subs {
			if !subject(sub, true) || strings.HasPrefix(sub, "$") {
				return nil, invalid
			}
		}
	}
	for k, v := range patch {
		if !allowed[k] || bytes.Equal(v, []byte("null")) {
			return nil, invalid
		}
		config[k] = v
	}
	return config, nil
}

func (s *session) apply(ctx context.Context, c Command) (Result, error) {
	if c.Op == "removePeer" {
		return s.removePeer(ctx, c)
	}
	if c.Op == "restore" {
		return s.restore(ctx, c)
	}
	b, e := data(c)
	if e != nil {
		return Result{}, e
	}
	n, _ := seq(c.Sequence)
	switch c.Op {
	case "publish":
		if e = s.nc.Publish(c.Subject, b); e != nil {
			return Result{}, e
		}
		if e = s.nc.FlushWithContext(ctx); e != nil {
			return Result{}, e
		}
		return result(map[string]bool{"core_flushed": true, "delivery_verified": false})
	case "request":
		m, e := s.nc.RequestWithContext(ctx, c.Subject, b)
		if e != nil {
			return Result{}, e
		}
		return result(map[string]any{"headers": m.Header, "base64": m.Data, "utf8": textOf(m.Data)})
	case "send", "replay":
		if c.Op == "replay" {
			m, e := s.get(ctx, c.Stream, map[string]uint64{"seq": n})
			if e != nil || m.Seq != n {
				return Result{}, changed
			}
			b = m.Data
			c.Stream = c.Body
			n, _ = seq(c.Offset)
		}
		ack, e := s.jet.Publish(ctx, c.Subject, b, js.WithMsgID(c.Name), js.WithExpectStream(c.Stream), js.WithExpectLastSequence(n), js.WithRetryAttempts(0))
		if e != nil {
			return Result{}, e
		}
		if ack.Stream != c.Stream || ack.Sequence == 0 {
			return Result{}, changed
		}
		// A duplicate id can acknowledge an older, unrelated payload.
		if ack.Duplicate {
			prior, e := s.get(ctx, c.Stream, map[string]uint64{"seq": ack.Sequence})
			if e != nil || prior.Seq != ack.Sequence || prior.Subject != c.Subject || !bytes.Equal(prior.Data, b) {
				return Result{}, changed
			}
		}
		r, e := result(ack)
		r.Facts = []Fact{{Key: "seq", Value: strconv.FormatUint(ack.Sequence, 10)}, {Key: "duplicate", Value: strconv.FormatBool(ack.Duplicate)}}
		return r, e
	case "createKV":
		_, e := s.jet.CreateKeyValue(ctx, js.KeyValueConfig{Bucket: c.Stream, History: uint8(n)})
		if e != nil {
			return Result{}, e
		}
		return s.read(ctx, Command{Op: "stream", Stream: "KV_" + c.Stream})
	case "createBucket":
		_, e := s.jet.CreateObjectStore(ctx, js.ObjectStoreConfig{Bucket: c.Stream})
		if e != nil {
			return Result{}, e
		}
		return s.read(ctx, Command{Op: "stream", Stream: "OBJ_" + c.Stream})
	case "putKey", "deleteKey", "purgeKey":
		kv, e := s.jet.KeyValue(ctx, c.Stream)
		if e != nil {
			return Result{}, e
		}
		switch c.Op {
		case "putKey":
			n, e = kv.Update(ctx, c.Name, b, n)
		case "deleteKey":
			e = kv.Delete(ctx, c.Name, js.LastRevision(n))
		case "purgeKey":
			e = kv.Purge(ctx, c.Name, js.LastRevision(n))
		}
		if e != nil {
			return Result{}, e
		}
		m, e := s.get(ctx, "KV_"+c.Stream, map[string]string{"last_by_subj": "$KV." + c.Stream + "." + c.Name})
		if e != nil {
			return Result{}, e
		}
		if c.Op == "putKey" && (m.Seq != n || !bytes.Equal(m.Data, b)) {
			return Result{}, changed
		}
		if c.Op != "putKey" {
			op := "DEL"
			if c.Op == "purgeKey" {
				op = "PURGE"
			}
			if m.Seq <= n || !bytes.Contains(m.Headers, []byte("\r\nKV-Operation: "+op+"\r\n")) {
				return Result{}, changed
			}
		}
		return result(m)
	case "putObject", "deleteObject":
		store, e := s.jet.ObjectStore(ctx, c.Stream)
		if e != nil {
			return Result{}, e
		}
		if c.Op == "deleteObject" {
			e = store.Delete(ctx, c.Name)
		} else {
			_, e = store.PutBytes(ctx, c.Name, b)
		}
		if e != nil {
			return Result{}, e
		}
		info, e := s.objectInfo(ctx, c)
		if e != nil {
			return Result{}, e
		}
		if info.Deleted != (c.Op == "deleteObject") {
			return Result{}, changed
		}
		if !info.Deleted {
			raw, e := s.objectData(ctx, info)
			if e != nil || !bytes.Equal(raw, b) {
				return Result{}, changed
			}
		}
		return result(info)
	}
	return s.manage(ctx, c, n)
}

func (s *session) manage(ctx context.Context, c Command, n uint64) (Result, error) {
	target := c.Stream
	consumer := strings.HasSuffix(c.Op, "Consumer") || c.Op == "consumerLeader"
	kind := "STREAM"
	if consumer {
		target += "." + c.Name
		kind = "CONSUMER"
	}
	var path string
	var body any = map[string]any{}
	switch c.Op {
	case "resetConsumer":
		return s.reset(ctx, c, n)
	case "pauseConsumer", "resumeConsumer":
		if c.Op == "pauseConsumer" {
			body = map[string]string{"pause_until": c.Body}
		}
		d, e := s.api(ctx, "CONSUMER.PAUSE."+target, body)
		if e != nil {
			return Result{}, e
		}
		return result(d)
	case "deleteConsumer":
		path = kind + ".DELETE." + target
	case "streamLeader", "consumerLeader":
		path = kind + ".LEADER.STEPDOWN." + target
	case "deleteMessage":
		path = "STREAM.MSG.DELETE." + target
		body = map[string]any{"seq": n}
	case "purge":
		path = "STREAM.PURGE." + target
		body = map[string]any{"seq": n + 1}
	case "createStream", "createConsumer", "updateStream", "updateConsumer", "limits":
		var old struct {
			Config json.RawMessage `json:"config"`
		}
		action := "create"
		if strings.HasPrefix(c.Op, "update") || c.Op == "limits" {
			action = "update"
			d, e := s.api(ctx, kind+".INFO."+target, map[string]any{})
			if e != nil {
				return Result{}, e
			}
			if json.Unmarshal(d, &old) != nil || old.Config == nil {
				return Result{}, invalid
			}
		}
		conf, e := configPatch(c, old.Config)
		if e != nil {
			return Result{}, e
		}
		if consumer {
			path = "CONSUMER.CREATE." + target
			body = map[string]any{"stream_name": c.Stream, "config": conf, "action": action}
		} else {
			path = "STREAM." + strings.ToUpper(action) + "." + target
			body = conf
		}
	default:
		return Result{}, invalid
	}
	d, e := s.api(ctx, path, body)
	if e != nil {
		return Result{}, e
	}
	if strings.HasPrefix(c.Op, "create") || strings.HasPrefix(c.Op, "update") || c.Op == "limits" {
		op := "stream"
		if consumer {
			op = "consumer"
		}
		current, e := s.read(ctx, Command{Op: op, Stream: c.Stream, Name: c.Name})
		if e != nil {
			return Result{}, e
		}
		var actual struct{ Config map[string]json.RawMessage }
		var expected map[string]json.RawMessage
		if json.Unmarshal([]byte(current.Text), &actual) != nil || json.Unmarshal([]byte(c.Body), &expected) != nil {
			return Result{}, changed
		}
		for k, want := range expected {
			got := actual.Config[k]
			if k == "description" && got == nil && string(want) == `""` {
				continue
			}
			var a, b bytes.Buffer
			if json.Compact(&a, got) != nil || json.Compact(&b, want) != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
				return Result{}, changed
			}
		}
		return current, nil
	}
	var ok struct{ Success bool }
	if json.Unmarshal(d, &ok) != nil || !ok.Success {
		return Result{}, changed
	}
	switch c.Op {
	case "deleteConsumer":
		if _, e := s.api(ctx, kind+".INFO."+target, map[string]any{}); !errors.Is(e, js.ErrConsumerNotFound) {
			return Result{}, changed
		}
	case "deleteMessage":
		if _, e := s.get(ctx, target, map[string]uint64{"seq": n}); !errors.Is(e, js.ErrMsgNotFound) {
			return Result{}, changed
		}
	case "purge":
		// Others may have written since. Only what was confirmed has to be gone.
		m, e := s.get(ctx, target, map[string]any{"seq": 1, "next_by_subj": ">"})
		if e != nil && !errors.Is(e, js.ErrMsgNotFound) || e == nil && m.Seq <= n {
			return Result{}, changed
		}
	}
	return result(d)
}
