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
