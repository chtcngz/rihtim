package stack

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestUnmarshalTraefikRouterTLS(t *testing.T) {
	payload := `[
		{"entryPoints":["web"],"service":"rihtim-api","rule":"PathPrefix(` + "`/api`" + `)","priority":18,"status":"enabled","name":"rihtim-api@file","provider":"file"},
		{"entryPoints":["websecure"],"service":"rihtim-train-service","rule":"PathPrefix(` + "`/api/train`" + `)","priority":9223372036854775806,"tls":{"options":"default"},"status":"enabled","name":"rihtim-train-service@file","provider":"file"}
	]`
	routers, err := decodeRouters("http", strings.NewReader(payload))
	if err != nil {
		t.Fatalf("decodeRouters: %v", err)
	}
	if len(routers) != 2 {
		t.Fatalf("expected 2 routers, got %d", len(routers))
	}
	if routers[0].TLS || routers[0].Protocol != "http" {
		t.Fatalf("unexpected first router: %+v", routers[0])
	}
	if !routers[1].TLS || routers[1].Priority != 9223372036854775806 {
		t.Fatalf("unexpected TLS router: %+v", routers[1])
	}
}

func TestSetProfileAllOff(t *testing.T) {
	dir := t.TempDir()
	yamlText := `project: prof-test
gateway:
  kind: none
services:
  core:
    image: alpine:latest
  worker:
    image: alpine:latest
    profiles: [train]
`
	if err := os.WriteFile(filepath.Join(dir, "rihtim.yaml"), []byte(yamlText), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureProfile(); err != nil {
		t.Fatal(err)
	}
	// Mark worker disabled in state so SetProfile exercises turning the last profile off
	// without invoking external docker compose in unit test.
	if _, err := s.Store.Update(func(st *state.State) {
		st.Enabled = map[string]bool{"worker": false}
	}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.SetProfile(context.Background(), &out, "train", false); err != nil {
		t.Fatalf("expected turning off last profile to succeed, got: %v", err)
	}
	c, st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Profiles) != 0 {
		t.Fatalf("expected 0 active profiles, got %v", st.Profiles)
	}
	if generate.Enabled(c.Service("worker"), st) {
		t.Fatal("expected worker to be disabled when 0 profiles are active")
	}
}

// Services of the compose files with the same Traefik rule: the Traefik tab and Trace name the one
// the gateway sends the route to, and turning it off hands the route to the next.
func TestSharedRouteFollowsTheServiceThatIsOn(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root := t.TempDir()
	compose := "services:\n"
	for _, n := range []string{"user-service", "user-service-ter"} {
		compose += "  " + n + ":\n    image: busybox:1\n    labels:\n" +
			"      - traefik.http.routers." + n + ".rule=PathPrefix(`/api/user`)\n" +
			"      - traefik.http.services." + n + ".loadbalancer.server.port=8080\n"
	}
	for name, body := range map[string]string{
		"compose.yaml": compose,
		"rihtim.yaml":  "project: shared\ncompose:\n  files: [compose.yaml]\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		c, st, err := s.Load()
		if err != nil {
			t.Fatal(err)
		}
		var info TraefikInfo
		traefikFiles(c, st, &info)
		if len(info.Routes) != 1 || info.Routes[0].Service != want {
			t.Errorf("routes %+v, want one, to %s", info.Routes, want)
		}
		if tr, err := s.Trace(info, "/api/user/1"); err != nil || tr.Service != want {
			t.Errorf("trace goes to %q (%v), want %s", tr.Service, err, want)
		}
	}
	check("user-service")
	if _, err := state.NewStore(root).Update(func(st *state.State) { st.Enabled = map[string]bool{"user-service": false} }); err != nil {
		t.Fatal(err)
	}
	check("user-service-ter")
}
