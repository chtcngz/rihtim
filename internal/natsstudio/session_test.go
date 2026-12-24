package natsstudio

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestProfile(t *testing.T) {
	for _, p := range []Profile{
		{Host: "server.test", Port: 4222}, {Host: "a,b", TLS: true, Port: 4222}, {Host: "127.0.0.1", Port: 0},
		{Host: "::1", Port: 4222, Token: "x", User: "a"}, {Host: "::1", Port: 4222, Domain: "foo.*"},
	} {
		if _, _, e := options(p); e == nil {
			t.Fatal("accepted invalid profile")
		}
	}
	for _, p := range []Profile{{Host: "::1", Port: 4222}, {Host: "server.test", Port: 4222, TLS: true}} {
		if _, _, e := options(p); e != nil {
			t.Fatal(e)
		}
	}
}

func TestInvalidPlans(t *testing.T) {
	for _, c := range []Command{
		{Op: "createStream", Stream: "orders", Body: `{"subjects":["$JS.>"]}`},
		{Op: "createStream", Stream: "orders", Body: `{"subjects":["orders"],"name":"other"}`},
		{Op: "updateConsumer", Body: `{"durable_name":"another"}`},
		{Op: "updateStream", Body: `{"sealed":true}`},
	} {
		if _, e := configPatch(c, nil); e == nil {
			t.Fatal("accepted", c.Op)
		}
	}
	for _, v := range []string{"-1", "18446744073709551616", "01", "1e3"} {
		if _, e := seq(v); e == nil {
			t.Fatal(v)
		}
	}
	if _, e := data(Command{Binary: true, Body: "not base64"}); e == nil {
		t.Fatal("bad base64 accepted")
	}
}

func exerciseStudio(t *testing.T, port int, nc *nats.Conn) {
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: port}
	ro, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Run(ro.ID, Command{Op: "publish", Subject: "test"}); e == nil {
		t.Fatal("read-only publish")
	}
	p.Write = true
	s, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Run(ro.ID, Command{Op: "streams"}); e != closed {
		t.Fatal("stale connection")
	}
	run := func(c Command) Result {
		t.Helper()
		r, e := m.Run(s.ID, c)
		if e != nil {
			t.Fatalf("%s: %v", c.Op, e)
		}
		return r
	}
	apply := func(c Command) Result {
		t.Helper()
		r := run(c)
		if r.Challenge == "" {
			t.Fatal("missing preview")
		}
		r = run(Command{Op: "commit", Name: r.Challenge})
		if !json.Valid([]byte(r.Text)) {
			t.Fatal("invalid result")
		}
		return r
	}
	run(Command{Op: "account"})
	run(Command{Op: "streams"})
	run(Command{Op: "message", Stream: "orders", Sequence: "1"})
	run(Command{Op: "browse", Stream: "orders", Sequence: "1"})
	run(Command{Op: "consumers", Stream: "orders"})
	info, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	check, e := info.StreamInfo("orders")
	if e != nil || check.State.Msgs != 1 || check.State.Consumers != 0 {
		t.Fatal("browse changed work queue", e)
	}
	run(Command{Op: "subjects", Stream: "orders"})
	if _, e = info.AddStream(&nats.StreamConfig{Name: "interest", Subjects: []string{"events"}, Retention: nats.InterestPolicy}); e != nil {
		t.Fatal(e)
	}
	if _, e = info.AddConsumer("interest", &nats.ConsumerConfig{Durable: "audit", AckPolicy: nats.AckExplicitPolicy}); e != nil {
		t.Fatal(e)
	}
	msg := nats.NewMsg("events")
	msg.Header.Add("Trace", "one")
	msg.Header.Add("Trace", "two")
	msg.Data = []byte{0, 255}
	if _, e = info.PublishMsg(msg); e != nil {
		t.Fatal(e)
	}
	// The server counts a new message for a consumer just after it has answered
	// the publish, so on a busy machine the count can still be 0 here.
	before, e := info.ConsumerInfo("interest", "audit")
	for end := time.Now().Add(10 * time.Second); e == nil && before.NumPending != 1 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
		before, e = info.ConsumerInfo("interest", "audit")
	}
	if e != nil || before.NumPending != 1 {
		t.Fatal("message not counted for its consumer", e)
	}
	rec := run(Command{Op: "message", Stream: "interest", Sequence: "1"})
	var raw stored
	if json.Unmarshal([]byte(rec.Text), &raw) != nil || string(raw.Data) != string(msg.Data) || strings.Count(string(raw.Headers), "Trace:") != 2 || raw.Text != nil {
		t.Fatal("lossy message")
	}
	run(Command{Op: "browse", Stream: "interest", Sequence: "1"})
	after, e := info.ConsumerInfo("interest", "audit")
	if e != nil || after.NumPending != 1 || before.NumPending != after.NumPending || before.AckFloor.Stream != after.AckFloor.Stream || after.NumAckPending != 0 || after.Delivered.Stream != 0 {
		t.Fatal("read affected delivery", e)
	}
	if _, e = m.Run(s.ID, Command{Op: "message", Stream: "orders", Sequence: "2"}); e == nil {
		t.Fatal("missing sequence")
	}
	sub, e := nc.Subscribe("ask", func(msg *nats.Msg) { msg.Respond(msg.Data) })
	if e != nil {
		t.Fatal(e)
	}
	defer sub.Unsubscribe()
	nc.Flush()
	apply(Command{Op: "request", Subject: "ask", Body: "hello"})
	apply(Command{Op: "publish", Subject: "unrouted", Body: "hello"})
	apply(Command{Op: "createStream", Stream: "DEMO", Body: `{"subjects":["test.demo"],"storage":"memory"}`})
	apply(Command{Op: "updateStream", Stream: "DEMO", Body: `{"description":"hello"}`})
	apply(Command{Op: "send", Stream: "DEMO", Name: "id1", Subject: "test.demo", Sequence: "0", Binary: true, Body: "AP8="})
	apply(Command{Op: "replay", Stream: "DEMO", Name: "id2", Subject: "test.demo", Sequence: "1", Body: "DEMO", Offset: "1"})
	if !strings.Contains(run(Command{Op: "message", Stream: "DEMO", Sequence: "2"}).Text, "AP8=") {
		t.Fatal("binary mismatch")
	}
	apply(Command{Op: "createConsumer", Stream: "DEMO", Name: "reader", Body: `{"max_ack_pending":4}`})
	apply(Command{Op: "pauseConsumer", Stream: "DEMO", Name: "reader", Body: time.Now().UTC().Add(time.Hour).Format(time.RFC3339)})
	apply(Command{Op: "resumeConsumer", Stream: "DEMO", Name: "reader"})
	apply(Command{Op: "updateConsumer", Stream: "DEMO", Name: "reader", Body: `{"max_ack_pending":7}`})
	run(Command{Op: "consumer", Stream: "DEMO", Name: "reader"})
	reset := Command{Op: "resetConsumer", Stream: "DEMO", Name: "reader", Sequence: "2"}
	if strings.HasPrefix(s.Version, "2.15.") {
		apply(reset)
	} else if _, e := m.Run(s.ID, reset); e != unsupported {
		t.Fatal("unsupported reset", e)
	}
	apply(Command{Op: "deleteConsumer", Stream: "DEMO", Name: "reader"})
	apply(Command{Op: "deleteMessage", Stream: "DEMO", Sequence: "1"})
	apply(Command{Op: "purge", Stream: "DEMO", Sequence: "2"})
	r := run(Command{Op: "deleteStream", Stream: "DEMO"})
	nc.Publish("test.demo", []byte("concurrent"))
	nc.Flush()
	if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != changed && e != kept {
		t.Fatal("stale preview", e)
	}
	apply(Command{Op: "deleteStream", Stream: "DEMO"})
	apply(Command{Op: "createStream", Stream: "FILES", Body: `{"subjects":["file.data"],"storage":"file"}`})
	apply(Command{Op: "send", Stream: "FILES", Subject: "file.data", Sequence: "0", Name: "snapshot1", Body: "snapshot-test"})
	if _, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: "FILES"}); e != needBackup {
		t.Fatal("missing backup gate", e)
	}
	path := t.TempDir() + "/test.rnats"
	if _, e := m.RunFile(s.ID, Command{Op: "snapshot", Stream: "FILES"}, path); e != nil {
		t.Fatal("snapshot", e)
	}
	apply(Command{Op: "deleteStream", Stream: "FILES"})
	restore, e := m.RunFile(s.ID, Command{Op: "restore", Stream: "FILES"}, path)
	if e != nil {
		t.Fatal("restore preview", e)
	}
	run(Command{Op: "commit", Name: restore.Challenge})
	if _, e := m.Run(s.ID, Command{Op: "commit", Name: restore.Challenge}); e != changed {
		t.Fatal("reused confirmation", e)
	}
	file, e := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = file.Write([]byte("tamper")); e != nil {
		t.Fatal(e)
	}
	file.Close()
	if _, _, _, _, e = openArchive(Command{file: path, Stream: "FILES"}); e != invalid {
		t.Fatal("corrupt archive accepted")
	}
	if !strings.Contains(run(Command{Op: "message", Stream: "FILES", Sequence: "1"}).Text, "snapshot-test") {
		t.Fatal("restore mismatch")
	}
	apply(Command{Op: "send", Stream: "FILES", Subject: "file.data", Sequence: "1", Name: "snapshot2", Body: "new"})
	limits := Command{Op: "limits", Stream: "FILES", Body: `{"max_msgs":1}`}
	if _, e := m.Run(s.ID, limits); e != needBackup {
		t.Fatal("stale receipt accepted", e)
	}
	if _, e := m.RunFile(s.ID, Command{Op: "snapshot", Stream: "FILES"}, t.TempDir()+"/limits.rnats"); e != nil {
		t.Fatal(e)
	}
	apply(limits)
	limited, e := info.StreamInfo("FILES")
	if e != nil || limited.State.Msgs != 1 || limited.State.FirstSeq != 2 {
		t.Fatal("limit was not applied", e)
	}
	apply(Command{Op: "createKV", Stream: "prefs", Sequence: "5"})
	apply(Command{Op: "putKey", Stream: "prefs", Name: "color", Sequence: "0", Body: "red"})
	apply(Command{Op: "putKey", Stream: "prefs", Name: "color", Sequence: "1", Body: "blue"})
	if keys := run(Command{Op: "keys", Stream: "prefs"}); len(keys.Items) != 1 || keys.Items[0] != "color" {
		t.Fatal("key index", keys)
	}
	run(Command{Op: "key", Stream: "prefs", Name: "color"})
	h := run(Command{Op: "history", Stream: "prefs", Name: "color", Sequence: "1"})
	if !strings.Contains(h.Text, "blue") || !strings.Contains(h.Text, "red") {
		t.Fatal("missing history")
	}
	apply(Command{Op: "deleteKey", Stream: "prefs", Name: "color", Sequence: "2"})
	apply(Command{Op: "purgeKey", Stream: "prefs", Name: "color", Sequence: "3"})
	apply(Command{Op: "createBucket", Stream: "files"})
	apply(Command{Op: "putObject", Stream: "files", Name: "a.txt", Body: "hello"})
	if objects := run(Command{Op: "objects", Stream: "files"}); len(objects.Items) != 1 || objects.Items[0] != "a.txt" {
		t.Fatal("object index", objects)
	}
	if !strings.Contains(run(Command{Op: "object", Stream: "files", Name: "a.txt"}).Text, "hello") {
		t.Fatal("object mismatch")
	}
	apply(Command{Op: "deleteObject", Stream: "files", Name: "a.txt"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 120; i++ {
			nc.Publish("live.event", []byte("live"))
			nc.Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}()
	r = run(Command{Op: "live", Subject: "live.*"})
	<-done
	if !strings.Contains(r.Text, "live.event") {
		t.Fatal("empty live sample")
	}
	m.Close(s.ID)
	if _, e = m.Run(s.ID, Command{Op: "streams"}); e != closed {
		t.Fatal("closed session")
	}
}
