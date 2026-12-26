package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/stack"
)

func TestStudioCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Host != "api.localhost" || r.Header.Get("X-Debug") != "1" || string(b) != "{}" || r.URL.Query().Get("q") != "2" {
			t.Error(r.Method, r.Host, r.URL)
		}
		w.WriteHeader(201)
		io.WriteString(w, strings.Repeat("x", 70000))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	c := StudioCall{Method: "POST", Host: "api.localhost", Path: "/demo?q=2", Headers: map[string]string{"X-Debug": "1"}, Body: "{}"}
	out, err := studioCall(context.Background(), port, c)
	if err != nil || out.Status != 201 || !out.Truncated || len(out.Body) != 65536 {
		t.Fatal(err, out.Status, len(out.Body))
	}
	for _, path := range []string{"//example.com", "https://example.com", "/x#frag"} {
		c.Path = path
		if _, err := studioCall(context.Background(), port, c); err == nil {
			t.Fatal(path)
		}
	}
}

// Docker in WSL is reached over TCP and is this computer's: Routes & tools and "Send again" work with it.
func TestStudioOnThisComputersEngineOverTCP(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer gateway.Close()
	root := t.TempDir()
	yaml := fmt.Sprintf("project: demo\ngateway: {kind: traefik, port: %d}\nservices:\n  web: {image: nginx, port: 80, route: /}\n", gateway.Listener.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := engineApp(t, nil)
	a.stack = s
	scope := StudioScope{Root: s.Root, Project: "demo", Context: a.contexts.ActiveID()}
	if _, err := a.StudioManagement(scope); err != nil {
		t.Error("routes and tools: ", err)
	}
	if status, err := a.StudioReplay(s.Root, "demo", scope.Context, "GET", "/"); err != nil || status != 204 {
		t.Error("send again: ", status, err)
	}

	far, err := a.contexts.Upsert(docker.DockerContext{Name: "far", Host: "tcp://192.0.2.1:2375", Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.contexts.Switch(far.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StudioManagement(scope); err == nil {
		t.Error("the window of another engine is still served")
	}
	scope.Context = far.ID
	if _, err := a.StudioManagement(scope); err == nil {
		t.Error("another computer's engine is taken for this one's")
	}
	if _, err := a.StudioReplay(s.Root, "demo", far.ID, "GET", "/"); err == nil {
		t.Error("a request for another computer's gateway is sent to this one")
	}
}
