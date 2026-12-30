package wayhome

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The helper listens on the same port as the service: on another address of this computer.
func TestConnectionsComeHome(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var on atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { _ = Serve(inR, outW) })
	// Its own service, which the helper cannot take the port from in one network: so a stand-in answers.
	real := dialHere
	dialHere = func(p int) (net.Conn, error) {
		if p != port {
			t.Errorf("asked for %d", p)
		}
		a, b := net.Pipe()
		go func() {
			buf := make([]byte, 5)
			_, _ = io.ReadFull(b, buf)
			_, _ = b.Write([]byte("back " + strings.ToUpper(string(buf))))
			b.Close()
		}()
		return a, nil
	}
	defer func() { dialHere = real }()
	wg.Go(func() {
		_ = Keep(ctx, outR, inW, func() []int {
			if on.Load() {
				return []int{port}
			}
			return nil
		})
	})
	at := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	answers := func(want bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			c, err := net.Dial("tcp", at)
			if err == nil {
				c.Close()
			}
			if (err == nil) == want {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("answers: %v, want %v", err == nil, want)
			}
		}
	}
	time.Sleep(50 * time.Millisecond)
	answers(false)
	on.Store(true)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		c, err := net.Dial("tcp", at)
		if err == nil {
			_, _ = c.Write([]byte("hello"))
			got, _ := io.ReadAll(c)
			c.Close()
			if string(got) != "back HELLO" {
				t.Fatalf("%q came back", got)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("the port never opened")
		}
	}
	on.Store(false)
	answers(false)
	on.Store(true)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if c, err := net.Dial("tcp", at); err == nil {
			c.Close()
			break
		}
	}
	cancel() // Rıhtım goes
	answers(false)
	wg.Wait()
}
