package natsstudio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func compareCLI(t *testing.T, port int, stream string, report *Report) {
	t.Helper()
	bin := os.Getenv("RIHTIM_NATS_CLI")
	if bin == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--no-context", "--server", fmt.Sprintf("nats://127.0.0.1:%d", port), "stream", "info", stream, "--json")
	for _, v := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(v), "NATS_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	out, e := cmd.Output()
	if e != nil {
		t.Fatal("CLI stream info", e)
	}
	var info nats.StreamInfo
	if json.Unmarshal(out, &info) != nil || info.Config.Name != stream {
		t.Fatal("malformed CLI response")
	}
	v := info.State
	for _, s := range report.Streams {
		if s.Name != stream {
			continue
		}
		want := Stream{stream, fmt.Sprint(v.Msgs), fmt.Sprint(v.Bytes), fmt.Sprint(v.FirstSeq), fmt.Sprint(v.LastSeq), fmt.Sprint(v.Consumers)}
		if s != want {
			t.Fatal("Studio vs CLI", s, want)
		}
		t.Log("matched NATS CLI", s)
		return
	}
	t.Fatal("missing stream", stream)
}

func TestHighTraffic(t *testing.T) {
	port := testServer(t, nil, []string{"-js"})
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	j, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	_, e = j.AddStream(&nats.StreamConfig{Name: "LOAD", Subjects: []string{"load.events"}, Storage: nats.MemoryStorage, MaxMsgs: 2000, AllowRollup: true, Duplicates: 500 * time.Millisecond})
	if e != nil {
		t.Fatal(e)
	}
	var m Manager
	defer m.Close("")
	s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port, Write: true})
	if e != nil {
		t.Fatal(e)
	}
	stream := func() *Report {
		t.Helper()
		r, e := m.Run(s.ID, Command{Op: "streams"})
		if e != nil || r.Inventory == nil || r.Inventory.Status != "ok" || len(r.Inventory.Streams) != 1 {
			t.Fatal("inventory", e)
		}
		return r.Inventory
	}
	payload := func(i int) []byte { return []byte(fmt.Sprintf(`{"i":%d,"large":18446744073709551615}`, i)) }
	start := time.Now()
	for i := 1; i <= 10000; i++ {
		if e := nc.Publish("load.events", payload(i)); e != nil {
			t.Fatal(e)
		}
		if i%500 == 0 {
			if e := nc.FlushTimeout(time.Second); e != nil {
				t.Fatal(e)
			}
			v := stream().Streams[0]
			n, _ := strconv.Atoi(v.Messages)
			last, _ := strconv.Atoi(v.Last)
			if n != min(2000, last) || last > i {
				t.Fatalf("bad sample %#v", v)
			}
		}
	}
	until := time.Now().Add(5 * time.Second)
	r := stream()
	for r.Streams[0].Last != "10000" && time.Now().Before(until) {
		time.Sleep(20 * time.Millisecond)
		r = stream()
	}
	if v := r.Streams[0]; v.First != "8001" || v.Last != "10000" || v.Messages != "2000" {
		t.Fatal(v)
	}
	t.Logf("10000 publishes + concurrent reads in %s", time.Since(start))
	compareCLI(t, port, "LOAD", r)
	if e = j.DeleteMsg("LOAD", 8003); e != nil {
		t.Fatal(e)
	}
	page, e := m.Run(s.ID, Command{Op: "browse", Stream: "LOAD", Sequence: "8001"})
	if e != nil {
		t.Fatal(e)
	}
	var got struct{ Messages []stored }
	if json.Unmarshal([]byte(page.Text), &got) != nil || len(got.Messages) != 20 || page.Next != "8022" {
		t.Fatal("gap ignored")
	}
	for i, x := range got.Messages {
		expected := 8001 + i
		if i >= 2 {
			expected++
		}
		if int(x.Seq) != expected || !bytes.Equal(x.Data, payload(expected)) {
			t.Fatal("sequence or payload mismatch", i)
		}
	}
	id := Command{Op: "send", Stream: "LOAD", Subject: "load.events", Name: "once", Sequence: "10000", Body: "payload"}
	send := func(c Command) (Result, error) {
		r, e := m.Run(s.ID, c)
		if e != nil {
			return Result{}, e
		}
		return m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
	}
	if _, e = send(id); e != nil {
		t.Fatal(e)
	}
	id.Sequence = "10001"
	dup, e := send(id)
	if e != nil || !strings.Contains(dup.Text, `"duplicate": true`) {
		t.Fatal("duplicate", e, dup.Text)
	}
	id.Body = "different"
	if _, e = send(id); e == nil || e.Error() != "uncertain" {
		t.Fatal("false success for reused id", e)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, e = send(id); e != nil {
		t.Fatal("dedup window", e)
	}
	roll := nats.NewMsg("load.events")
	roll.Header.Set("Nats-Rollup", "sub")
	roll.Data = []byte("last")
	ack, e := j.PublishMsg(roll)
	if e != nil {
		t.Fatal(e)
	}
	v := stream().Streams[0]
	if v.Messages != "1" || v.First != fmt.Sprint(ack.Sequence) || v.Last != v.First {
		t.Fatal("rollup", v)
	}
}

func TestCoreOnly(t *testing.T) {
	port := testServer(t, nil, []string{"--port", "4222"})
	r, e := Read(context.Background(), port)
	if e != nil || r.Status == "ok" || r.Streams != nil {
		t.Fatal("Core-only server displayed an empty success", r, e)
	}
}
