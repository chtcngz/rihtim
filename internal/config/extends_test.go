package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A service built on a base of another compose file, as compose's extends: the base is read each
// time, its paths are its file's (or the workspace's), its environment goes under the service's.
func TestExtends(t *testing.T) {
	root := t.TempDir()
	write(t, root, "ymls/common.yml", `
x-tz: &tz
  TZ: ${TZ:-Europe/Istanbul}
services:
  golge-env:
    image: busybox:${BUSYBOX:-1}
    env_file: ../envs/infra/.env.golge
    environment:
      <<: *tz
      LEVEL: base
    networks: [backend]
    labels:
      - traefik.enable=true
    volumes:
      - imports/x.conf:/x.conf:ro
      - data:/data
  timed:
    extends:
      service: golge-env
    environment:
      LEVEL: timed
`)
	write(t, root, "envs/infra/.env.golge", "FROM_FILE=1\nLEVEL=file\n")
	write(t, root, "imports/x.conf", "x\n")
	write(t, root, "rihtim.yaml", `project: t
services:
  train:
    extends: {file: ./ymls/common.yml, service: golge-env}
    env:
      LEVEL: own
    compose:
      labels:
        traefik.http.routers.train.rule: PathPrefix(`+"`/x`"+`)
  other:
    extends: {file: ./ymls/common.yml, service: timed}
    profiles: [train, all]
`)
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	s := c.Service("train")
	if s.Image != "busybox:1" {
		t.Errorf("image from the base: %q", s.Image)
	}
	if strings.Join(s.EnvFiles, " ") != "./envs/infra/.env.golge" {
		t.Errorf("env files, relative to the base's file: %v", s.EnvFiles)
	}
	for k, want := range map[string]string{"LEVEL": "own", "TZ": "Europe/Istanbul", "FROM_FILE": "1"} {
		if got, _ := s.Env.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if s.EnvSources["TZ"] != "./ymls/common.yml" || s.EnvSources["FROM_FILE"] != "./envs/infra/.env.golge" {
		t.Errorf("sources: %v", s.EnvSources)
	}
	vols, _ := s.Compose["volumes"].([]any)
	if len(vols) != 2 || vols[0] != "./imports/x.conf:/x.conf:ro" || vols[1] != "data:/data" {
		t.Errorf("volumes (found from the workspace's folder): %v", vols)
	}
	labels, _ := s.Compose["labels"].(map[string]any)
	if labels["traefik.enable"] != "true" || labels["traefik.http.routers.train.rule"] == nil {
		t.Errorf("labels merged: %v", s.Compose["labels"])
	}
	if s.Compose["networks"] == nil || s.Extends.Service != "golge-env" {
		t.Errorf("compose: %v", s.Compose)
	}
	o := c.Service("other")
	if got, _ := o.Env.Get("LEVEL"); got != "timed" || o.Image != "busybox:1" {
		t.Errorf("a base's own extends (same file): LEVEL %q, image %q", got, o.Image)
	}
	if strings.Join(o.Profiles, ",") != "train,all" {
		t.Errorf("profiles: %v", o.Profiles)
	}

	// The base changed: the service sees it on the next load.
	write(t, root, "ymls/common.yml", "services:\n  golge-env:\n    image: busybox:2\n  timed:\n    image: x\n")
	if c, err = Load(root); err != nil {
		t.Fatal(err)
	}
	if c.Service("train").Image != "busybox:2" {
		t.Error("the base is read each time")
	}

	write(t, root, "ymls/common.yml", "services: {}\n")
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "has no service golge-env") {
		t.Errorf("a base that is gone: %v", err)
	}
}
