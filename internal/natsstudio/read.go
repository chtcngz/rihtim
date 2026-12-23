package natsstudio

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nats-io/nats.go"
	js "github.com/nats-io/nats.go/jetstream"
)

var monitors = map[string]bool{"VARZ": true, "CONNZ": true, "ROUTEZ": true, "SUBSZ": true, "GATEWAYZ": true, "LEAFZ": true, "ACCOUNTZ": true, "JSZ": true, "HEALTHZ": true}
var apiFailure = errors.New("api")

func (s *session) request(ctx context.Context, sub string, body any) (json.RawMessage, error) {
	b, e := json.Marshal(body)
	if e != nil {
		return nil, e
	}
	m, e := s.nc.RequestWithContext(ctx, sub, b)
	if e != nil {
		return nil, e
	}
	if len(m.Data) > 4<<20 {
		return nil, limit
	}
	if !json.Valid(m.Data) || !utf8.Valid(m.Data) {
		return nil, invalid
	}
	return m.Data, nil
}

func (s *session) api(ctx context.Context, sub string, body any) (json.RawMessage, error) {
	data, e := s.request(ctx, s.prefix+sub, body)
	if e != nil {
		return nil, e
	}
	var resp struct {
		Type  string
		Error *struct {
			ErrCode int `json:"err_code"`
		}
	}
	if json.Unmarshal(data, &resp) != nil || !strings.HasPrefix(resp.Type, "io.nats.jetstream.api.v1.") {
		return nil, invalid
	}
	if resp.Error != nil {
		switch resp.Error.ErrCode {
		case 10037:
			return nil, js.ErrMsgNotFound
		case 10059:
			return nil, js.ErrStreamNotFound
		case 10014:
			return nil, js.ErrConsumerNotFound
		case 10039, 10076:
			return nil, disabled
		}
		return nil, apiFailure
	}
	return data, nil
}

func (s *session) read(ctx context.Context, c Command) (Result, error) {
	off := uint64(0)
	if c.Offset != "" {
		var e error
		off, e = seq(c.Offset)
		if e != nil {
			return Result{}, e
		}
	}
	if monitors[c.Op] {
		if !token.MatchString(s.ServerID) {
			return Result{}, invalid
		}
		options := map[string]any{"offset": off, "limit": 100}
		if c.Op == "SUBSZ" {
			options["subs"] = true
		}
		if c.Op == "CONNZ" {
			options["subs"] = true
		}
		d, e := s.request(ctx, "$SYS.REQ.SERVER."+s.ServerID+"."+c.Op, options)
		if e != nil {
			return Result{}, e
		}
		var reply struct {
			Server struct {
				ID string `json:"id"`
			}
			Error json.RawMessage
		}
		if json.Unmarshal(d, &reply) != nil || reply.Server.ID != s.ServerID || reply.Error != nil {
			return Result{}, apiFailure
		}
		return result(d)
	}
	var path string
	body := map[string]any{}
	switch c.Op {
	case "snapshot":
		return s.snapshot(ctx, c)
	case "streams":
		r := Report{ServerID: s.ServerID, Name: s.Name, Version: s.Version, Cluster: s.Cluster, Started: stamp()}
		r.Streams, r.Status = inventory(func(n int) ([]byte, error) {
			return s.request(ctx, s.prefix+"STREAM.LIST", map[string]int{"offset": n})
		}, func() ([]byte, error) {
			return s.request(ctx, s.prefix+"STREAM.NAMES", struct{}{})
		})
		r.Finished = stamp()
		return Result{Inventory: &r}, nil
	case "identity":
		d, e := s.request(ctx, "$SYS.REQ.USER.INFO", body)
		if e != nil {
			return Result{}, e
		}
		return result(d)
	case "account":
		path = "INFO"
	case "live", "advisories":
		return s.capture(ctx, c)
	case "object":
		return s.object(ctx, c)
	default:
		if !token.MatchString(c.Stream) {
			return Result{}, invalid
		}
		switch c.Op {
		case "stream":
			path = "STREAM.INFO." + c.Stream
		case "subjects", "keys", "objects":
			path = "STREAM.INFO." + c.Stream
			filter := c.Subject
			if c.Op == "keys" {
				path = "STREAM.INFO.KV_" + c.Stream
				filter = "$KV." + c.Stream + ".>"
			}
			if c.Op == "objects" {
				path = "STREAM.INFO.OBJ_" + c.Stream
				filter = "$O." + c.Stream + ".M.>"
			}
			if filter == "" {
				filter = ">"
			}
			if !subject(filter, true) {
				return Result{}, invalid
			}
			body["subjects_filter"] = filter
			body["offset"] = off
		case "consumers":
			path = "CONSUMER.LIST." + c.Stream
			body["offset"] = off
		case "consumer":
			if !token.MatchString(c.Name) {
				return Result{}, invalid
			}
			path = "CONSUMER.INFO." + c.Stream + "." + c.Name
		case "message", "browse", "history", "key":
			return s.messages(ctx, c)
		default:
			return Result{}, invalid
		}
	}
	if filter, ok := body["subjects_filter"].(string); ok {
		if e := s.sparing(ctx, path, filter); e != nil {
			return Result{}, e
		}
	}
	data, e := s.api(ctx, path, body)
	if e != nil {
		return Result{}, e
	}
	if c.Op == "keys" || c.Op == "objects" || c.Op == "consumers" {
		return indexed(data, c)
	}
	r, e := result(data)
	switch c.Op {
	case "stream":
		r.Facts = facts(data, streamFacts)
	case "consumer":
		r.Facts = facts(data, consumerFacts)
	}
	return r, e
}

const maxItems = 1000

// Listing subjects locks the stream on the server: with a million of them its
// writers waited half a second for every page.
var maxSubjects uint64 = 200_000

var crowded = errors.New("crowded")

// sparing turns down a listing of all the subjects of a stream with very many.
// A narrower filter is let through.
func (s *session) sparing(ctx context.Context, path, filter string) error {
	d, e := s.api(ctx, path, struct{}{})
	if e != nil {
		return e
	}
	var v struct {
		Config struct{ Subjects []string }
		State  struct {
			Subjects uint64 `json:"num_subjects"`
		}
	}
	if json.Unmarshal(d, &v) != nil {
		return invalid
	}
	if v.State.Subjects <= maxSubjects {
		return nil
	}
	// The index of a bucket is always all of it.
	if len(v.Config.Subjects) == 0 || strings.HasPrefix(filter, "$") {
		return crowded
	}
	for _, sub := range v.Config.Subjects {
		if covers(filter, sub) {
			return crowded
		}
	}
	return nil
}

// covers tells whether every subject that matches sub also matches filter.
func covers(filter, sub string) bool {
	f, s := strings.Split(filter, "."), strings.Split(sub, ".")
	for i, p := range f {
		if p == ">" {
			return len(s) > i
		}
		if i >= len(s) || s[i] == ">" || p != "*" && p != s[i] {
			return false
		}
	}
	return len(f) == len(s)
}

// Links are derived only from server-provided names. The original response
// remains available as JSON text, with no number conversion in JavaScript.
func indexed(data json.RawMessage, c Command) (Result, error) {
	var page struct {
		Missing   []string
		Consumers []struct{ Name string }
		State     struct{ Subjects map[string]uint64 }
		Offset    uint64
		Total     uint64
	}
	if json.Unmarshal(data, &page) != nil || len(page.Missing) > 0 {
		return Result{}, invalid
	}
	r, e := result(data)
	if e != nil {
		return Result{}, e
	}
	if c.Op == "consumers" {
		for _, consumer := range page.Consumers {
			if consumer.Name == "" {
				return Result{}, invalid
			}
			r.Items = append(r.Items, consumer.Name)
		}
	} else {
		prefix := "$KV." + c.Stream + "."
		if c.Op == "objects" {
			prefix = "$O." + c.Stream + ".M."
		}
		// The server pages by subject order, so cut in that order as well.
		subs := slices.Sorted(maps.Keys(page.State.Subjects))
		for _, sub := range subs[:min(len(subs), maxItems)] {
			name, ok := strings.CutPrefix(sub, prefix)
			if !ok || name == "" {
				return Result{}, invalid
			}
			if c.Op == "objects" {
				b, e := base64.URLEncoding.DecodeString(name)
				if e != nil || !utf8.Valid(b) {
					return Result{}, invalid
				}
				name = string(b)
			}
			r.Items = append(r.Items, name)
		}
	}
	sort.Strings(r.Items)
	if n := page.Offset + uint64(len(r.Items)); n < page.Total && len(r.Items) > 0 {
		r.Next = strconv.FormatUint(n, 10)
	}
	return r, nil
}

type stored struct {
	Subject    string    `json:"subject"`
	Seq        uint64    `json:"seq"`
	Data       []byte    `json:"data"`
	Headers    []byte    `json:"hdrs,omitempty"`
	Time       time.Time `json:"time"`
	Operation  string    `json:"operation,omitempty"`
	Text       *string   `json:"utf8,omitempty"`
	HeaderText *string   `json:"header_utf8,omitempty"`
}

// An empty value and a deleted key both have no data. Name the difference.
func (m stored) keyed() stored {
	m.Operation = "PUT"
	h, e := nats.DecodeHeadersMsg(m.Headers)
	if len(m.Headers) == 0 {
		return m
	}
	if e != nil {
		m.Operation = "UNKNOWN"
		return m
	}
	if op := h.Get("KV-Operation"); op != "" {
		m.Operation = op
	} else if reason := h.Get("Nats-Marker-Reason"); reason != "" {
		m.Operation = "MARKER " + reason
	}
	return m
}

func textOf(b []byte) *string {
	if !utf8.Valid(b) {
		return nil
	}
	v := string(b)
	return &v
}

// Standard MSG.GET goes through JetStream even on streams allowing replica
// direct reads. No consumer, delivery or acknowledgement is involved.
func (s *session) get(ctx context.Context, stream string, body any) (stored, error) {
	d, e := s.api(ctx, "STREAM.MSG.GET."+stream, body)
	if e != nil {
		return stored{}, e
	}
	var r struct{ Message stored }
	if json.Unmarshal(d, &r) != nil || r.Message.Seq == 0 || r.Message.Time.IsZero() || r.Message.Subject == "" {
		return stored{}, invalid
	}
	m := r.Message
	if m.Data == nil {
		m.Data = []byte{}
	}
	m.Text = textOf(m.Data)
	if len(m.Headers) > 0 {
		m.HeaderText = textOf(m.Headers)
	}
	return m, nil
}

func (s *session) messages(ctx context.Context, c Command) (Result, error) {
	if c.Op == "key" || c.Op == "history" {
		if !subject(c.Name, false) {
			return Result{}, invalid
		}
		c.Subject = "$KV." + c.Stream + "." + c.Name
		c.Stream = "KV_" + c.Stream
	}
	if c.Op == "key" {
		m, e := s.get(ctx, c.Stream, map[string]string{"last_by_subj": c.Subject})
		if e != nil {
			return Result{}, e
		}
		if m.Subject != c.Subject {
			return Result{}, invalid
		}
		m = m.keyed()
		r, e := result(m)
		r.Rows = []Row{m.row(maxShown)}
		return r, e
	}
	n, e := seq(c.Sequence)
	if e != nil || n == 0 {
		return Result{}, invalid
	}
	if c.Op == "message" {
		m, e := s.get(ctx, c.Stream, map[string]uint64{"seq": n})
		if e != nil {
			return Result{}, e
		}
		if m.Seq != n {
			return Result{}, invalid
		}
		if strings.HasPrefix(c.Stream, "KV_") {
			m = m.keyed()
		}
		r, e := result(m)
		r.Rows = []Row{m.row(maxShown)}
		return r, e
	}
	if c.Subject == "" {
		c.Subject = ">"
	}
	if !subject(c.Subject, true) {
		return Result{}, invalid
	}
	var page []stored
	size := 0
	for len(page) < 20 {
		m, e := s.get(ctx, c.Stream, map[string]any{"seq": n, "next_by_subj": c.Subject})
		if errors.Is(e, js.ErrMsgNotFound) && len(page) > 0 {
			break
		}
		if e != nil {
			return Result{}, e
		}
		if m.Seq < n || (c.Op == "history" && m.Subject != c.Subject) {
			return Result{}, invalid
		}
		size += len(m.Data) + len(m.Headers)
		if size > 512<<10 && len(page) > 0 {
			break
		}
		if strings.HasPrefix(c.Stream, "KV_") {
			m = m.keyed()
		}
		page = append(page, m)
		n = m.Seq + 1
		if n == 0 {
			break
		}
	}
	list := make([]Row, 0, len(page))
	for _, m := range page {
		list = append(list, m.row(listedBody))
	}
	r, e := result(map[string]any{"messages": page, "next_start": strconv.FormatUint(n, 10)})
	r.Rows = list
	if n > 0 {
		r.Next = strconv.FormatUint(n, 10)
	}
	return r, e
}

func (s *session) capture(ctx context.Context, c Command) (Result, error) {
	if c.Op == "advisories" {
		c.Subject = "$JS.EVENT.ADVISORY.>"
	}
	if !subject(c.Subject, true) || c.Subject == ">" || strings.HasPrefix(c.Subject, "*") || strings.HasPrefix(c.Subject, "_INBOX.") || c.Op == "live" && strings.HasPrefix(c.Subject, "$") {
		return Result{}, invalid
	}
	slow := s.slow.Load()
	sub, e := s.nc.SubscribeSync(c.Subject)
	if e != nil {
		return Result{}, e
	}
	defer sub.Unsubscribe()
	if e = sub.SetPendingLimits(128, 1<<20); e != nil {
		return Result{}, e
	}
	if e = s.nc.FlushWithContext(ctx); e != nil {
		return Result{}, e
	}
	return s.collect(ctx, sub, slow)
}

func (s *session) collect(ctx context.Context, sub *nats.Subscription, slow uint64) (Result, error) {
	window, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	start := stamp()
	rows := []any{}
	var list []Row
	size := 0
	reason := "window"
	for len(rows) < 50 {
		m, e := sub.NextMsgWithContext(window)
		if errors.Is(e, context.DeadlineExceeded) && ctx.Err() == nil {
			break
		}
		if errors.Is(e, nats.ErrSlowConsumer) {
			reason = "slow consumer"
			break
		}
		if e != nil {
			return Result{}, e
		}
		size += m.Size()
		if size > 512<<10 {
			reason = "byte limit"
			break
		}
		row := Row{Subject: m.Subject, Time: stamp()}
		row.fill(m.Data, listedBody)
		row.head(headerLines(m.Header))
		list = append(list, row)
		rows = append(rows, map[string]any{"received": row.Time, "subject": m.Subject, "reply": m.Reply, "headers": m.Header, "base64": m.Data, "utf8": textOf(m.Data)})
	}
	if len(rows) == 50 {
		reason = "message limit"
	}
	dropped, e := sub.Dropped()
	if e != nil {
		return Result{}, e
	}
	r, e := result(map[string]any{"start": start, "end": stamp(), "stop": reason, "client_dropped": dropped, "slow_consumer": s.slow.Load() != slow, "complete_history": false, "messages": rows})
	r.Rows = list
	r.Facts = []Fact{{Key: "stop", Value: reason}, {Key: "client_dropped", Value: strconv.Itoa(dropped)}, {Key: "slow_consumer", Value: strconv.FormatBool(s.slow.Load() != slow)}}
	return r, e
}

func (s *session) object(ctx context.Context, c Command) (Result, error) {
	if !token.MatchString(c.Stream) || c.Name == "" {
		return Result{}, invalid
	}
	info, e := s.objectInfo(ctx, c)
	if e != nil {
		return Result{}, e
	}
	if info.Deleted {
		r, e := result(info)
		r.Rows = []Row{objectRow(info, nil)}
		return r, e
	}
	if info.Size > 1<<20 || info.Chunks > 128 {
		return Result{}, limit
	}
	if info.Opts != nil && info.Opts.Link != nil {
		return result(info)
	}
	data, e := s.objectData(ctx, info)
	if e != nil {
		return Result{}, e
	}
	r, e := result(map[string]any{"metadata": info, "base64": data, "utf8": textOf(data)})
	r.Rows = []Row{objectRow(info, data)}
	return r, e
}
func (s *session) objectInfo(ctx context.Context, c Command) (*js.ObjectInfo, error) {
	sub := "$O." + c.Stream + ".M." + base64.URLEncoding.EncodeToString([]byte(c.Name))
	m, e := s.get(ctx, "OBJ_"+c.Stream, map[string]string{"last_by_subj": sub})
	if e != nil {
		return nil, e
	}
	var info js.ObjectInfo
	if m.Subject != sub || json.Unmarshal(m.Data, &info) != nil || info.Bucket != c.Stream || info.Name != c.Name {
		return nil, invalid
	}
	return &info, nil
}
func (s *session) objectData(ctx context.Context, info *js.ObjectInfo) ([]byte, error) {
	if !token.MatchString(info.NUID) || !token.MatchString(info.Bucket) {
		return nil, invalid
	}
	sub := "$O." + info.Bucket + ".C." + info.NUID
	data := []byte{}
	start := uint64(1)
	for i := uint32(0); i < info.Chunks; i++ {
		m, e := s.get(ctx, "OBJ_"+info.Bucket, map[string]any{"seq": start, "next_by_subj": sub})
		if e != nil {
			return nil, e
		}
		if m.Subject != sub || m.Seq < start || len(data)+len(m.Data) > 1<<20 {
			return nil, invalid
		}
		data = append(data, m.Data...)
		start = m.Seq + 1
	}
	h := sha256.New()
	h.Write(data)
	if uint64(len(data)) != info.Size || js.GetObjectDigestValue(h) != info.Digest {
		return nil, changed
	}
	return data, nil
}
