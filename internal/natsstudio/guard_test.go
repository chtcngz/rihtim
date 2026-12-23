package natsstudio

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// A second client works on the same file streams between backup, preview and
// commit. Nothing may be applied on a plan or backup that no longer matches.
func TestGuardRaces(t *testing.T) {
	port := testServer(t, nil, []string{"-js"})
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	other, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	var m Manager
	defer m.Close("")
	s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port, Write: true})
	if e != nil {
		t.Fatal(e)
	}
	setup := func(t *testing.T, name string) *nats.Subscription {
		t.Helper()
		if _, e := other.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}}); e != nil {
			t.Fatal(e)
		}
		for i := 0; i < 3; i++ {
			if _, e := other.Publish(name, []byte("x")); e != nil {
				t.Fatal(e)
			}
		}
		sub, e := other.PullSubscribe(name, "reader")
		if e != nil {
			t.Fatal(e)
		}
		return sub
	}
	ack := func(t *testing.T, sub *nats.Subscription) {
		t.Helper()
		msgs, e := sub.Fetch(1, nats.MaxWait(3*time.Second))
		if e != nil || len(msgs) != 1 {
			t.Fatal("fetch", e)
		}
		if e = msgs[0].AckSync(); e != nil {
			t.Fatal(e)
		}
	}
	backup := func(t *testing.T, name string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "s.rnats")
		if _, e := m.RunFile(s.ID, Command{Op: "snapshot", Stream: name}, path); e != nil {
			t.Fatal("snapshot", e)
		}
		return path
	}
	commit := func(r Result) error {
		_, e := m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
		return e
	}

	// With limits retention an ack changes no stream counter, only the consumer.
	t.Run("consumer moved after backup", func(t *testing.T) {
		sub := setup(t, "MOVED")
		backup(t, "MOVED")
		ack(t, sub)
		for _, c := range []Command{{Op: "deleteConsumer", Stream: "MOVED", Name: "reader"}, {Op: "deleteStream", Stream: "MOVED"}} {
			if _, e := m.Run(s.ID, c); e != needBackup {
				t.Errorf("%s accepted a backup with an older consumer position: %v", c.Op, e)
			}
		}
		backup(t, "MOVED")
		r, e := m.Run(s.ID, Command{Op: "deleteConsumer", Stream: "MOVED", Name: "reader"})
		if e != nil {
			t.Fatal("current backup refused", e)
		}
		if e = commit(r); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("consumer moved after preview", func(t *testing.T) {
		sub := setup(t, "PREVIEW")
		backup(t, "PREVIEW")
		r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: "PREVIEW"})
		if e != nil {
			t.Fatal(e)
		}
		ack(t, sub)
		if e = commit(r); e != changed {
			t.Error("stale consumer position committed", e)
		}
		if _, e = other.StreamInfo("PREVIEW"); e != nil {
			t.Error("stream lost", e)
		}
	})
	t.Run("archive changed after preview", func(t *testing.T) {
		setup(t, "FILE")
		path := backup(t, "FILE")
		r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: "FILE"})
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Truncate(path, 100); e != nil {
			t.Fatal(e)
		}
		if e = commit(r); e != changed {
			t.Fatal("deleted without its backup", e)
		}
		if _, e = other.StreamInfo("FILE"); e != nil {
			t.Fatal("stream lost", e)
		}
	})
	t.Run("config changed after preview", func(t *testing.T) {
		setup(t, "CONF")
		backup(t, "CONF")
		r, e := m.Run(s.ID, Command{Op: "limits", Stream: "CONF", Body: `{"max_msgs":1}`})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = other.UpdateStream(&nats.StreamConfig{Name: "CONF", Subjects: []string{"CONF"}, Description: "other"}); e != nil {
			t.Fatal(e)
		}
		if e = commit(r); e != changed {
			t.Fatal("limits applied to a changed config", e)
		}
		if info, e := other.StreamInfo("CONF"); e != nil || info.State.Msgs != 3 {
			t.Fatal("messages lost", e)
		}
	})
	t.Run("recreated stream", func(t *testing.T) {
		setup(t, "AGAIN")
		backup(t, "AGAIN")
		if e := other.DeleteStream("AGAIN"); e != nil {
			t.Fatal(e)
		}
		setup(t, "AGAIN")
		if _, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: "AGAIN"}); e != needBackup {
			t.Fatal("backup of an earlier stream accepted", e)
		}
	})
}

// A snapshot that could not be matched with the stream leaves no file behind
// that looks like a good backup.
func TestSnapshotUnverified(t *testing.T) {
	port := testServer(t, nil, []string{"-js"})
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	other, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = other.AddStream(&nats.StreamConfig{Name: "BUSY", Subjects: []string{"busy"}}); e != nil {
		t.Fatal(e)
	}
	if _, e = other.Publish("busy", []byte("x")); e != nil {
		t.Fatal(e)
	}
	// Write as soon as the snapshot is asked for.
	if _, e = nc.Subscribe("$JS.API.STREAM.SNAPSHOT.BUSY", func(*nats.Msg) {
		for i := 0; i < 200; i++ {
			nc.Publish("busy", []byte("y"))
		}
		nc.Flush()
	}); e != nil {
		t.Fatal(e)
	}
	nc.Flush()
	var m Manager
	defer m.Close("")
	s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port, Write: true})
	if e != nil {
		t.Fatal(e)
	}
	// The snapshot can be faster than the other client. Then ask again.
	var path string
	for i := 0; i < 50; i++ {
		path = filepath.Join(t.TempDir(), "busy.rnats")
		if _, e = m.RunFile(s.ID, Command{Op: "snapshot", Stream: "BUSY"}, path); e != nil {
			break
		}
	}
	if e != changed {
		t.Fatal(e)
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("unverified snapshot kept", e)
	}
}

func TestTokenLogin(t *testing.T) {
	port := testServer(t, nil, []string{"-js", "--auth", "test-token"})
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: port, Token: "wrong"}
	if _, e := m.Open(context.Background(), p); e == nil || e.Error() != "auth" {
		t.Fatal("wrong token", e)
	}
	p.Token = "test-token"
	s, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if r, e := m.Run(s.ID, Command{Op: "streams"}); e != nil || r.Inventory.Status != "ok" {
		t.Fatal(e)
	}
}

// The peer takes the message and never confirms. The answer is unknown, never
// a success and never a plain failure that invites a retry.
func TestLostConfirmation(t *testing.T) {
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	taken := make(chan struct{})
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "INFO {\"server_id\":\"local\",\"proto\":1,\"max_payload\":1048576}\r\n")
		scan := bufio.NewScanner(conn)
		silent := false
		for scan.Scan() {
			line := scan.Text()
			switch {
			case strings.HasPrefix(line, "PUB $SYS.REQ.USER.INFO "):
				body := `{"server":{"id":"local"},"data":{"account":"A"}}`
				fmt.Fprintf(conn, "MSG %s 1 %d\r\n%s\r\n", strings.Fields(line)[2], len(body), body)
			case strings.HasPrefix(line, "PUB orders "):
				silent = true
				close(taken)
			case line == "PING" && !silent:
				fmt.Fprint(conn, "PONG\r\n")
			}
		}
	}()
	var m Manager
	defer m.Close("")
	s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Write: true})
	if e != nil || !s.Write {
		t.Fatal(e, s.Write)
	}
	r, e := m.Run(s.ID, Command{Op: "publish", Subject: "orders", Body: "x"})
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { _, e := m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); done <- e }()
	select {
	case <-taken:
	case <-time.After(3 * time.Second):
		t.Fatal("message not sent")
	}
	m.Close(s.ID)
	select {
	case e := <-done:
		if e == nil || e.Error() != "uncertain" {
			t.Fatal("lost confirmation reported as", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("commit not cancelled")
	}
}

// The system account cannot see another account's single-replica streams on
// an offline node, so the preview has to say so.
func TestRetirePreviewWarns(t *testing.T) {
	m := membership{Size: 4, Leader: "leader", Peer: "id", Quorum: 3, Replicas: []metaPeer{{Name: "lost", Peer: "a", Offline: true}, {Name: "b", Peer: "b", Current: true}, {Name: "c", Peer: "c", Current: true}}}
	text, e := m.preview()
	var v struct {
		Impact     string
		Membership membership
	}
	if e != nil || json.Unmarshal([]byte(text), &v) != nil || !strings.Contains(v.Impact, "single replica") || v.Membership.Size != 4 {
		t.Fatal(text, e)
	}
}
