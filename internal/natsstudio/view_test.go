package natsstudio

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestFactsAreVerbatim(t *testing.T) {
	data := json.RawMessage(`{"config":{"subjects":["a.>","b"],"max_age":9223372036854775807,"storage":"file"},"state":{"messages":18446744073709551615,"first_seq":0},"cluster":{}}`)
	got := map[string]string{}
	for _, f := range facts(data, streamFacts) {
		got[f.Key] = f.Value
	}
	for k, want := range map[string]string{"config.subjects": "a.>, b", "config.max_age": "9223372036854775807", "state.messages": "18446744073709551615", "state.first_seq": "0"} {
		if got[k] != want {
			t.Errorf("%s = %q", k, got[k])
		}
	}
	// Not sent by the server: absent, not zero.
	for _, k := range []string{"state.last_seq", "state.consumer_count", "cluster.leader"} {
		if v, ok := got[k]; ok {
			t.Errorf("invented %s = %q", k, v)
		}
	}
}

func TestRowsMatchMessages(t *testing.T) {
	port, nc, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "S", Subjects: []string{"s.*"}}); e != nil {
		t.Fatal(e)
	}
	long := strings.Repeat("ş", listedBody+1)
	msg := nats.NewMsg("s.a")
	msg.Header.Add("Trace", "one")
	msg.Header.Add("Trace", "two")
	msg.Data = []byte(`{"n":18446744073709551615}`)
	if _, e := j.PublishMsg(msg); e != nil {
		t.Fatal(e)
	}
	for _, b := range [][]byte{{0, 255}, []byte(long), nil} {
		if _, e := j.Publish("s.b", b); e != nil {
			t.Fatal(e)
		}
	}
	m, s := session1(t, Profile{Port: port})
	r, e := m.Run(s.ID, Command{Op: "browse", Stream: "S", Sequence: "1"})
	if e != nil || len(r.Rows) != 4 {
		t.Fatal(e, len(r.Rows))
	}
	a := r.Rows
	if a[0].Seq != "1" || a[0].Subject != "s.a" || a[0].Body != `{"n":18446744073709551615}` || strings.Count(a[0].Headers, "Trace:") != 2 {
		t.Error("plain", a[0])
	}
	if !a[1].Binary || a[1].Body != "" || a[1].Size != "2" {
		t.Error("binary shown as text", a[1])
	}
	if !a[2].Cut || a[2].Body != strings.Repeat("ş", listedBody) || a[2].Size != fmt.Sprint(len(long)) {
		t.Error("cut not told", a[2].Cut, len(a[2].Body), a[2].Size)
	}
	if a[3].Binary || a[3].Cut || a[3].Size != "0" {
		t.Error("empty", a[3])
	}
	if r, e = m.Run(s.ID, Command{Op: "message", Stream: "S", Sequence: "3"}); e != nil || len(r.Rows) != 1 || r.Rows[0].Cut || r.Rows[0].Body != long {
		t.Error("single message", e)
	}
	if r, e = m.Run(s.ID, Command{Op: "stream", Stream: "S"}); e != nil || len(r.Facts) < 8 {
		t.Error("stream facts", e, r.Facts)
	}
	if _, e = j.AddConsumer("S", &nats.ConsumerConfig{Durable: "c", AckPolicy: nats.AckExplicitPolicy}); e != nil {
		t.Fatal(e)
	}
	r, e = m.Run(s.ID, Command{Op: "consumer", Stream: "S", Name: "c"})
	if e != nil || len(r.Facts) == 0 || r.Facts[0] != (Fact{Key: "num_pending", Value: "4"}) {
		t.Error("consumer facts", e, r.Facts)
	}
	go func() {
		for i := 0; i < 80; i++ {
			nc.Publish("live.x", []byte("hi"))
			nc.Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}()
	r, e = m.Run(s.ID, Command{Op: "live", Subject: "live.*"})
	if e != nil || len(r.Rows) == 0 || r.Rows[0].Body != "hi" || r.Rows[0].Seq != "" || len(r.Facts) != 3 {
		t.Error("live rows", e, len(r.Rows), r.Facts)
	}
}

// A summary may leave something out, never without saying so.
func TestSummaryTellsWhatIsMissing(t *testing.T) {
	port, nc, j := local(t, "-js")
	var subs []string
	for i := 0; i < 60; i++ {
		subs = append(subs, fmt.Sprintf("s.%s.%d", strings.Repeat("x", 20), i))
	}
	if _, e := j.AddStream(&nats.StreamConfig{Name: "S", Subjects: append(subs, "h.*")}); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port, Write: true})
	run := func(c Command) Result {
		t.Helper()
		r, e := m.Run(s.ID, c)
		if e != nil {
			t.Fatal(c.Op, e)
		}
		return r
	}
	for _, f := range run(Command{Op: "stream", Stream: "S"}).Facts {
		if f.Cut != (f.Key == "config.subjects") {
			t.Errorf("%s cut = %v", f.Key, f.Cut)
		}
	}
	for _, v := range []string{"short", strings.Repeat("v", 3000), "\xff\xfe"} {
		msg := nats.NewMsg("h.a")
		msg.Header["K"] = []string{v}
		if _, e := j.PublishMsg(msg); e != nil {
			t.Fatal(e)
		}
	}
	rows := run(Command{Op: "browse", Stream: "S", Sequence: "1"}).Rows
	if len(rows) != 3 || rows[0].HeaderNote != "" || rows[0].Headers != "K: short" || rows[1].HeaderNote != "cut" || rows[2].HeaderNote != "binary" {
		t.Error("stored headers", len(rows), rows[0].HeaderNote, rows[1].HeaderNote, rows[2].HeaderNote)
	}
	go func() {
		msg := nats.NewMsg("live.a")
		msg.Header["B"] = []string{"2"}
		msg.Header["A"] = []string{"1", "1b"}
		for i := 0; i < 80; i++ {
			nc.PublishMsg(msg)
			nc.Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if r := run(Command{Op: "live", Subject: "live.a"}); len(r.Rows) == 0 || r.Rows[0].Headers != "A: 1\r\nA: 1b\r\nB: 2" {
		t.Error("live headers", r.Rows)
	}

	// A deletion stays a deletion whichever way the record is opened.
	kv, e := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "b", History: 5})
	if e != nil {
		t.Fatal(e)
	}
	kv.Put("k", nil)
	kv.Delete("k")
	if r := run(Command{Op: "message", Stream: "KV_b", Sequence: "1"}); r.Rows[0].Operation != "PUT" {
		t.Error("empty value", r.Rows[0].Operation)
	}
	if r := run(Command{Op: "message", Stream: "KV_b", Sequence: "2"}); r.Rows[0].Operation != "DEL" {
		t.Error("deletion by sequence", r.Rows[0].Operation)
	}
	if r := run(Command{Op: "browse", Stream: "KV_b", Sequence: "1"}); len(r.Rows) != 2 || r.Rows[1].Operation != "DEL" {
		t.Error("deletion while browsing")
	}
	if r := run(Command{Op: "message", Stream: "S", Sequence: "1"}); r.Rows[0].Operation != "" {
		t.Error("ordinary message", r.Rows[0].Operation)
	}

	// Nothing is stored for a repeated message id. The answer has to say it.
	send := func() string {
		r := run(Command{Op: "send", Stream: "S", Subject: "h.b", Name: "same", Sequence: map[bool]string{true: "3", false: "4"}[lastSeq(t, j) == 3], Body: "x"})
		for _, f := range run(Command{Op: "commit", Name: r.Challenge}).Facts {
			if f.Key == "duplicate" {
				return f.Value
			}
		}
		return ""
	}
	if a, b := send(), send(); a != "false" || b != "true" {
		t.Errorf("duplicate = %q then %q", a, b)
	}
	if n := lastSeq(t, j); n != 4 {
		t.Error("stored twice", n)
	}
}

func lastSeq(t *testing.T, j nats.JetStreamContext) uint64 {
	t.Helper()
	i, e := j.StreamInfo("S")
	if e != nil {
		t.Fatal(e)
	}
	return i.State.LastSeq
}
