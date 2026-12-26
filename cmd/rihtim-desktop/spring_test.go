package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// A Spring service that runs in the IDE: found by its build file, asked at its local port alone.
func TestSpringInIDE(t *testing.T) {
	open, level := false, "INFO"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		one := fmt.Sprintf(`{"configuredLevel":%q,"effectiveLevel":%q}`, level, level)
		switch {
		case r.URL.Path == "/actuator/health":
			fmt.Fprint(w, `{"status":"UP"}`)
		case !open:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost:
			level = "DEBUG"
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/actuator/loggers/ROOT":
			fmt.Fprint(w, one)
		default:
			fmt.Fprintf(w, `{"loggers":{"ROOT":%s}}`, one)
		}
	}))
	defer srv.Close()
	root := t.TempDir()
	text := fmt.Sprintf("project: rihtim-spring-test\nservices:\n  shop:\n    build: {context: shop, dockerfile: Dockerfile}\n    port: 8080\n    local_port: %d\n    switch: true\n  web:\n    image: demo\n", srv.Listener.Addr().(*net.TCPAddr).Port)
	for name, content := range map[string]string{"rihtim.yaml": text, "shop/pom.xml": "<groupId>org.springframework.boot</groupId>", "shop/Dockerfile": "FROM x"} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{ctx: t.Context(), contexts: docker.DefaultManager(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	defer a.spring.Close()

	if app, err := a.SpringApp(root, "shop"); err != nil || !app.Spring || app.Where != "ide" {
		t.Fatal(app, err)
	}
	if app, err := a.SpringApp(root, "web"); err != nil || app.Spring {
		t.Fatal(app, err)
	}
	if _, err := a.SpringApp(root, "gone"); err == nil {
		t.Fatal("a service there is not")
	}
	v, err := a.SpringLook(root, "shop")
	if err != nil || v.State != spring.Closed || len(v.Values) != 1 || !strings.Contains(v.Values[spring.ExposeKey], "loggers") {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := a.SpringOpen(root, "shop", true); err == nil {
		t.Fatal("no container to open")
	}
	open = true
	if v, err = a.SpringLook(root, "shop"); err != nil || v.State != spring.Ready {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := a.SpringLevel(root, "shop", "ROOT", "DEBUG"); err != nil || len(v.Changes) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := a.SpringTopic(root, "shop", "sql", true); err == nil {
		t.Fatalf("%+v", v)
	}
	if o, err := a.SpringOverview(root, "shop"); err != nil || o.Health != "UP" || o.Metrics {
		t.Fatalf("%+v %v", o, err)
	}
	other := t.TempDir()
	if _, err := a.SpringOverview(other, "shop"); err == nil {
		t.Fatal("another workspace")
	}
	if _, err := a.SpringLevel(other, "shop", "ROOT", "INFO"); err == nil {
		t.Fatal("another workspace")
	}
	if a.SpringLogin(other, "shop", "u", "p") == nil {
		t.Fatal("another workspace")
	}
	if err := a.SpringLogin(root, "shop", "u", "p"); err != nil {
		t.Fatal(err)
	}
	if !springOpened(map[string]string{spring.ExposeKey: v.Values[spring.ExposeKey] + ",prometheus"}) || springOpened(map[string]string{spring.ExposeKey: "health"}) {
		t.Fatal("what was opened from here")
	}
}
