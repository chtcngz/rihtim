package natsstudio

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// A minimal loopback peer leaves a request unanswered so we can close its
// session deterministically, even when the tests run without Docker.
func TestDisconnectDuringRead(t *testing.T) {
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	arrived := make(chan struct{})
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "INFO {\"server_id\":\"local\",\"proto\":1,\"max_payload\":1048576}\r\n")
		scan := bufio.NewScanner(conn)
		for scan.Scan() {
			line := scan.Text()
			if line == "PING" {
				fmt.Fprint(conn, "PONG\r\n")
			}
			if strings.HasPrefix(line, "PUB $SYS.REQ.USER.INFO ") {
				fields := strings.Fields(line)
				fmt.Fprintf(conn, "MSG %s 1 2\r\n{}\r\n", fields[2])
			}
			if strings.HasPrefix(line, "PUB $JS.API.STREAM.LIST ") {
				close(arrived)
				for scan.Scan() {
				}
				return
			}
		}
	}()
	var m Manager
	defer m.Close("")
	s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Write: true})
	if e != nil {
		t.Fatal(e)
	}
	if s.Write {
		t.Fatal("write without account")
	}
	done := make(chan error, 1)
	go func() { _, e := m.Run(s.ID, Command{Op: "streams"}); done <- e }()
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("request not reached")
	}
	if _, e = m.Run(s.ID, Command{Op: "streams"}); e == nil || e.Error() != "busy" {
		t.Fatal(e)
	}
	m.Close(s.ID)
	select {
	case e := <-done:
		if e != closed {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("read not cancelled")
	}
}
