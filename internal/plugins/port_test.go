package plugins

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestCheckPortHeldByAProgram(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	m := New(t.TempDir())
	err = m.CheckPort(context.Background(), "akhq", port)
	if err == nil || !strings.Contains(err.Error(), "used by another program") {
		t.Fatalf("a port held is refused: %v", err)
	}
	if err := m.CheckPort(context.Background(), "akhq", 70000); err == nil {
		t.Fatal("70000 is not a port")
	}
}

func TestCheckPortHeldByAContainer(t *testing.T) {
	old := portHolder
	defer func() { portHolder = old }()
	portHolder = func(_ context.Context, port int, _ string) string {
		if port == 8080 {
			return "used by the container gateway"
		}
		return ""
	}
	m := New(t.TempDir())
	err := m.CheckPort(context.Background(), "akhq", 8080)
	if err == nil || err.Error() != "port 8080 is used by the container gateway: choose another one" {
		t.Fatalf("got %v", err)
	}
	if err := m.CheckPort(context.Background(), "akhq", 8086); err != nil {
		t.Fatal(err)
	}
}

func TestDockerReason(t *testing.T) {
	tw := &tailWriter{}
	tw.Write([]byte(" Container rihtim-common-akhq-1  Recreate\n"))
	tw.Write([]byte("Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint rihtim-common-akhq-1: Bind for 127.0.0.1:8080 failed: port is already allocated\n"))
	if got := tw.reason(); got != "the port is already in use" {
		t.Errorf("got %q", got)
	}
	if got := (&tailWriter{}).reason(); got != "" {
		t.Errorf("nothing written: %q", got)
	}
}

func TestProbePortSuggests(t *testing.T) {
	old := portHolder
	defer func() { portHolder = old }()
	portHolder = func(_ context.Context, port int, _ string) string {
		if port == 8080 || port == 8081 {
			return "used by another program"
		}
		return ""
	}
	m := New(t.TempDir())
	if pc := m.ProbePort(context.Background(), "akhq", 8080); pc.Free || pc.Suggest != 8082 || pc.Why == "" {
		t.Fatalf("got %+v", pc)
	}
	if pc := m.ProbePort(context.Background(), "akhq", 8090); !pc.Free {
		t.Fatalf("got %+v", pc)
	}
}
