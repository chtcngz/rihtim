package lab

import (
	"context"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func chaosWorkspace(t *testing.T, port string) Workspace {
	c := &config.Config{Compose: &config.ComposeProject{}, Services: config.Services{
		{Name: "api", Env: config.Pairs{
			{Key: "DB_URL", Value: "postgres://u:p@db:5432/x?a=1"}, {Key: "DB_HOST", Value: "db"}, {Key: "DB_PORT", Value: "5432"},
			{Key: "CACHE_URL", Value: "redis://cache:6379"}, {Key: "MODE", Value: "a"},
		}},
		{Name: "db", Port: 5432, Compose: map[string]any{"ports": []any{port + ":5432"}}},
		{Name: "cache", Port: 6379, Compose: map[string]any{"ports": []any{"16379:6379"}}},
		{Name: "own", Env: config.Pairs{{Key: "DB_URL", Value: "postgres://db:5432/x"}}, HostEnv: config.Pairs{{Key: "DB_URL", Value: "postgres://mine/x"}}},
		{Name: "many", Env: config.Pairs{{Key: "HOSTS", Value: "db:5432,cache:6379"}}},
		{Name: "bare", Env: config.Pairs{{Key: "DB_HOST", Value: "db"}}},
		{Name: "lines", Env: config.Pairs{{Key: "DB_URL", Value: "postgres://db:5432/x"}, {Key: "KEY", Value: "a\nb"}}},
	}}
	return Workspace{Config: c, StateDir: t.TempDir()}
}

func TestClientEnvironment(t *testing.T) {
	c := chaosWorkspace(t, "15432").Config
	env, err := clientEnvironment(c, state.State{Env: map[string]map[string]string{"api": {"MODE": "b"}}}, "api", "db", 15432, 40000)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range env {
		got[p.Key] = p.Value
	}
	want := map[string]string{"DB_URL": "postgres://u:p@127.0.0.1:40000/x?a=1", "DB_HOST": "127.0.0.1", "DB_PORT": "40000", "CACHE_URL": "redis://localhost:16379", "MODE": "b"}
	if !maps.Equal(got, want) {
		t.Fatal(got)
	}
	// What cannot be led to the test is refused, never left half as it was.
	for _, client := range []string{"own", "many", "bare", "cache", "db", "gone"} {
		if env, err := clientEnvironment(c, state.State{}, client, "db", 15432, 40000); err == nil {
			t.Error(client, env)
		}
	}
	if _, err := clientEnvironment(c, state.State{}, "api", "db", 9999, 40000); err == nil {
		t.Error("a port nothing names")
	}
}

func answered(addr string) bool {
	c, err := net.DialTimeout("tcp4", addr, time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	got, _ := io.ReadAll(c)
	return string(got) == "hello"
}

func TestChaosSession(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "hello")
			c.Close()
		}
	}()
	_, text, _ := net.SplitHostPort(ln.Addr().String())
	w := chaosWorkspace(t, text)
	way := Way{Root: "r", Service: "db", Port: ln.Addr().(*net.TCPAddr).Port, Client: "api"}
	cut := Fault{Seconds: 1, Disconnect: true}
	var p Chaos
	defer p.Close()
	if p.Session().Address != "" {
		t.Fatal("open before a test")
	}
	if _, err := p.Start(t.Context(), w, way, Fault{}); err == nil {
		t.Fatal("took no fault")
	}
	s, err := p.Start(t.Context(), w, way, cut)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.File)
	if err != nil || !strings.Contains(string(raw), "u:p@"+s.Address) || filepath.Dir(s.File) != filepath.Join(w.StateDir, "chaos") {
		t.Fatal(s.File, string(raw), err)
	}
	if s.Until == "" || answered(s.Address) {
		t.Fatal("not cut")
	}
	if _, err := p.Start(t.Context(), w, way, cut); err == nil {
		t.Fatal("two tests at once")
	}
	time.Sleep(1100 * time.Millisecond)
	// Over by itself: the client has its service back at the same address.
	if after := p.Session(); after.Address != s.Address || after.Until != "" || after.Fault != cut || !answered(s.Address) {
		t.Fatalf("%+v", after)
	}
	other := way
	other.Client = ""
	if _, err := p.Start(t.Context(), w, other, cut); err == nil {
		t.Fatal("took the address a client may be using")
	}
	again, err := p.Start(t.Context(), w, way, Fault{Seconds: 60, Disconnect: true})
	if err != nil || again.Address != s.Address || answered(s.Address) {
		t.Fatal(again, err)
	}
	if s, err := p.Stop(); err != nil || s.Until != "" || !answered(s.Address) {
		t.Fatal(s, err)
	}
	p.Close()
	if _, err := os.Stat(s.File); p.Session().Address != "" || answered(s.Address) || !os.IsNotExist(err) {
		t.Fatal("something is left", err)
	}
	// Nothing is left of a test that could not start either.
	way.Client = "lines"
	if s, err := p.Start(t.Context(), w, way, cut); err == nil || p.Session().Address != "" {
		t.Fatal(s, err)
	}
	// By hand, on a workspace of any kind.
	if s, err := p.Start(t.Context(), w, other, cut); err != nil || s.File != "" {
		t.Fatal(s, err)
	}
}

// What a crash left goes, and nothing else of .rihtim.
func TestCleanChaos(t *testing.T) {
	dir := t.TempDir()
	path, err := writeClientEnv(dir, "api", config.Pairs{{Key: "A", Value: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "state.json")
	os.WriteFile(keep, []byte("{}"), 0o600)
	CleanChaos(dir)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("left", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error(err)
	}
}

// A listener on a service's local_port would stop its container (the switch).
func TestListenKeepsOffTheWorkspacesPorts(t *testing.T) {
	var refused []int
	ln, err := listenBut(func(port int) bool {
		if len(refused) < 3 {
			refused = append(refused, port)
			return true
		}
		return false
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for _, port := range refused {
		if port == ln.Addr().(*net.TCPAddr).Port {
			t.Error("took a refused port")
		}
	}
}

func TestStillMeet(t *testing.T) {
	at := time.Now()
	src := member{ID: "a", Name: "api", Started: at, IP: map[string]string{"n": "1", "z": "9"}}
	dst := member{ID: "b", Name: "db", Started: at, IP: map[string]string{"z": "8", "n": "2", "y": "3"}}
	if network, ip := meet(src, dst); network != "n" || ip != "2" {
		t.Fatal(network, ip)
	}
	if _, ip := meet(src, member{IP: map[string]string{"y": "3"}}); ip != "" {
		t.Fatal(ip)
	}
	restarted, moved, same := src, dst, dst
	restarted.Started = at.Add(time.Second)
	moved.IP = map[string]string{"n": "5"}
	same.ID, same.Started = "c", at.Add(time.Second)
	for name, c := range map[string]struct {
		ms   []member
		want bool
	}{
		"as they were": {[]member{src, dst}, true}, "service down": {[]member{src}, true}, "service back at its address": {[]member{src, same}, true},
		"service moved": {[]member{src, moved}, false}, "client gone": {[]member{dst}, false}, "client restarted": {[]member{restarted, dst}, false},
	} {
		if stillMeet(c.ms, src, dst, "n") != c.want {
			t.Error(name)
		}
	}
}

func TestDockerWayRefused(t *testing.T) {
	w := chaosWorkspace(t, "15432")
	w.Image = func(context.Context) (string, error) { t.Fatal("asked for the image"); return "", nil }
	var p Chaos
	for _, way := range []Way{{Service: "db", Port: 1, Client: "api"}, {Service: "gone", Port: 5432, Client: "api"}, {Service: "db", Port: 5432, Client: "db"}} {
		way.Docker = true
		if _, err := p.Start(t.Context(), w, way, Fault{Seconds: 1, DelayMS: 1}); err == nil {
			t.Error(way)
		}
	}
}
