package config

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A project with env files written every way compose takes them: a string, a list, path with
// required, a variable in the path, under an extends of another file, in an -f override and in
// an included project.
var legacyEnvProject = map[string]string{
	"rihtim.yaml": "project: legacy\ncompose:\n  files: [compose.yaml, compose.override.yaml]\n",
	".env":        "STAGE=dev\n",
	"compose.yaml": `include:
  - path: sub/compose.yaml
services:
  api:
    image: api
    extends: {file: base/base.yaml, service: common}
    env_file:
      - envs/api.env
      - path: envs/${STAGE}.env
        required: false
      - path: envs/missing.env
        required: false
    environment:
      OWN: "1"
      SHARED: from-compose
  worker:
    image: worker
    env_file: envs/api.env
    environment:
      - LIST=x
      - BARE
`,
	"compose.override.yaml": `services:
  worker:
    env_file: [envs/extra.env]
    environment: {EXTRA_INLINE: "y"}
`,
	"base/base.yaml": `services:
  common:
    env_file: common.env
    environment: {BASE_INLINE: b}
`,
	"base/common.env":  "COMMON=c\n",
	"envs/api.env":     "API=a\nSHARED=from-file\n",
	"envs/dev.env":     "DEV=d\n",
	"envs/extra.env":   "EXTRA=e\n",
	"sub/compose.yaml": "services:\n  sub:\n    image: sub\n    env_file: sub.env\n",
	"sub/sub.env":      "SUB=s\n",
}

func TestUnresolvedFromFiles(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, legacyEnvProject)
	sc := scanCompose(root, []string{filepath.Join(root, "compose.yaml"), filepath.Join(root, "compose.override.yaml")})
	services := map[string]any{"api": map[string]any{}, "worker": map[string]any{}, "sub": map[string]any{}}
	lookup := func(name string) (string, bool) {
		if name == "STAGE" {
			return "dev", true
		}
		return "", false
	}
	got := mapOf(unresolvedFromFiles(sc, services, lookup)["services"])

	files := func(name string) []envFile { return envFilesOf(mapOf(got[name])["env_file"]) }
	want := map[string][]envFile{
		"api": {
			{filepath.Join(root, "base", "common.env"), true},
			{filepath.Join(root, "envs", "api.env"), true},
			{filepath.Join(root, "envs", "dev.env"), false},
			{filepath.Join(root, "envs", "missing.env"), false},
		},
		"worker": {
			{filepath.Join(root, "envs", "api.env"), true},
			{filepath.Join(root, "envs", "extra.env"), true},
		},
		"sub": {{filepath.Join(root, "sub", "sub.env"), true}},
	}
	for name, w := range want {
		if g := files(name); !reflect.DeepEqual(g, w) {
			t.Errorf("%s env files = %v, want %v", name, g, w)
		}
	}
	keys := func(name string) []string {
		var out []string
		for k := range mapOf(mapOf(got[name])["environment"]) {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	if g := keys("api"); !reflect.DeepEqual(g, []string{"BASE_INLINE", "OWN", "SHARED"}) {
		t.Errorf("api inline keys = %v", g)
	}
	if g := keys("worker"); !reflect.DeepEqual(g, []string{"BARE", "EXTRA_INLINE", "LIST"}) {
		t.Errorf("worker inline keys = %v", g)
	}
}

// docker compose 2.35 to 2.40 takes --no-env-resolution and leaves the env files out of its answer
// all the same: only 5.0 and newer are asked with it.
func TestComposeKeepsEnvFilesFromVersion5(t *testing.T) {
	key, v := composeVersionOK.key, composeVersionOK.v
	defer func() { composeVersionOK.key, composeVersionOK.v = key, v }()
	for version, want := range map[string]bool{
		"2.27.0": false, "2.35.1": false, "2.40.3": false, "2.40.3-desktop.1": false,
		"5.0.0": true, "5.0.0-desktop.1": true, "5.8.1": true,
	} {
		composeVersionOK.key, composeVersionOK.v = composeVersionKey(), version
		if got := composeKeepsEnvFiles(context.Background()); got != want {
			t.Errorf("docker compose %s: %v, want %v", version, got, want)
		}
	}
}

// Whatever docker compose is installed, a service has its env files and each variable the file it
// is written in.
func TestEnvFilesAreReadWithThisCompose(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root := t.TempDir()
	writeFiles(t, root, legacyEnvProject)
	ForgetModel()
	defer ForgetModel()
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range c.Services {
		if s.Name != "api" {
			continue
		}
		if want := []string{"./base/common.env", "./envs/api.env", "./envs/dev.env"}; !reflect.DeepEqual(s.EnvFiles, want) {
			t.Errorf("api's env files: %v, want %v", s.EnvFiles, want)
		}
		if s.EnvSources["API"] != "./envs/api.env" || s.EnvSources["OWN"] != "./compose.yaml" {
			t.Errorf("api's variables come from %v", s.EnvSources)
		}
		return
	}
	t.Fatal("no service api")
}

// With a docker compose that has --no-env-resolution, the workspace reads the same without it
// (as on docker compose 2.27 to 2.40): same env files, values and sources.
func TestComposeWithoutEnvResolutionReadsTheSame(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	saved := composeKeepsEnvFiles
	defer func() { composeKeepsEnvFiles = saved; ForgetModel() }()
	if !saved(context.Background()) {
		t.Skip("this docker compose does not tell the env files: nothing to compare with")
	}

	legacy := t.TempDir()
	writeFiles(t, legacy, legacyEnvProject)
	for _, root := range []string{legacy, "../../examples/compose-sample"} {
		ForgetModel()
		composeKeepsEnvFiles = saved
		withFlag, err := Load(root)
		if err != nil {
			t.Fatalf("%s with --no-env-resolution: %v", root, err)
		}
		ForgetModel()
		composeKeepsEnvFiles = func(context.Context) bool { return false }
		without, err := Load(root)
		if err != nil {
			t.Fatalf("%s without --no-env-resolution: %v", root, err)
		}
		if len(withFlag.Services) != len(without.Services) || len(withFlag.Services) == 0 {
			t.Fatalf("%s: %d services with the flag, %d without", root, len(withFlag.Services), len(without.Services))
		}
		for i, a := range withFlag.Services {
			b := without.Services[i]
			if !reflect.DeepEqual(a.EnvFiles, b.EnvFiles) {
				t.Errorf("%s: %s env files: %v with the flag, %v without", root, a.Name, a.EnvFiles, b.EnvFiles)
			}
			if !reflect.DeepEqual(a.Env, b.Env) {
				t.Errorf("%s: %s env: %v with the flag, %v without", root, a.Name, a.Env, b.Env)
			}
			if !reflect.DeepEqual(a.EnvSources, b.EnvSources) {
				t.Errorf("%s: %s env sources: %v with the flag, %v without", root, a.Name, a.EnvSources, b.EnvSources)
			}
		}
	}
}

// A docker compose older than Rıhtım needs is named, with what to do, before it is run on the project.
func TestTooOldComposeSaysSo(t *testing.T) {
	// Docker on Windows cannot execute the shell plugin used below.
	if runtime.GOOS == "windows" {
		_, err := validateComposeVersion("v2.20.0\r\n")
		if err == nil || !strings.Contains(err.Error(), "too old") || !strings.Contains(err.Error(), minComposeVersion) {
			t.Fatalf("unexpected version error: %v", err)
		}
		return
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	dir := t.TempDir()
	plugin := "#!/bin/sh\nif [ \"$1\" = docker-cli-plugin-metadata ]; then echo '{\"SchemaVersion\":\"0.1.0\",\"Vendor\":\"test\",\"Version\":\"2.20.0\"}'; exit 0; fi\nfor a; do case $a in --short) echo 2.20.0; exit 0;; esac; done\necho 'unknown flag: --no-env-resolution' >&2; exit 1\n"
	writeFiles(t, dir, map[string]string{"cli-plugins/docker-compose": plugin})
	if err := os.Chmod(filepath.Join(dir, "cli-plugins", "docker-compose"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", dir)
	composeChecked.Lock()
	composeChecked.ok = false
	composeChecked.Unlock()
	ForgetModel()
	defer ForgetModel()
	root := t.TempDir()
	writeFiles(t, root, legacyEnvProject)
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), "too old") || !strings.Contains(err.Error(), minComposeVersion) {
		t.Fatalf("want a too old error naming %s, got %v", minComposeVersion, err)
	}
}

// The event-platform example loads as a compose workspace: its traefik service is the gateway, and
// each Traefik PathPrefix router a route.
func TestEventPlatformExampleLoads(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root, _ := filepath.Abs("../../examples/event-platform")
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Gateway.Service != "traefik" || c.Gateway.Kind != Traefik {
		t.Errorf("gateway: %q %q", c.Gateway.Service, c.Gateway.Kind)
	}
	routes := map[string]string{"web": "/", "echo-api": "/api/echo", "keycloak": "/auth", "kafka-ui": "/kafka-ui"}
	for name, route := range routes {
		svc := c.Service(name)
		if svc == nil {
			t.Fatalf("no service %s", name)
		}
		if svc.Route != route {
			t.Errorf("%s: route %q, want %q", name, svc.Route, route)
		}
	}
	if echo := c.Service("echo"); echo == nil || echo.LocalPort != 8088 || !echo.Switch || !echo.Strips() {
		t.Errorf("echo-api by its short name, on 8088 locally, switched, its prefix stripped: %+v", echo)
	}
	if c.Service("keycloak").Strips() {
		t.Error("keycloak serves under /auth itself")
	}
	if len(c.Services) < 15 {
		t.Errorf("%d services", len(c.Services))
	}
	if len(c.Warnings) > 0 {
		t.Errorf("warnings: %v", c.Warnings)
	}
}

// The data-playground example loads: every service named in rihtim.yaml is in the compose file, and
// the published ports are not the usual ones, so it runs beside another project.
func TestDataPlaygroundExampleLoads(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root, _ := filepath.Abs("../../examples/data-playground")
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Gateway.Service != "traefik" || c.Gateway.Kind != Traefik {
		t.Errorf("gateway: %q %q", c.Gateway.Service, c.Gateway.Kind)
	}
	for _, name := range []string{"postgres", "redis", "kafka", "redis-seed", "kafka-seed", "live-orders", "live-redis", "live-events", "fulfilment", "analytics", "billing"} {
		if svc := c.Service(name); svc == nil || svc.Description == "" {
			t.Errorf("%s: %+v", name, svc)
		}
	}
	if len(c.Warnings) > 0 {
		t.Errorf("warnings: %v", c.Warnings)
	}
	b, err := os.ReadFile(filepath.Join(root, "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, port := range []string{":-80}", ":-5432}", ":-6379}", ":-9092}"} {
		if strings.Contains(string(b), port) {
			t.Errorf("a usual port is published: %s", port)
		}
	}
}

// COMPOSE_CONVERT_WINDOWS_PATHS makes docker compose tell mounts as /d/proje/web: Rıhtım, which opens
// them, said every mounted file is missing.
func TestReadingEnvKeepsThisComputersPaths(t *testing.T) {
	got := ReadingEnv([]string{"A=1", "COMPOSE_CONVERT_WINDOWS_PATHS=1", "compose_convert_windows_paths=true", "B=2"})
	if want := []string{"A=1", "B=2", "COMPOSE_CONVERT_WINDOWS_PATHS=0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestMountsAreThisComputersPaths(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	t.Setenv("COMPOSE_CONVERT_WINDOWS_PATHS", "1")
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"rihtim.yaml":  "project: mounts\ncompose:\n  files: [compose.yaml]\n",
		".env":         "COMPOSE_CONVERT_WINDOWS_PATHS=1\n",
		"compose.yaml": "services:\n  web:\n    image: web\n    volumes: [./web:/web]\n",
		"web/a.txt":    "a",
	})
	ForgetModel()
	defer ForgetModel()
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	m, err := readComposeModel(c)
	if err != nil {
		t.Fatal(err)
	}
	mounts, _ := mapOf(mapOf(m.Resolved["services"])["web"])["volumes"].([]any)
	if len(mounts) != 1 {
		t.Fatalf("mounts: %v", mounts)
	}
	src, _ := mapOf(mounts[0])["source"].(string)
	if _, err := os.Stat(filepath.Join(src, "a.txt")); err != nil {
		t.Errorf("the mounted folder is told as %q: %v", src, err)
	}
}
