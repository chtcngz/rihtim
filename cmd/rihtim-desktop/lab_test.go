package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/lab"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// The tools act on the open workspace as its files are now: not on one closed since, and not on a
// port that is no longer the service's.
func TestLabTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "hello") }))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	root := t.TempDir()
	write := func(port int) {
		text := fmt.Sprintf("project: dev\nservices:\n  api:\n    image: demo\n    local_port: %d\n  web:\n    image: demo\n", port)
		if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(port)
	a := &App{ctx: t.Context(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	if m, err := a.LabInspect(root); err != nil || len(m.Services) != 2 || m.Project != "dev" {
		t.Fatal(m, err)
	}
	req := lab.Request{Method: "GET", Path: "/"}
	if r, err := a.LabCall(LabTarget{root, "api", port}, req); err != nil || r.Body != "hello" {
		t.Fatal(r, err)
	}
	if rows, err := a.LabCompare(LabTarget{Root: root, Service: "api"}, "service", "web"); err != nil || rows == nil {
		t.Fatal(rows, err)
	}
	if _, err := a.LabCompare(LabTarget{Root: root, Service: "api"}, "service", "gone"); err == nil {
		t.Fatal("compared with a service there is not")
	}
	if _, err := a.LabCall(LabTarget{root, "web", port}, req); err == nil {
		t.Fatal("another service's port")
	}
	write(port + 1)
	if _, err := a.LabCall(LabTarget{root, "api", port}, req); err == nil {
		t.Fatal("a port no longer configured")
	}
	if _, err := a.LabDiscover(LabTarget{root, "api", port}, false); err == nil {
		t.Fatal("a port no longer configured")
	}
	a.stack = &stack.Stack{Root: t.TempDir()}
	if _, err := a.LabInspect(root); err == nil {
		t.Fatal("a workspace that is not the open one")
	}
	if a.labStill(root) == nil {
		t.Fatal("a late answer for a workspace that is not the open one")
	}
}

// A chaos test does not outlive its workspace in the window, and what a crash left goes when the
// workspace opens.
func TestLabChaos(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "hello") }))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	root := t.TempDir()
	text := fmt.Sprintf("project: dev\nservices:\n  api:\n    image: demo\n    local_port: %d\n", port)
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{ctx: t.Context(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	defer a.LabChaosClose()
	f := lab.Fault{Seconds: 60, Disconnect: true}
	for _, bad := range []LabTarget{{root, "api", port + 1}, {t.TempDir(), "api", port}} {
		if _, err := a.LabChaosStart(bad, "", false, f); err == nil {
			t.Fatal("started on", bad)
		}
	}
	if _, err := a.LabChaosStart(LabTarget{root, "api", port}, "web", true, f); err == nil {
		t.Fatal("started in a container there is not")
	}
	if _, err := a.relayImage(t.Context()); err == nil {
		t.Fatal("an image without an engine")
	}
	s, err := a.LabChaosStart(LabTarget{root, "api", port}, "", false, f)
	if err != nil || a.LabChaos().Address != s.Address {
		t.Fatal(s, err)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	if _, err := client.Get("http://" + s.Address); err == nil {
		t.Fatal("not cut")
	}
	if _, err := a.LabChaosStop(); err != nil {
		t.Fatal(err)
	}
	res, err := client.Get("http://" + s.Address)
	if err != nil {
		t.Fatal("cut after the stop:", err)
	}
	res.Body.Close()
	a.LabChaosClose()
	if a.LabChaos().Address != "" {
		t.Fatal("open after the close")
	}
}
