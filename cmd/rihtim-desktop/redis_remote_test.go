package main

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestRedisRemoteContext(t *testing.T) {
	for _, unsafe := range []docker.DockerContext{{Type: docker.ContextTCP}, {Type: docker.ContextTCPTLS}, {Type: docker.ContextSSH, SSHInsecureIgnoreHostKey: true}} {
		if redisDockerAllowed(unsafe) {
			t.Fatal("unverified transport")
		}
	}
	id := strings.Repeat("c", 64)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/"+id+"/json" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"Id":%q,"Name":"/another-cache","Config":{"Image":"redis:7"},"State":{"Running":true}}`, id)
	}))
	defer srv.Close()
	root := t.TempDir()
	ca := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	m := docker.NewContextManager(filepath.Join(root, "contexts.json"))
	saved, err := m.Upsert(docker.DockerContext{Name: "remote", Type: docker.ContextTCPTLS, Host: "tcp://" + srv.Listener.Addr().String(), TLSVerify: true, TLSCAPath: ca})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Switch(saved.ID); err != nil {
		t.Fatal(err)
	}
	a := &App{ctx: context.Background(), contexts: m}
	if _, err := a.OpenRedisContainer("other", id); err == nil {
		t.Fatal("wrong engine")
	}
	session, err := a.OpenRedisContainer(saved.ID, id)
	if err != nil || session.Container != id || session.Service != "another-cache" {
		t.Fatal(session, err)
	}
	defer a.CloseRedisView(session.Token)
	if _, err = m.Switch(docker.ContextLocal); err != nil {
		t.Fatal(err)
	}
	if a.redisCurrent(a.redis) {
		t.Fatal("stale engine")
	}
}
