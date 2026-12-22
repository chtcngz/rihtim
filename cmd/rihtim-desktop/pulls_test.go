package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/pull"
)

// The Registries card reads and saves this computer's registries.json; strict mode starts off.
func TestPullSettingsBindings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	docker := t.TempDir()
	if err := os.WriteFile(filepath.Join(docker, "config.json"), []byte(`{"auths":{"nexus.corp:8082":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", docker)

	a := &App{}
	if _, err := a.PullSettings(); err == nil {
		t.Fatal("no service, no error")
	}
	a.startPulls(context.Background())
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
