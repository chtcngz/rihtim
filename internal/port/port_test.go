package port

import (
	"net"
	"testing"
)

func TestTry(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := Try("127.0.0.1", port); err == nil {
		t.Errorf("port %d is held by this test, Try says free", port)
	}
	l.Close()
	for _, addr := range []string{"127.0.0.1", "0.0.0.0"} {
		if err := Try(addr, port); err != nil {
			t.Errorf("port %d on %s is free, Try says %v", port, addr, err)
		}
	}
	// Looked at only: it can be taken right after, and looked at while it is free any number of times.
	if l, err = net.Listen("tcp4", net.JoinHostPort("127.0.0.1", l.Addr().String()[len("127.0.0.1:"):])); err != nil {
		t.Fatalf("the port is still taken after Try: %v", err)
	}
	l.Close()
}
