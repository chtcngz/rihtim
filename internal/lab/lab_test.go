package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestInspect(t *testing.T) {
	c := &config.Config{Project: "dev", Services: config.Services{
		{Name: "api", LocalPort: 9000, Env: config.Pairs{{Key: "DB_URL", Value: "postgres://db:5432/x"}, {Key: "EMPTY", Value: ""}, {Key: "PASSWORD", Value: "sensitive"}, {Key: "OTHER", Value: "http://db2:80"}}, HostEnv: config.Pairs{{Key: "PASSWORD", Value: "local-secret"}}, Compose: map[string]any{"depends_on": []any{"cache"}}},
		{Name: "db"}, {Name: "cache"},
	}}
	m, err := Inspect(c, state.State{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(m)
	if strings.Contains(string(raw), "sensitive") || strings.Contains(string(raw), "local-secret") {
		t.Fatal("secret leaked")
	}
	s := m.Services[0]
	if len(s.Links) != 2 || s.Links[0].Target != "cache" || s.Links[1].Target != "db" || s.Env[1].Docker != "empty" || s.Env[1].IDE != "absent" || !m.Allows("api", 9000) || m.Allows("db", 9000) {
		t.Fatal(s)
	}
	c.Services[0].Env[2].Value = "new"
	m2, _ := Inspect(c, state.State{})
	if m2.Revision == m.Revision {
		t.Fatal("missed changed secret")
	}
}

func TestAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openapi.json":
			fmt.Fprint(w, `{"openapi":"3.0.1","paths":{"/things":{"parameters":[],"get":{"summary":"test"}}}}`)
		case "/redirect":
			http.Redirect(w, r, "/things", 302)
		case "/big":
			fmt.Fprint(w, strings.Repeat("x", 2<<20+1))
		case "/things":
			fmt.Fprint(w, r.Header.Get("Authorization"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	doc, err := Discover(t.Context(), port)
	if err != nil || len(doc.Operations) != 1 || doc.Operations[0].Method != "GET" {
		t.Fatal(doc, err)
	}
	for _, p := range []string{"//other", "http://other", "/big", "/{id}", "/\r\n"} {
		if _, e := Call(t.Context(), port, Request{Method: "GET", Path: p}); e == nil {
			t.Fatal(p)
		}
	}
	r, e := Call(t.Context(), port, Request{Method: "GET", Path: "/redirect"})
	if e != nil || r.Status != 302 {
		t.Fatal(r, e)
	}
	r, e = Call(t.Context(), port, Request{Method: "GET", Path: "/things", Token: "x"})
	if e != nil || r.Body != "Bearer x" {
		t.Fatal(r, e)
	}
}

func TestProxy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "hello") }))
	defer srv.Close()
	var p Proxy
	defer p.Stop()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	s, e := p.Start(t.Context(), "root", "svc", port, Fault{Seconds: 3, DelayMS: 50, KiB: 50})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = p.Start(t.Context(), "root", "svc", port, Fault{Seconds: 3, Disconnect: true}); e == nil {
		t.Fatal("overlap")
	}
	start := time.Now()
	res, e := http.Get("http://" + s.Address)
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || string(b) != "hello" || time.Since(start) < 50*time.Millisecond {
		t.Fatal(string(b), e)
	}
	p.Stop()
	if p.Current().Address != "" {
		t.Fatal("still active")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, e = p.Start(ctx, "root", "svc", port, Fault{Seconds: 1, Disconnect: true})
	if e != nil {
		t.Fatal(e)
	}
	conn, e := net.DialTimeout("tcp", s.Address, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
		t.Fatal("expected closed connection", err)
	}
	cancel()
	p.Stop()
}

func TestCapture(t *testing.T) {
	s := ArchiveStore{t.TempDir()}
	c := &config.Config{Root: t.TempDir(), Project: "dev"}
	c.File = filepath.Join(c.Root, "rihtim.yaml")
	write := func(v string) {
		if err := os.WriteFile(c.File, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("original")
	if _, e := s.Capture(t.Context(), c, false, func() error { write("changed"); return nil }); e == nil {
		t.Fatal("accepted moving input")
	}
	list, e := s.List(c.Root, c.Project)
	if e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
	m, e := s.Capture(t.Context(), c, false, func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	write("live")
	dest, e := s.Restore(c.Root, c.Project, m.ID)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(dest, "workspace", "rihtim.yaml"))
	live, _ := os.ReadFile(c.File)
	if string(b) != "changed" || string(live) != "live" {
		t.Fatal("restore mismatch")
	}
	for _, id := range []string{"..", m.ID} {
		if _, e = s.Restore("other", c.Project, id); e == nil {
			t.Fatal("wrong target")
		}
	}
	for _, n := range []string{"workspace/rihtim.yaml", "manifest.json"} {
		if e = os.WriteFile(filepath.Join(s.Base, m.ID, n), []byte("broken"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e = s.Restore(c.Root, c.Project, m.ID); e == nil {
			t.Fatal("accepted corrupt", n)
		}
	}
	if _, e := s.Capture(t.Context(), c, false, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	list, e = s.List(c.Root, c.Project)
	if e != nil || len(list) != 2 || list[0].Invalid || !list[1].Invalid {
		t.Fatal("damaged manifest hid a healthy snapshot", list, e)
	}
}

func BenchmarkInspect(b *testing.B) {
	c := &config.Config{Project: "demo"}
	for i := range 250 {
		c.Services = append(c.Services, &config.Service{Name: fmt.Sprintf("service-%d", i), Env: config.Pairs{{Key: "URL", Value: "http://service-1:80"}}})
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Inspect(c, state.State{}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPortOwnership(t *testing.T) {
	c := &config.Config{Services: config.Services{
		{Name: "one", LocalPort: 9000, Compose: map[string]any{"ports": []any{"127.0.0.1:8000:80", "10.0.0.1:8001:80", "8002:80/udp", "8003:80"}}},
		{Name: "two", LocalPort: 9000},
	}}
	m, err := Inspect(c, state.State{})
	if err != nil || m.Allows("one", 9000) || m.Allows("one", 8001) || m.Allows("one", 8002) || !m.Allows("one", 8000) || !m.Allows("one", 8003) {
		t.Fatal(m, err)
	}
}

func TestProxyExpiryUnderLoad(t *testing.T) {
	var p Proxy
	defer p.Stop()
	s, err := p.Start(t.Context(), "demo", "api", 1, Fault{Seconds: 1, DelayMS: 10000})
	if err != nil {
		t.Fatal(err)
	}
	for range 48 {
		conn, e := net.DialTimeout("tcp", s.Address, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer conn.Close()
	}
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("proxy leaked connections after expiry")
	}
	if p.Current().Address != "" {
		t.Fatal("expired session still active")
	}
}

func TestSnapshotRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	c := &config.Config{Root: root, File: filepath.Join(t.TempDir(), "rihtim.yaml")}
	if _, err := sources(c); err == nil {
		t.Fatal("accepted external config")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, path := range []string{"../outside", "workspace/../outside", "/etc/passwd", "file:stream"} {
		if _, err := digest(dir, path, nil); err == nil || err.Error() != "invalid snapshot path" {
			t.Fatal(path, err)
		}
	}
}
