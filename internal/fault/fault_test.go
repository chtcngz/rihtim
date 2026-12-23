package fault

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// echo answers each connection with what it gets, and the end of it with its own.
func echo(t testing.TB) string {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return ln.Addr().String()
}

func relay(t testing.TB, target string) (*Relay, string) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r, done := NewRelay(ln, target), make(chan struct{})
	go func() { defer close(done); r.Serve() }()
	t.Cleanup(func() { r.Close(); <-done })
	return r, ln.Addr().String()
}

func dial(t testing.TB, addr string) net.Conn {
	c, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// trip sends text and waits for it to come back.
func trip(c net.Conn, text string) (time.Duration, error) {
	start := time.Now()
	c.SetDeadline(start.Add(5 * time.Second))
	if _, err := io.WriteString(c, text); err != nil {
		return 0, err
	}
	got := make([]byte, len(text))
	if _, err := io.ReadFull(c, got); err != nil {
		return 0, err
	}
	if string(got) != text {
		return 0, fmt.Errorf("got %q", got)
	}
	return time.Since(start), nil
}

func TestValid(t *testing.T) {
	for f, want := range map[Fault]bool{
		{}: false, {Seconds: 1}: false, {Seconds: 1, DelayMS: 1}: true, {Seconds: 300, KiB: 1}: true, {Seconds: 1, Disconnect: true}: true,
		{Seconds: 301, DelayMS: 1}: false, {Seconds: 1, DelayMS: 10001}: false, {Seconds: 1, KiB: -1, DelayMS: 1}: false, {DelayMS: 5}: false,
	} {
		if f.Valid() != want {
			t.Errorf("%+v: want %v", f, want)
		}
	}
}

// What the whole test stands on: once its time is over, nobody tells the relay anything, and it
// passes everything on as before.
func TestFaultEndsByItself(t *testing.T) {
	r, addr := relay(t, echo(t))
	old := dial(t, addr)
	if _, err := trip(old, "a"); err != nil {
		t.Fatal(err)
	}
	r.Set(Fault{Seconds: 1, DelayMS: 400})
	if d, err := trip(old, "b"); err != nil || d > 200*time.Millisecond {
		t.Fatal("an open connection was delayed:", d, err)
	}
	if d, err := trip(dial(t, addr), "c"); err != nil || d < 390*time.Millisecond {
		t.Fatal("a new connection was not delayed:", d, err)
	}
	time.Sleep(700 * time.Millisecond)
	if d, err := trip(dial(t, addr), "d"); err != nil || d > 200*time.Millisecond {
		t.Fatal("still delayed when the time was over:", d, err)
	}
	r.Set(Fault{Seconds: 1, Disconnect: true})
	if _, err := trip(old, "e"); err == nil {
		t.Fatal("an open connection survived the cut")
	}
	if _, err := trip(dial(t, addr), "f"); err == nil {
		t.Fatal("a new connection survived the cut")
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := trip(dial(t, addr), "g"); err != nil {
		t.Fatal("still cut when the time was over:", err)
	}
}

// A long wait does not outlive the fault it comes from, whichever way that ends.
func TestWaitEndsWithTheFault(t *testing.T) {
	for name, end := range map[string]func(*Relay){"time": func(*Relay) {}, "stop": func(r *Relay) { time.Sleep(200 * time.Millisecond); r.Set(Fault{}) }} {
		r, addr := relay(t, echo(t))
		r.Set(Fault{Seconds: 1, DelayMS: 10000, KiB: 1})
		c := dial(t, addr)
		go end(r)
		if d, err := trip(c, strings.Repeat("x", 20000)); err != nil || d > 2*time.Second || name == "stop" && d > 900*time.Millisecond {
			t.Errorf("%s: %v %v", name, d, err)
		}
	}
}

func TestBandwidth(t *testing.T) {
	r, addr := relay(t, echo(t))
	c := dial(t, addr)
	trip(c, "open")
	r.Set(Fault{Seconds: 30, KiB: 100})
	// 50 KiB there and back at once: half a second, plus one piece of a tenth.
	if d, err := trip(c, strings.Repeat("x", 50<<10)); err != nil || d < 400*time.Millisecond || d > 1500*time.Millisecond {
		t.Fatal(d, err)
	}
}

// A client that ends its side still gets the answer.
func TestHalfClose(t *testing.T) {
	_, addr := relay(t, echo(t))
	c := dial(t, addr)
	io.WriteString(c, "question")
	c.(*net.TCPConn).CloseWrite()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if got, err := io.ReadAll(c); err != nil || string(got) != "question" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestCloseLeavesNothing(t *testing.T) {
	target, before := echo(t), runtime.NumGoroutine()
	ln, _ := net.Listen("tcp4", "127.0.0.1:0")
	r, done := NewRelay(ln, target), make(chan struct{})
	go func() { defer close(done); r.Serve() }()
	r.Set(Fault{Seconds: 300, DelayMS: 10000})
	var wg sync.WaitGroup
	for i := range 200 {
		if i == 100 {
			time.Sleep(100 * time.Millisecond)
			r.Set(Fault{}) // half of them are passed on, the others wait
			time.Sleep(100 * time.Millisecond)
			r.Set(Fault{Seconds: 300, DelayMS: 10000})
		}
		c := dial(t, ln.Addr().String())
		wg.Go(func() { io.Copy(io.Discard, c) })
	}
	time.Sleep(100 * time.Millisecond)
	r.Close()
	r.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the relay did not end")
	}
	wg.Wait() // every client was let go
	for end := time.Now().Add(3 * time.Second); runtime.NumGoroutine() > before+2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
	}
}

// The relay inside a container ends with its input, that is with the Rıhtım holding it.
func TestRun(t *testing.T) {
	in, tell := io.Pipe()
	hear, out := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Run(t.Context(), in, out, echo(t)) }()
	lines := bufio.NewScanner(hear)
	lines.Scan()
	addr := lines.Text()
	if _, err := trip(dial(t, addr), "a"); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(tell, `{"Seconds":60,"Disconnect":true}`)
	if lines.Scan(); lines.Text() != "ok" {
		t.Fatal(lines.Text())
	}
	if _, err := trip(dial(t, addr), "b"); err == nil {
		t.Fatal("not cut")
	}
	fmt.Fprintln(tell, `{}`)
	lines.Scan()
	if _, err := trip(dial(t, addr), "c"); err != nil {
		t.Fatal(err)
	}
	tell.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("it went on without its input")
	}
	if err := Run(context.Background(), &bytes.Buffer{}, io.Discard, "no port"); err == nil {
		t.Fatal("took a target without a port")
	}
}

func BenchmarkRelay(b *testing.B) {
	target := echo(b)
	_, through := relay(b, target)
	for name, addr := range map[string]string{"direct": target, "relay": through} {
		b.Run(name, func(b *testing.B) {
			c, buf := dial(b, addr), make([]byte, 32<<10)
			b.SetBytes(2 * int64(len(buf)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.Write(buf); err != nil {
					b.Fatal(err)
				}
				if _, err := io.ReadFull(c, buf); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
