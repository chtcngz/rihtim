package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/pull"
	"github.com/chtcngz/rihtim/internal/stack"
)

// The Registries card reads and saves this computer's registries.json; strict mode starts off.
func TestPullSettingsBindings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	dockerDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{"auths":{"nexus.corp:8082":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dockerDir)

	a := &App{plugins: plugins.New(t.TempDir())}
	if _, err := a.PullSettings(); err == nil {
		t.Fatal("no service, no error")
	}
	t.Cleanup(func() {
		backup.EnsureImage = nil
		stack.EnsureImage = nil
		docker.SetImageEnsurer(nil)
		docker.SetDigestAsker(nil)
	})
	a.startPulls(context.Background())
	if backup.EnsureImage == nil || a.plugins.Ensure == nil || stack.EnsureImage == nil {
		t.Fatal("the helpers and the extensions are not pulled through the service")
	}
	if err := a.ensureImage(context.Background(), "alpine:3.22", "backups", nil); err == nil {
		t.Fatal("no engine, no error")
	}
	for _, always := range []bool{false, true} {
		if err := stack.EnsureImage(context.Background(), "postgres:16", "workspace shop", always, nil); err == nil {
			t.Fatalf("always %v: no engine, no error", always)
		}
	}
	v, err := a.PullSettings()
	if err != nil {
		t.Fatal(err)
	}
	if v.Settings.Strict || len(v.Logins) != 1 || v.Logins[0].Registry != "nexus.corp:8082" || v.Path != pull.DefaultPath() {
		t.Fatalf("%+v", v)
	}
	if _, err := a.SetPullSettings(pull.Settings{Rules: []pull.Rule{{Source: "docker.io"}}}); err == nil {
		t.Fatal("a rule without a target was saved")
	}
	v, err = a.SetPullSettings(pull.Settings{Strict: true, Rules: []pull.Rule{{Source: "docker.io", Targets: []string{"nexus.corp:8082/hub"}}}})
	if err != nil || !v.Settings.Strict {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := os.Stat(pull.DefaultPath()); err != nil {
		t.Fatal(err)
	}
	p, err := a.PullPlan("redis:7")
	if err != nil || len(p.Candidates) != 1 || p.Candidates[0].Ref != "nexus.corp:8082/hub/redis:7" || !p.Candidates[0].LoggedIn {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := a.PullPlan(""); err == nil {
		t.Fatal("no image, no error")
	}
}

// A task's log gets a pull's start and end, not each step of its progress.
func TestPullLog(t *testing.T) {
	if pullLog(nil) != nil {
		t.Fatal("a log for no writer")
	}
	var out bytes.Buffer
	log := pullLog(&out)
	log(pull.Status{Phase: pull.PhasePulling, Text: "Pulling nexus/alpine:3.22…"})
	log(pull.Status{Phase: pull.PhasePulling, PullProgress: docker.PullProgress{Layers: 1, Total: 10}, Text: "Pulling · 1/1"})
	log(pull.Status{Phase: pull.PhaseDone, Text: "Pulled nexus/alpine:3.22"})
	if out.String() != "Pulling nexus/alpine:3.22…\nPulled nexus/alpine:3.22\n" {
		t.Fatalf("%q", out.String())
	}
}
