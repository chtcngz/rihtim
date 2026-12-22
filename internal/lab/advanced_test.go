package lab

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestExplorerParametersTLS(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/api-docs" {
			fmt.Fprint(w, `{"openapi":"3.1.0","paths":{"/v/{id}":{"parameters":[{"in":"path","name":"id","required":true}],"get":{"parameters":[{"in":"query","name":"filter"}]}}}}`)
			return
		}
		fmt.Fprint(w, r.Header.Get("X-Test"))
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	doc, e := Discover(t.Context(), port)
	if e != nil || len(doc.Operations) != 1 || len(doc.Operations[0].Parameters) != 2 {
		t.Fatal(doc, e)
	}
	req := Request{Method: "GET", Path: "/v/42", Headers: map[string]string{"X-Test": "test"}}
	res, e := Call(t.Context(), port, req)
	if e != nil || res.Body != "test" {
		t.Fatal(res, e)
	}
	req.Headers["Host"] = "other"
	if _, e = Call(t.Context(), port, req); e == nil {
		t.Fatal("accepted Host override")
	}
	secure := httptest.NewTLSServer(handler)
	defer secure.Close()
	req.Headers = nil
	req.HTTPS = true
	securePort := secure.Listener.Addr().(*net.TCPAddr).Port
	if _, e = Call(t.Context(), securePort, req); e == nil {
		t.Fatal("trusted unregistered test certificate")
	}
	pool := x509.NewCertPool()
	pool.AddCert(secure.Certificate())
	req.Headers = map[string]string{"X-Test": "secure"}
	res, e = call(t.Context(), securePort, req, &tls.Config{RootCAs: pool})
	if e != nil || res.Body != "secure" {
		t.Fatal(res, e)
	}
}

func TestRoutedClient(t *testing.T) {
	c := &config.Config{Compose: &config.ComposeProject{}, Services: config.Services{
		{Name: "client", Env: config.Pairs{{Key: "API_URL", Value: "http://api:8080/v1"}, {Key: "DB_HOST", Value: "db"}, {Key: "DB_PORT", Value: "5432"}}},
		{Name: "api", Port: 8080, Compose: map[string]any{"ports": []any{"18080:8080"}}},
		{Name: "db", Port: 5432, Compose: map[string]any{"ports": []any{"15432:5432"}}},
	}}
	var p Proxy
	defer p.Stop()
	session, e := p.StartRouted(t.Context(), "demo", "api", 18080, Fault{Seconds: 5, Source: "client", DelayMS: 5}, func(port int) (string, error) {
		return RouteEnvironment(c, state.State{}, "client", "api", 18080, port)
	})
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(session.File)
	if e != nil || !strings.Contains(string(b), "API_URL=http://"+session.Address+"/v1") || !strings.Contains(string(b), "DB_PORT=15432") {
		t.Fatal("incorrect route", string(b), e)
	}
	p.Stop()
	if _, e = os.Stat(session.File); !os.IsNotExist(e) {
		t.Fatal("temporary credentials retained")
	}
	if _, e = RouteEnvironment(c, state.State{}, "client", "db", 11111, 9000); e == nil {
		t.Fatal("wrong port accepted")
	}
	rows, e := Compare(t.Context(), c, state.State{}, "client", "api", false)
	if e != nil || len(rows) != 3 || rows[0].Comparison != "one side only" {
		t.Fatal(rows, e)
	}
	if diagnostics(c, config.Pair{Key: "DB_PORT", Value: "65536"}) == "" {
		t.Fatal("invalid port missed")
	}
}

func TestVariantSnapshot(t *testing.T) {
	parent := t.TempDir()
	base := filepath.Join(parent, "base")
	variant := filepath.Join(parent, "variant")
	for _, dir := range []string{base, variant} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "rihtim.yaml"), []byte("project: original\nservices:\n  db:\n    image: postgres:16\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteVariant(variant, config.Variant{Base: "../base", Project: "alternate", Images: map[string]string{"db": "postgres:17"}}); err != nil {
		t.Fatal(err)
	}
	c, e := config.Load(variant)
	if e != nil {
		t.Fatal(e)
	}
	store := ArchiveStore{t.TempDir()}
	if err := state.MarkFresh(variant); err != nil {
		t.Fatal(err)
	}
	check := func() error { return nil }
	m, e := store.Capture(t.Context(), c, false, check)
	if e != nil {
		t.Fatal(e)
	}
	dest, e := store.Fork(t.Context(), variant, c.Project, m.ID, check)
	if e != nil {
		t.Fatal(e)
	}
	restored, e := config.Load(dest)
	if e != nil || restored.Base == base || restored.Project == c.Project || restored.Service("db").Image != "postgres:17" {
		t.Fatal("incorrect variant", e)
	}
	recoveredState, err := state.NewStore(dest).Load()
	originalState, oldErr := state.NewStore(variant).Load()
	if err != nil || oldErr != nil || recoveredState.Fresh || !originalState.Fresh {
		t.Fatal("unsafe first launch or source changed", err, oldErr)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = store.Capture(ctx, c, false, check); !errors.Is(e, context.Canceled) {
		t.Fatal("cancelled capture published", e)
	}
}

func TestConcurrentSessions(t *testing.T) {
	var p Proxy
	var group sync.WaitGroup
	for range 10 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 10 {
				_, _ = p.Start(t.Context(), "root", "test", 8000, Fault{Seconds: 1, Disconnect: true})
				_ = p.Current()
				p.Stop()
			}
		}()
	}
	group.Wait()
	p.Stop()
}

func TestWorkspaceSoak(t *testing.T) {
	if os.Getenv("RIHTIM_LAB_SOAK") != "1" {
		return
	}
	start := time.Now()
	c := &config.Config{Project: "soak"}
	for i := range 250 {
		c.Services = append(c.Services, &config.Service{Name: fmt.Sprintf("app-%d", i), Env: config.Pairs{{Key: "URL", Value: "http://app-1:80"}}})
	}
	var p Proxy
	defer p.Stop()
	var initial, final runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&initial)
	count := 0
	for time.Since(start) < 2*time.Minute {
		if _, err := Inspect(c, state.State{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Start(t.Context(), "root", "test", 8000, Fault{Seconds: 1, Disconnect: true}); err != nil {
			t.Fatal(err)
		}
		p.Stop()
		count++
		time.Sleep(50 * time.Millisecond)
	}
	runtime.GC()
	runtime.ReadMemStats(&final)
	t.Logf("%d cycles in %s, retained heap %d -> %d", count, time.Since(start), initial.HeapAlloc, final.HeapAlloc)
	if final.HeapAlloc > initial.HeapAlloc+8<<20 {
		t.Fatal("excessive retained heap")
	}
}
