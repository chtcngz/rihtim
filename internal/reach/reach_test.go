package reach

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPorts(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue
   0: 00000000:1F91 00000000:0000 0A 00000000:00000000
   1: 0100007F:1F92 0100007F:C001 01 00000000:00000000
   2: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 0
   3: 0B00007F:8A3B 00000000:0000 0A 00000000:00000000
`
	if got := Ports(table); !slices.Equal(got, []int{8081, 80}) {
		t.Fatalf("%v", got)
	}
}

// start runs the helper as its container does.
func start(t *testing.T) (*bufio.Reader, *io.PipeWriter, chan error) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { err := Serve(inR, outW); outW.Close(); done <- err }()
	out := bufio.NewReader(outR)
	if line, err := out.ReadString('\n'); err != nil || !strings.HasPrefix(line, Hello) {
		t.Fatalf("%q %v", line, err)
	}
	return out, inW, done
}

func ended(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the helper is still there")
		return nil
	}
}

func TestServeCarriesAConnectionAndEndsWithItsInput(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { // keeps its connection open, as a server with keep-alive does
		c, err := ln.Accept()
		if err == nil {
			_, _ = io.Copy(c, c)
		}
	}()
	out, in, done := start(t)
	fmt.Fprintf(in, "%d\nhello\n", ln.Addr().(*net.TCPAddr).Port)
	for _, want := range []string{"ok\n", "hello\n"} {
		if got, err := out.ReadString('\n'); got != want {
			t.Fatalf("%q %v, want %q", got, err, want)
		}
	}
	in.Close()
	if err := ended(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestServeRefusals(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	out, in, done := start(t)
	fmt.Fprintf(in, "%d\n", port)
	if got, _ := out.ReadString('\n'); got != "refused\n" {
		t.Fatalf("%q", got)
	}
	if err := ended(t, done); err != nil {
		t.Fatal(err)
	}
	_, in, done = start(t)
	go fmt.Fprintln(in, "example.com:80")
	if err := ended(t, done); err == nil {
		t.Fatal("an address was taken for a port")
	}
	_, in, done = start(t)
	in.Close()
	if err := ended(t, done); err != nil {
		t.Fatal(err)
	}
}
