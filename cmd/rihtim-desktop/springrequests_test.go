package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// The requests of a Spring service that runs in the IDE: closed, behind a login, then read.
func TestSpringRequestsInIDE(t *testing.T) {
	open, pass := false, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, got, _ := r.BasicAuth()
		switch {
		case got != pass:
			w.WriteHeader(http.StatusUnauthorized)
		case open && r.URL.Path == "/shop/v3/api-docs":
			fmt.Fprint(w, `{"openapi":"3.1.0","paths":{"/orders":{"get":{}}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	root := t.TempDir()
	for name, content := range map[string]string{
		"rihtim.yaml":  fmt.Sprintf("project: rihtim-requests-test\nservices:\n  shop:\n    build: {context: shop, dockerfile: Dockerfile}\n    port: 8080\n    local_port: %d\n    switch: true\n", port),
		"shop/pom.xml": "<groupId>org.springframework.boot</groupId><artifactId>springdoc-openapi-starter-webmvc-ui</artifactId>",
		"shop/src/main/resources/application.properties": "server.servlet.context-path=/shop\n",
		"shop/Dockerfile": "FROM x",
	} {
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
	look := func(want string) SpringRequests {
		t.Helper()
		v, err := a.SpringRequests(root, "shop", false)
		if err != nil || v.State != want || v.Where != "ide" || v.Source != "rihtim-requests-test/shop" || v.CanAdd || v.CanOpen {
			t.Fatalf("%+v %v", v, err)
		}
		return v
	}
	if v := look(spring.Closed); v.Values[spring.DocsKey] != "true" {
		t.Fatalf("%+v", v)
	}
	open, pass = true, "p"
	look(spring.Login)
	if err := a.SpringDocsLogin(root, "shop", spring.DocsLogin{User: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	if v := look(spring.Ready); v.Base != fmt.Sprintf("http://host.docker.internal:%d", port) || v.Document == "" || v.Login.User != "u" {
		t.Fatalf("%+v", v)
	}
	// Rıhtım does not start it: nothing to open or to add.
	if _, err := a.SpringDocsOpen(root, "shop", true); err == nil {
		t.Error("opened")
	}
	if _, err := a.SpringDocsAdd(root, "shop", true); err == nil {
		t.Error("added")
	}
	other := t.TempDir()
	if a.SpringDocsLogin(other, "shop", spring.DocsLogin{}) == nil {
		t.Error("another workspace's login")
	}
	if _, err := a.SpringRequests(other, "shop", false); err == nil {
		t.Error("another workspace's requests")
	}
}
