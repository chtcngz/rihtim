package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

const sample = "../../examples/compose-sample"

func TestDetectFindsEveryComposeFile(t *testing.T) {
	d, err := Detect(sample)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "sample-stack" {
		t.Errorf("name from the compose file: %q", d.Name)
	}
	var paths []string
	for _, c := range d.Candidates {
		paths = append(paths, c.Path)
	}
	if got := strings.Join(paths, " "); got != "docker-compose.yml ymls/common.yml ymls/train.yml" {
		t.Errorf("candidates: %s", got)
	}
	if !d.Candidates[0].Main {
		t.Error("docker-compose.yml is the main file")
	}
}

// The sample imported into a new workspace: the project copied whole (the original untouched),
// anchors merged, Traefik become the gateway, a PathPrefix router a route; and what is written
// loads and generates.
func TestImportSampleElsewhere(t *testing.T) {
	target := filepath.Join(t.TempDir(), "ws")
	original, _ := os.ReadFile(filepath.Join(sample, "rihtim.yaml"))
	p, err := Make(Options{Source: sample, Target: target, On: []string{"docker-compose.yml", "ymls/common.yml"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.InPlace {
		t.Fatal("not in place")
	}
	byName := map[string]ServicePlan{}
	for _, s := range p.Services {
		byName[s.Name] = s
	}
	if _, ok := byName["traefik"]; ok {
		t.Error("the project's traefik is the gateway, not a service")
	}
	if api := byName["api"]; api.Route != "/api" || api.Port != 8081 || !api.Enabled {
		t.Errorf("api: %+v", api)
	}
	if train := byName["train"]; train.Route != "" || train.Enabled {
		t.Errorf("train: a Host rule stays a label, and its file is off: %+v", train)
	}
	// As the project's train-service: websecure, TLS and a middleware of the files kept on the
	// route's router; its base kept as a reference; its profiles kept.
	if ts := byName["train-service"]; ts.Route != "/api/train" || ts.Port != 8090 || ts.Enabled || strings.Join(ts.Profiles, ",") != "train,all" {
		t.Errorf("train-service: %+v", ts)
	}
	if _, ok := byName["golge-env"]; ok {
		t.Error("golge-env is a base (no image), not a service")
	}
	for _, want := range []string{"extends:\n      file: ./ymls/common.yml\n      service: golge-env", "router:\n      entrypoints:\n        - websecure\n      tls: true\n      middlewares:\n        - simple-chain@file", "strip_prefix: false", "profiles:\n      - train\n      - all"} {
		if !strings.Contains(p.YAML, want) {
			t.Errorf("rihtim.yaml lacks %q", want)
		}
	}
	if got := strings.Join(p.Copies, " "); got != ".env docker-compose.yml envs imports ymls" {
		t.Errorf("copied: %s (rihtim.yaml and .rihtim are not)", got)
	}
	if p.CopyFiles < 10 || p.CopySize == 0 {
		t.Errorf("copy: %d files, %d bytes", p.CopyFiles, p.CopySize)
	}
	for _, want := range []string{"restart: unless-stopped", "static_file: ./imports/traefik/traefik.yml", "dashboard_port: 8089", "port: ${GATEWAY_PORT:-${HTTP_PORT}}", "traefik.tcp.routers.kafka.rule=HostSNI(`*`)", "- ./envs/infra/.env.kafka"} {
		if !strings.Contains(p.YAML, want) {
			t.Errorf("rihtim.yaml lacks %q", want)
		}
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(sample, "rihtim.yaml")); string(after) != string(original) {
		t.Error("the original project was changed")
	}
	for _, f := range []string{"docker-compose.yml", "ymls/train.yml", "imports/jasper/export.zip", ".env"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s is not in the copy", f)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".rihtim")); err == nil {
		t.Error(".rihtim is not copied")
	}
	c, err := config.Load(root)
	if err != nil {
		t.Fatalf("the written workspace does not load: %v\n%s", err, p.YAML)
	}
	if g, _ := c.Service("kafka").Env.Get("KAFKA_NODE_ID"); g != "1" {
		t.Errorf("kafka's env file: %q", g)
	}
	if c.Gateway.Port != 8088 {
		t.Errorf("gateway port from the project's .env: %d", c.Gateway.Port)
	}
	plan, err := generate.PlanTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	if plan.EntryPoint != "web" || !strings.HasSuffix(filepath.ToSlash(plan.UserDynamic), "imports/traefik/dynamic") || !strings.HasPrefix(plan.UserDynamic, root) {
		t.Errorf("traefik plan: %+v", plan)
	}
	if _, err := generate.Write(c, state.State{}); err != nil {
		t.Fatal(err)
	}
	compose, _ := os.ReadFile(generate.FilesOf(root).Compose)
	// train-service is off (its profile is): its route goes to the developer's machine only.
	for _, want := range []string{"train-service,/api/train,0,-,8090,websecure,{},simple-chain@file api,/api,1,http://api:8081,8081,-,-,- web,/,1,http://web:8080,8080,-,-,-", "GATEWAY_API: rihtim-api", "--configFile=/rihtim/static/traefik.yml", "backend", "127.0.0.1:8089:18080"} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("compose lacks %q", want)
		}
	}
	// The same folder again: not over a workspace.
	if _, err := Apply(p); err == nil {
		t.Error("a folder that is not empty must not be imported into")
	}
}

func TestImportDefaultFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("RIHTIM_WORKSPACES", home)
	os.MkdirAll(filepath.Join(home, "sample-stack"), 0o755)
	p, err := Make(Options{Source: sample})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "sample-stack-2"); p.Target != want || p.InPlace {
		t.Errorf("target %s, want %s (the first is taken)", p.Target, want)
	}
}

func TestImportInPlaceKeepsRelativePaths(t *testing.T) {
	p, err := Make(Options{Source: sample, InPlace: true})
	if err != nil {
		t.Fatal(err)
	}
	if !p.InPlace || len(p.Copies) != 0 {
		t.Errorf("in place, nothing copied: %v", p.Copies)
	}
	if !strings.Contains(p.YAML, "- ./envs/infra/.env.kafka") {
		t.Error("env file path relative to the project")
	}
}

func TestRename(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("# x\nproject: a\nservices: {}\n"), 0o644)
	if err := Rename(root, "Başka Proje"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "rihtim.yaml"))
	if !strings.Contains(string(data), "project: baska-proje\n") {
		t.Errorf("%s", data)
	}
}

// include as compose reads it: an entry's path and project_directory from the including file's
// project folder; the included file's relative paths from project_directory (here the project's
// own), else from the included file's folder.
func TestImportIncludeProjectDirectory(t *testing.T) {
	src := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose.yml", `include:
  - path: ymls/announce.yml
    project_directory: .
  - path: [ymls/usync.yml]
    project_directory: .
    env_file: ./envs/other.env
  - ymls/nested/own.yml
services:
  db:
    image: postgres:16
`)
	write("ymls/common.yml", "services:\n  java-base:\n    image: eclipse-temurin:21\n")
	write("ymls/announce.yml", `services:
  announce:
    extends:
      file: ymls/common.yml
      service: java-base
    env_file: [./envs/infra/.env.kafka]
    volumes:
      - ./imports/announce:/opt/announce
`)
	write("ymls/usync.yml", "services:\n  user-sync:\n    image: alpine\n    env_file: ./envs/infra/.env.kafka\n")
	write("ymls/nested/own.yml", "services:\n  own:\n    image: alpine\n    env_file: ./own.env\n")
	write("ymls/nested/own.env", "OWN=1\n")
	write("envs/infra/.env.kafka", "KAFKA=1\n")
	write("envs/other.env", "OTHER=1\n")
	write("imports/announce/app.properties", "x=1\n")

	p, err := Make(Options{Source: src, Target: filepath.Join(t.TempDir(), "ws"), On: []string{"docker-compose.yml"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"file: ./ymls/common.yml", "- ./envs/infra/.env.kafka", "- ./imports/announce:/opt/announce", "- ./ymls/nested/own.env"} {
		if !strings.Contains(p.YAML, want) {
			t.Errorf("rihtim.yaml lacks %q\n%s", want, p.YAML)
		}
	}
	var envWarned bool
	for _, w := range p.Warnings {
		if strings.Contains(w, "missing") || strings.Contains(w, "not found") {
			t.Errorf("warning: %s", w)
		}
		envWarned = envWarned || strings.Contains(w, "env_file ./envs/other.env is not read")
	}
	if !envWarned {
		t.Errorf("an include's own env_file is warned about: %v", p.Warnings)
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(root)
	if err != nil {
		t.Fatalf("the written workspace does not load: %v\n%s", err, p.YAML)
	}
	if c.Service("announce").Image != "eclipse-temurin:21" {
		t.Errorf("announce's image from its base: %q", c.Service("announce").Image)
	}
	if v, _ := c.Service("user-sync").Env.Get("KAFKA"); v != "1" {
		t.Errorf("user-sync's env file: %q", v)
	}
}
