package natsstudio

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

// Behind a leaf node the other side's server can answer first. Its answer is
// not about this connection and must not block writing.
func TestAccountFromTheConnectedServer(t *testing.T) {
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "INFO {\"server_id\":\"local\",\"proto\":1,\"max_payload\":1048576}\r\n")
		sid := ""
		for scan := bufio.NewScanner(conn); scan.Scan(); {
			f := strings.Fields(scan.Text())
			switch {
			case len(f) == 0:
			case f[0] == "PING":
				fmt.Fprint(conn, "PONG\r\n")
			case f[0] == "SUB":
				sid = f[len(f)-1]
			case f[0] == "PUB" && f[1] == "$SYS.REQ.USER.INFO":
				for _, body := range []string{`{"server":{"id":"hub"},"data":{"account":"OTHER"}}`, `{"server":{"id":"local"},"data":{"account":"A"}}`} {
					fmt.Fprintf(conn, "MSG %s %s %d\r\n%s\r\n", f[2], sid, len(body), body)
				}
			}
		}
	}()
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Write: true}
	s, e := m.Open(context.Background(), p)
	if e != nil || s.Account != "A" || !s.Write {
		t.Fatalf("%v %+v", e, s)
	}
}
