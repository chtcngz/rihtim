package stack

import (
	"bytes"
	"context"
	"os"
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
