package forward

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

// server speaks first, as NATS does, then repeats each line. It tells of each connection it gets.
func server(t *testing.T) (string, chan bool) {
	ln, got := listen(t), make(chan bool, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			got <- true
			go func() {
				defer c.Close()
				fmt.Fprintln(c, "INFO")
				for s := bufio.NewScanner(c); s.Scan(); {
					fmt.Fprintln(c, s.Text())
				}
			}()
		}
	}()
	return ln.Addr().String(), got
}

func TestForward(t *testing.T) {
	target, got := server(t)
	ln := listen(t)
	go Serve(ln, "secret", target)
	c, err := Dial(ln.Addr().String(), "secret", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	fmt.Fprintln(c, "PING")
	for _, want := range []string{"INFO\n", "PING\n"} {
		if line, err := r.ReadString('\n'); line != want || err != nil {
			t.Fatalf("%q %v, want %q", line, err, want)
		}
	}
	<-got

	// Without the secret nothing is passed on: the target is not even connected to.
	for _, wrong := range []string{"SECRET", "PING\r\n"} {
		if c, err := Dial(ln.Addr().String(), wrong, 0); err == nil {
			c.Close()
			t.Errorf("%q was let in", wrong)
		}
	}
	select {
	case <-got:
		t.Error("the target was connected to without the secret")
	default:
	}
}

// The end of one side ends the other.
func TestForwardCloses(t *testing.T) {
	back := listen(t)
	ln := listen(t)
	go Serve(ln, "secret", back.Addr().String())
	c, err := Dial(ln.Addr().String(), "secret", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := back.Accept()
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal(err)
	}
}

func TestForwardUnreachable(t *testing.T) {
	gone := listen(t)
	gone.Close()
	ln := listen(t)
	go Serve(ln, "secret", gone.Addr().String())
	if _, err := Dial(ln.Addr().String(), "secret", 0); err == nil {
		t.Fatal("connected to nothing")
	}
	if Serve(ln, "", "a:1") == nil || Serve(ln, "secret", "a") == nil {
		t.Fatal("served without a secret or an address")
	}
}

// The engine takes connections before the forwarder listens, and drops them.
func TestDialWaitsForTheForwarder(t *testing.T) {
	target, _ := server(t)
	ln := listen(t)
	go func() {
		for range 3 {
			if c, err := ln.Accept(); err == nil {
				c.Close()
			}
		}
		Serve(ln, "secret", target)
	}()
	c, err := Dial(ln.Addr().String(), "secret", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}
