package channel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// pair is a session of two sides over a connection in memory.
func pair(t testing.TB) (a, b Session) {
	t.Helper()
	x, y := net.Pipe()
	a, err := Client(x)
	if err != nil {
		t.Fatal(err)
	}
	b, err = Server(y)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func TestDialTellsKindAndPort(t *testing.T) {
	a, b := pair(t)
	type seen struct {
		k    Kind
		port int
	}
	got := make(chan seen, 2)
	go b.Serve(func(k Kind, port int, c net.Conn) { got <- seen{k, port}; c.Close() })
	for _, want := range []seen{{Docker, 0}, {Host, 65535}} {
		c, err := a.Dial(want.k, want.port)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if g := <-got; g != want {
			t.Errorf("got %v, want %v", g, want)
		}
	}
}

// docker run -i: the input ends first, and what it printed still comes.
func TestAnswerAfterTheInputEnded(t *testing.T) {
	a, b := pair(t)
	go b.Serve(func(_ Kind, _ int, c net.Conn) {
		in, _ := io.ReadAll(c)
		time.Sleep(20 * time.Millisecond)
		c.Write(bytes.ToUpper(in))
		c.Close()
	})
	near, far := tcp(t)
	s, err := a.Dial(Docker, 0)
	if err != nil {
		t.Fatal(err)
	}
	go Join(far, s)
	near.Write([]byte("hello"))
	near.CloseWrite()
	near.SetReadDeadline(time.Now().Add(5 * time.Second))
	out, err := io.ReadAll(near)
	if err != nil || string(out) != "HELLO" {
		t.Fatalf("%q, %v", out, err)
	}
}

func tcp(t *testing.T) (near, far *net.TCPConn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	f, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); f.Close() })
	return c.(*net.TCPConn), f.(*net.TCPConn)
}

// A session that is gone lets go of everything that waits for it.
func TestTheEndOfTheSessionEndsItsConnections(t *testing.T) {
	a, b := pair(t)
	go b.Serve(func(Kind, int, net.Conn) {})
	c, err := a.Dial(Port, 80)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(20*time.Millisecond, func() { b.Close() })
	done := make(chan error, 1)
	go func() { _, err := c.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("read something")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waits")
	}
	if _, err := (Session{}).Dial(Docker, 0); err == nil {
		t.Error("no session, and it dials")
	}
}

func TestListener(t *testing.T) {
	l := NewListener()
	x, _ := net.Pipe()
	go l.Put(x)
	if c, err := l.Accept(); err != nil || c != x {
		t.Fatal(c, err)
	}
	l.Close()
	l.Close()
	if _, err := l.Accept(); err == nil {
		t.Error("accepts after it was closed")
	}
	l.Put(x) // does not wait for anyone
}

func BenchmarkChannel(b *testing.B) {
	x, y := pair(b)
	go y.Serve(func(_ Kind, _ int, c net.Conn) { io.Copy(io.Discard, c); c.Close() })
	c, err := x.Dial(Docker, 0)
	if err != nil {
		b.Fatal(err)
	}
	buf := make([]byte, 64<<10)
	b.SetBytes(int64(len(buf)))
	var once sync.Once
	for b.Loop() {
		if _, err := c.Write(buf); err != nil {
			once.Do(func() { b.Fatal(err) })
		}
	}
}

func TestDialTo(t *testing.T) {
	x, y := net.Pipe()
	a, err := Client(x)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Server(y)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	defer b.Close()
	go b.Serve(func(k Kind, _ int, c net.Conn) {
		defer c.Close()
		switch to, err := To(c); {
		case err != nil || k != TCP:
			_ = Reached(c, errors.New(""))
		case to == "10.0.0.1:1":
			_ = Reached(c, errors.New("connection refused"))
		default:
			_ = Reached(c, nil)
			_, _ = io.WriteString(c, "at "+to)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := a.DialTo(ctx, TCP, "10.0.0.2:443")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(c); string(got) != "at 10.0.0.2:443" {
		t.Errorf("%s", got)
	}
	if _, err := a.DialTo(ctx, TCP, "10.0.0.1:1"); err == nil || err.Error() != "connection refused" {
		t.Error("why is not passed on:", err)
	}
	if _, err := a.DialTo(ctx, UDP, "x"); err == nil || err.Error() != "not reached" {
		t.Error("a reason without words is still one:", err)
	}
	if err := Frame(io.Discard, make([]byte, 1<<16)); err == nil {
		t.Error("longer than its length can say")
	}
	if _, err := Framed(strings.NewReader("\x00\x05abc")); err == nil {
		t.Error("cut short")
	}
	if _, err := (Session{}).DialTo(ctx, TCP, "x"); err == nil {
		t.Error("not connected")
	}
}
