package natsstudio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// A sender whose message was confirmed must find it again, unless the message
// was part of what the user confirmed to delete. The messages here arrive
// while the deletion runs, at a different moment each time.
func TestDeleteLosesNoConfirmedMessage(t *testing.T) {
	port, _, j := local(t, "-js")
	m, s := session1(t, Profile{Port: port, Write: true})
	deleted, saved := 0, 0
	for i := 0; i < 300; i++ {
		name := fmt.Sprintf("D%d", i)
		if _, e := j.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}, Storage: nats.MemoryStorage}); e != nil {
			t.Fatal(e)
		}
		if _, e := j.Publish(name, []byte("old")); e != nil {
			t.Fatal(e)
		}
		r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: name})
		if e != nil {
			t.Fatal(e)
		}
		stored := make(chan bool)
		done := make(chan struct{})
		go func() {
			if i%10 == 9 {
				<-done // This one is not disturbed, however slow the machine is.
			}
			time.Sleep(time.Duration(i%60) * 25 * time.Microsecond)
			_, e := j.Publish(name, []byte("new"), nats.RetryAttempts(0), nats.AckWait(2*time.Second))
			stored <- e == nil
		}()
		_, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
		close(done)
		confirmed := <-stored
		info, missing := j.StreamInfo(name)
		switch {
		case e == nil:
			deleted++
			if confirmed {
				t.Fatalf("round %d: a confirmed message was deleted unseen", i)
			}
			if missing != nats.ErrStreamNotFound {
				t.Fatal("reported as deleted", missing)
			}
		case e == kept || e == changed:
			saved++
			if missing != nil || !reflect.DeepEqual(info.Config.Subjects, []string{name}) {
				t.Fatal("not as before", missing, info)
			}
			if want := map[bool]uint64{true: 2, false: 1}[confirmed]; info.State.Msgs != want {
				t.Fatalf("%d messages, want %d", info.State.Msgs, want)
			}
		default:
			t.Fatal(e)
		}
	}
	t.Logf("deleted %d, kept %d", deleted, saved)
	if deleted == 0 || saved == 0 {
		t.Error("both outcomes have to occur to prove anything")
	}
}

// Every kind of stream can be closed to writers and gets its exact config back.
func TestHoldAndReopen(t *testing.T) {
	port, _, j := local(t, "-js")
	m, s := session1(t, Profile{Port: port, Write: true})
	cur := m.current
	kinds := map[string]*nats.StreamConfig{
		"plain":     {},
		"workqueue": {Retention: nats.WorkQueuePolicy},
		"interest":  {Retention: nats.InterestPolicy},
		"noack":     {NoAck: true},
		"small":     {MaxMsgSize: 4, Description: "tiny <messages>"},
		"full":      {MaxMsgs: 2, Discard: nats.DiscardNew},
		"rules":     {DenyDelete: true, DenyPurge: true, AllowDirect: true, MaxMsgsPerSubject: 9, Metadata: map[string]string{"team": "a"}},
		"transform": {SubjectTransform: &nats.SubjectTransformConfig{Source: "transform.>", Destination: "moved.>"}},
	}
	for name, c := range kinds {
		c.Name, c.Subjects, c.Storage = name, []string{name + ".>"}, nats.MemoryStorage
		t.Run(name, func(t *testing.T) {
			if _, e := j.AddStream(c); e != nil {
				t.Fatal(e)
			}
			filter := name + ".a"
			if name == "transform" {
				filter = "moved.a"
			}
			if _, e := j.AddConsumer(name, &nats.ConsumerConfig{Durable: "reader", FilterSubject: filter, AckPolicy: nats.AckExplicitPolicy}); e != nil {
				t.Fatal(e)
			}
			for i := 0; i < 2; i++ {
				// Without acks this times out although it is stored.
				j.Publish(name+".a", []byte("x"), nats.AckWait(200*time.Millisecond))
			}
			before, e := j.StreamInfo(name)
			if e != nil || before.State.Msgs != 2 {
				t.Fatal(e, before)
			}
			r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: name})
			if e != nil {
				t.Fatal(e)
			}
			var plan deletion
			if e := json.Unmarshal([]byte(cur.pending.proof), &plan); e != nil {
				t.Fatal(e)
			}
			if e := cur.closeToWriters(context.Background(), name, plan); e != nil {
				t.Fatal("close", e)
			}
			if _, e := j.Publish(name+".a", []byte("x"), nats.RetryAttempts(0), nats.AckWait(200*time.Millisecond)); e == nil {
				t.Fatal("still open to writers")
			}
			if !cur.unchanged(context.Background(), name, plan) {
				t.Fatal("closing changed the records")
			}
			if e := cur.reopen(context.Background(), name, plan); e != nil {
				t.Fatal("reopen", e)
			}
			after, e := j.StreamInfo(name)
			if e != nil || !reflect.DeepEqual(before.Config, after.Config) || before.State.LastSeq != after.State.LastSeq || after.State.Msgs != 2 {
				t.Fatalf("%v\n%+v\n%+v", e, before, after)
			}
			if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
				t.Fatal("delete", e)
			}
			if _, e = j.StreamInfo(name); e != nats.ErrStreamNotFound {
				t.Fatal(e)
			}
		})
	}
	t.Run("mirror", func(t *testing.T) {
		if _, e := j.AddStream(&nats.StreamConfig{Name: "origin", Subjects: []string{"origin"}, Storage: nats.MemoryStorage}); e != nil {
			t.Fatal(e)
		}
		if _, e := j.AddStream(&nats.StreamConfig{Name: "copy", Mirror: &nats.StreamSource{Name: "origin"}, Storage: nats.MemoryStorage}); e != nil {
			t.Fatal(e)
		}
		confirm(t, m, s.ID, Command{Op: "deleteStream", Stream: "copy"})
		if _, e := j.StreamInfo("origin"); e != nil {
			t.Fatal(e)
		}
	})
}

// A user who may delete but not update is told so, and nothing happens.
func TestDeleteWithoutUpdatePermission(t *testing.T) {
	port, j := restricted(t)
	if _, e := j.AddStream(&nats.StreamConfig{Name: "S", Subjects: []string{"s"}, Storage: nats.MemoryStorage}); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port, User: "some", Password: "p", Write: true})
	r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: "S"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != refused {
		t.Fatal(e)
	}
	if info, e := j.StreamInfo("S"); e != nil || info.Config.Subjects[0] != "s" {
		t.Fatal(e, info)
	}
}

func restricted(t *testing.T) (int, nats.JetStreamContext) {
	t.Helper()
	dir := t.TempDir()
	conf := `jetstream {store_dir: "/tmp/store"}
authorization {users: [{user: all, password: p}, {user: some, password: p, permissions: {publish: {deny: "$JS.API.STREAM.UPDATE.>"}}}]}
`
	if e := os.WriteFile(filepath.Join(dir, "nats.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	port := testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	nc, e := nats.Connect(fmt.Sprintf("nats://all:p@127.0.0.1:%d", port), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(nc.Close)
	j, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	return port, j
}

// cable passes bytes between the panel and the server until it is cut.
type cable struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
	on    func(sent string)
}

func newCable(t *testing.T, port int) (*cable, int) {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	c := &cable{Listener: l}
	t.Cleanup(func() { l.Close(); c.cut() })
	go func() {
		for {
			in, e := l.Accept()
			if e != nil {
				return
			}
			out, e := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if e != nil {
				in.Close()
				continue
			}
			c.mu.Lock()
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go func() { io.Copy(in, out); in.Close() }()
			go func() {
				defer out.Close()
				buf := make([]byte, 65536)
				for {
					n, e := in.Read(buf)
					if e != nil {
						return
					}
					c.mu.Lock()
					on := c.on
					c.mu.Unlock()
					if _, e = out.Write(buf[:n]); e != nil {
						return
					}
					if on != nil {
						on(string(buf[:n]))
					}
				}
			}()
		}
	}()
	return c, l.Addr().(*net.TCPAddr).Port
}

func (c *cable) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.conns {
		x.Close()
	}
	c.conns, c.on = nil, nil
}

func (c *cable) when(f func(string)) { c.mu.Lock(); c.on = f; c.mu.Unlock() }

// connected tells whether the manager still has a session.
func connected(m *Manager) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current != nil
}

// Nothing the panel sends passes the cable while its callback runs, so the
// deletion itself cannot have been asked for yet.
//
// The connection is lost, or the panel is closed, right after the stream was
// closed to its writers. It must not stay that way.
func TestInterruptedDeletionIsUndone(t *testing.T) {
	port, _, j := local(t, "-js")
	for _, how := range []string{"connection lost", "panel closed", "app quits"} {
		t.Run(how, func(t *testing.T) {
			name := strings.ReplaceAll(how, " ", "_")
			if _, e := j.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}, Storage: nats.MemoryStorage}); e != nil {
				t.Fatal(e)
			}
			c, through := newCable(t, port)
			m, s := session1(t, Profile{Port: through, Write: true})
			r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: name})
			if e != nil {
				t.Fatal(e)
			}
			quit := make(chan struct{})
			var once sync.Once
			c.when(func(sent string) {
				if strings.Contains(sent, "STREAM.UPDATE."+name) {
					once.Do(func() {
						switch how {
						case "connection lost":
							c.cut()
						case "panel closed":
							m.Close(s.ID)
						case "app quits":
							go func() { m.Shutdown(5 * time.Second); close(quit) }()
							for connected(m) {
								time.Sleep(time.Millisecond)
							}
						}
					})
				}
			})
			_, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
			if how == "app quits" {
				<-quit
			}
			info, missing := j.StreamInfo(name)
			if e != kept || missing != nil || info.Config.Subjects[0] != name {
				t.Fatal("left closed to writers", e, missing, info)
			}
			if _, e := j.Publish(name, nil); e != nil {
				t.Fatal(e)
			}
		})
	}
}

// If the server cannot be reached again, the panel has to say that the stream
// may be closed, not that everything is as before.
func TestHoldThatCannotBeUndone(t *testing.T) {
	old := reopenLimit
	reopenLimit = time.Second
	defer func() { reopenLimit = old }()
	port, _, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "S", Subjects: []string{"s"}, Storage: nats.MemoryStorage}); e != nil {
		t.Fatal(e)
	}
	c, through := newCable(t, port)
	m, s := session1(t, Profile{Port: through, Write: true})
	r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: "S"})
	if e != nil {
		t.Fatal(e)
	}
	c.when(func(sent string) {
		if strings.Contains(sent, "STREAM.UPDATE.S") {
			c.Listener.Close()
			c.cut()
		}
	})
	if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != held {
		t.Fatal(e)
	}
}

// The server reads a whole stream for a snapshot. Too large a stream is turned
// down before that.
func TestSnapshotOfLargeStreamIsNotStarted(t *testing.T) {
	old := maxSnapshot
	maxSnapshot = 1000
	defer func() { maxSnapshot = old }()
	port, nc, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "BIG", Subjects: []string{"big"}}); e != nil {
		t.Fatal(e)
	}
	if _, e := j.Publish("big", make([]byte, 2000)); e != nil {
		t.Fatal(e)
	}
	asked, e := nc.SubscribeSync("$JS.API.STREAM.SNAPSHOT.>")
	if e != nil {
		t.Fatal(e)
	}
	nc.Flush()
	m, s := session1(t, Profile{Port: port})
	if _, e := m.RunFile(s.ID, Command{Op: "snapshot", Stream: "BIG"}, t.TempDir()+"/big.rnats"); e != limit {
		t.Fatal(e)
	}
	nc.Flush()
	if n, _, _ := asked.Pending(); n != 0 {
		t.Fatal("the server was asked to read it")
	}
}
