package docker

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The local engine is the developer's DOCKER_HOST with its TLS settings, as the docker CLI reads them:
// an engine in WSL is often reached so (tcp://127.0.0.1:2376).
func TestLocalEngineReadsDockerHostsTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "OK") }))
	t.Cleanup(srv.Close)
	certs := t.TempDir()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(certs, "ca.pem"), ca, 0o600); err != nil {
		t.Fatal(err)
	}
	host := "tcp://" + strings.TrimPrefix(srv.URL, "https://")
	for _, c := range []struct {
		name, verify, tls, certs string
		ok                       bool
	}{
		{"verified with its CA", "1", "", certs, true},
		{"not verified", "", "1", "", true},
		{"a CA alone turns it on", "", "", certs, true},
		{"an unknown CA is refused", "1", "", t.TempDir(), false},
		{"no TLS asked for", "", "", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("DOCKER_CONFIG", t.TempDir())
			t.Setenv("DOCKER_HOST", host)
			t.Setenv("DOCKER_TLS_VERIFY", c.verify)
			t.Setenv("DOCKER_TLS", c.tls)
			t.Setenv("DOCKER_CERT_PATH", c.certs)
			for _, cl := range []*Client{NewClient(builtinLocalContext()), localClient(host)} {
				if got := cl.Ping(context.Background()); got.OK != c.ok {
					t.Errorf("ok %v, want %v: %s", got.OK, c.ok, got.Error)
				}
				cl.Close()
			}
		})
	}
}

// The CLI pointed at another engine must not use DOCKER_HOST's TLS settings on it.
func TestCLIEnvDropsDockerHostsTLS(t *testing.T) {
	env := NewClient(DockerContext{ID: "d", Name: "Desktop", Host: "npipe:////./pipe/docker_engine", Type: ContextNpipe}).CLIEnv()
	for _, want := range []string{"DOCKER_TLS_VERIFY=", "DOCKER_CERT_PATH=", "DOCKER_HOST=npipe:////./pipe/docker_engine"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %q", want, env)
		}
	}
	env = NewClient(DockerContext{ID: "t", Name: "TLS", Host: "tcp+tls://h:2376", Type: ContextTCPTLS, TLSCAPath: "/c/ca.pem", TLSVerify: true}).CLIEnv()
	if slices.Index(env, "DOCKER_TLS_VERIFY=1") < slices.Index(env, "DOCKER_TLS_VERIFY=") {
		t.Errorf("the context's own settings come last: %q", env)
	}
}
