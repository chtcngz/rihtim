package natsstudio

import (
	"bytes"
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func settle(limit int) (goroutines int, heap uint64) {
	for i := 0; i < 100; i++ {
		if goroutines = runtime.NumGoroutine(); goroutines <= limit {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return goroutines, m.HeapAlloc
}

// The panel is opened, used, left halfway and closed over and over. Neither
// goroutines nor memory may be left behind.
func TestNothingIsLeftBehind(t *testing.T) {
	port, _, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "S", Subjects: []string{"s"}, Storage: nats.MemoryStorage}); e != nil {
		t.Fatal(e)
	}
	if _, e := j.Publish("s", bytes.Repeat([]byte("x"), 900<<10)); e != nil {
		t.Fatal(e)
	}
	var m Manager
	p := Profile{Host: "127.0.0.1", Port: port, Write: true}
	round := func(i int) {
		s, e := m.Open(context.Background(), p)
		if e != nil {
			t.Fatal(e)
		}
		for _, c := range []Command{{Op: "streams"}, {Op: "message", Stream: "S", Sequence: "1"}, {Op: "publish", Subject: "x", Body: "y"}} {
			if _, e := m.Run(s.ID, c); e != nil {
				t.Fatal(c.Op, e)
			}
		}
		switch i % 3 {
		case 0: // closed while it listens
			done := make(chan error)
			go func() { _, e := m.Run(s.ID, Command{Op: "live", Subject: "quiet.x"}); done <- e }()
			time.Sleep(5 * time.Millisecond)
			m.Close(s.ID)
			if e := <-done; e != closed {
				t.Fatal(e)
			}
		case 1: // closed while the next one connects
			done := make(chan struct{})
			go func() { m.Open(context.Background(), p); close(done) }()
			m.Close("")
			<-done
		}
		m.Close("")
	}
	for i := 0; i < 6; i++ {
		round(i)
	}
	g0, h0 := settle(0)
	for i := 0; i < 60; i++ {
		round(i)
	}
	g1, h1 := settle(g0)
	t.Logf("60 sessions: goroutines %d -> %d, heap %d -> %d KiB", g0, g1, h0>>10, h1>>10)
	if g1 > g0 {
		t.Error("goroutines left")
	}
	if h1 > h0+4<<20 {
		t.Error("memory left")
	}

	// One session kept open for long.
	s, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close("")
	read := func(n int) {
		for i := 0; i < n; i++ {
			if _, e := m.Run(s.ID, Command{Op: "message", Stream: "S", Sequence: "1"}); e != nil {
				t.Fatal(e)
			}
		}
	}
	read(5)
	g0, h0 = settle(0)
	read(60)
	g1, h1 = settle(g0)
	t.Logf("60 large reads: goroutines %d -> %d, heap %d -> %d KiB", g0, g1, h0>>10, h1>>10)
	if g1 > g0 || h1 > h0+4<<20 {
		t.Error("an open session grows")
	}
}
