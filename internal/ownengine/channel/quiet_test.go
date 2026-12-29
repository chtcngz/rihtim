package channel

import (
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// stall is a connection that can be stopped: what WSL's is while its virtual machine stands still.
type stall struct {
	net.Conn
	open chan struct{}
}

func (s *stall) Write(b []byte) (int, error) {
	<-s.open
	return s.Conn.Write(b)
}

// A computer that wakes up, or whose WSL does not answer for a while: whoever asked is answered late,
// and nothing is cut. Cutting it ends the distribution, and every container with it.
func TestNothingIsCutWhileTheOtherSideStandsStill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x, y := net.Pipe()
		here := &stall{x, make(chan struct{})}
		a, err := Client(here)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Server(y)
		if err != nil {
			t.Fatal(err)
		}
		go b.Serve(func(_ Kind, _ int, c net.Conn) { io.Copy(c, c); c.Close() })
		go func() { time.Sleep(4 * time.Minute); close(here.open) }()
		c, err := a.Dial(Docker, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write([]byte("hello")); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 5)
		if _, err := io.ReadFull(c, got); err != nil || a.IsClosed() || b.IsClosed() {
			t.Errorf("%q %v; closed: %v %v", got, err, a.IsClosed(), b.IsClosed())
		}
		c.Close()
		a.Close()
		b.Close()
	})
}

// docker run -i and docker exec -i for longer than minutes: their input ends at once, and what they
// print comes hours later.
func TestAnswerLongAfterTheInputEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := pair(t)
		go b.Serve(func(_ Kind, _ int, c net.Conn) {
			io.ReadAll(c)
			time.Sleep(3 * time.Hour)
			io.WriteString(c, "done")
			c.Close()
		})
		c, err := a.Dial(Docker, 0)
		if err != nil {
			t.Fatal(err)
		}
		c.(Conn).CloseWrite()
		if out, err := io.ReadAll(c); err != nil || string(out) != "done" {
			t.Errorf("%q %v", out, err)
		}
		c.Close()
		a.Close()
		b.Close()
	})
}

// Whoever left does not hold up the one who still sends: a container's output has to go somewhere.
func TestTheOtherSideIsNotHeldUpByOneWhoLeft(t *testing.T) {
	a, b := pair(t)
	sent := make(chan error, 1)
	go b.Serve(func(_ Kind, _ int, c net.Conn) {
		io.ReadAll(c)
		_, err := io.Copy(c, io.LimitReader(strings.NewReader(strings.Repeat("x", 20<<20)), 20<<20))
		sent <- err
		c.Close()
	})
	c, err := a.Dial(Docker, 0)
	if err != nil {
		t.Fatal(err)
	}
	reading := make(chan error, 1)
	go func() { _, err := c.Read(make([]byte, 1)); reading <- err }()
	time.Sleep(20 * time.Millisecond)
	c.Close()
	c.Close()
	for what, ch := range map[string]chan error{"who read is let go": reading, "all is taken": sent} {
		select {
		case err := <-ch:
			if (err == nil) == (what == "who read is let go") {
				t.Errorf("%s: %v", what, err)
			}
		case <-time.After(10 * time.Second):
			t.Error("not: ", what)
		}
	}
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Error("a closed connection is read")
	}
}
