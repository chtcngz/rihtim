package importer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

const sample = "../config/testdata/compose-sample"

// needCompose skips a test where docker compose is not installed: the project is read by it.
func needCompose(t *testing.T) {
	t.Helper()
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
}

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
		if c.Main != (c.Path == "docker-compose.yml") || c.Selected != c.Main {
			t.Errorf("%s: main %v, selected %v", c.Path, c.Main, c.Selected)
		}
		if !c.Main && !c.Included {
			t.Errorf("%s is read through the main file (include, extends)", c.Path)
		}
	}
	if got := strings.Join(paths, " "); got != "docker-compose.yml ymls/app.yml ymls/common.yml ymls/train.yml" {
		t.Errorf("candidates: %s", got)
	}
}

// The sample imported into a new workspace: the project copied whole and untouched, rihtim.yaml
// only naming its compose file; what docker compose reads of it is the workspace's.
func TestImportSampleElsewhere(t *testing.T) {
	needCompose(t)
	target := filepath.Join(t.TempDir(), "ws")
	original, _ := os.ReadFile(filepath.Join(sample, "docker-compose.yml"))
	p, err := Make(Options{Source: sample, Target: target, Off: []string{"train"}})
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
	if api := byName["api"]; api.Route != "/api" || api.Port != 8081 || api.LocalPort != 8081 || !api.Enabled || api.File != "ymls/app.yml" {
		t.Errorf("api: %+v", api)
	}
	if train := byName["train"]; train.Route != "" || train.Enabled {
		t.Errorf("train: a Host rule stays a label, and it is off: %+v", train)
	}
	if ts := byName["train-service"]; ts.Route != "/api/train" || ts.Port != 8090 || ts.Enabled || strings.Join(ts.Profiles, ",") != "train,all" {
		t.Errorf("train-service: %+v", ts)
	}
	if _, ok := byName["golge-env"]; ok {
		t.Error("golge-env is a base (no image), not a service")
	}
	if !strings.Contains(p.Gateway, "the project's traefik service") {
		t.Errorf("gateway: %s", p.Gateway)
	}
	for _, want := range []string{"project: sample-stack\n", "compose:\n  files:\n    - docker-compose.yml\n", "services:\n  train:\n    enabled: false\n"} {
		if !strings.Contains(p.YAML, want) {
			t.Errorf("rihtim.yaml lacks %q:\n%s", want, p.YAML)
		}
	}
	for _, not := range []string{"image:", "env_file", "volumes:", "labels"} {
		if strings.Contains(p.YAML, not) {
			t.Errorf("rihtim.yaml repeats the compose file (%s):\n%s", not, p.YAML)
		}
	}
	if got := strings.Join(p.Copies, " "); got != ".env docker-compose.yml envs imports ymls" {
		t.Errorf("copied: %s (rihtim.yaml and .rihtim are not)", got)
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(sample, "docker-compose.yml")); string(after) != string(original) {
		t.Error("the original project was changed")
	}
	if copied, _ := os.ReadFile(filepath.Join(root, "docker-compose.yml")); string(copied) != string(original) {
		t.Error("the copy's compose file is the project's, as it is")
	}
	if st, _ := state.NewStore(root).Load(); p.Fresh || st.Fresh {
		t.Errorf("a new workspace uses the volumes that are there: plan %v, state %v", p.Fresh, st.Fresh)
	}
	c, err := config.Load(root)
	if err != nil {
		t.Fatalf("the written workspace does not load: %v\n%s", err, p.YAML)
	}
	if g, _ := c.Service("kafka").Env.Get("KAFKA_NODE_ID"); g != "1" {
		t.Errorf("kafka's env file: %q", g)
	}
	if g, _ := c.Service("train-service").Env.Get("GOLGE_ENV"); g != "sample" {
		t.Errorf("train-service's base's env file: %q", g)
	}
	if c.Gateway.Port != 8088 || c.Gateway.DashboardPort != 8089 || c.Gateway.Service != "traefik" {
		t.Errorf("gateway: %+v", c.Gateway)
	}
	if c.Service("train").IsEnabled() {
		t.Error("train is off")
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
	override, _ := os.ReadFile(generate.FilesOf(root).Override)
	// train-service is off (its profile is): its route goes to the developer's machine only.
	for _, want := range []string{"train-service,/api/train,0,-,8090,websecure,{},simple-chain@file api,/api,1,http://api:8081,8081,-,-,- web,/,1,http://web:8080,8080,-,-,-", "GATEWAY_API: rihtim-api", "--configFile=/rihtim/static/traefik.yml", "127.0.0.1:8089:18080", "8088:80"} {
		if !strings.Contains(string(override), want) {
			t.Errorf("the override lacks %q", want)
		}
	}
	// The same folder again: not over a workspace.
	if _, err := Apply(p); err == nil {
		t.Error("a folder that is not empty must not be imported into")
	}
}

// Asked to delete the volumes: the first start of the new workspace does, and only its first.
func TestImportDeleteVolumes(t *testing.T) {
	needCompose(t)
	src := t.TempDir()
	write(t, src, "docker-compose.yml", "services:\n  db:\n    image: postgres:16\n")
	p, err := Make(Options{Source: src, InPlace: true, DeleteVolumes: true})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Fresh {
		t.Error("asked for: fresh")
	}
	if _, err := Apply(p); err != nil {
		t.Fatal(err)
	}
	if st, _ := state.NewStore(src).Load(); !st.Fresh {
		t.Error("asked for: marked fresh")
	}
	again, err := Make(Options{Source: src, InPlace: true, Overwrite: true, DeleteVolumes: true})
	if err != nil {
		t.Fatal(err)
	}
	if again.Fresh {
		t.Error("a workspace already there keeps its data")
	}
}

func TestImportDefaultFolder(t *testing.T) {
	needCompose(t)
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

func TestImportInPlace(t *testing.T) {
	needCompose(t)
	p, err := Make(Options{Source: sample, InPlace: true})
	if err != nil {
		t.Fatal(err)
	}
	if !p.InPlace || len(p.Copies) != 0 {
		t.Errorf("in place, nothing copied: %v", p.Copies)
	}
	// The example's own rihtim.yaml is what an import in place writes.
	own, _ := os.ReadFile(filepath.Join(sample, "rihtim.yaml"))
	if strings.TrimSpace(string(own)) != strings.TrimSpace(strings.ReplaceAll(p.YAML, filepath.ToSlash(p.ProjectDir), "internal/config/testdata/compose-sample")) {
		t.Errorf("the sample's rihtim.yaml is not what the import writes:\n%s", p.YAML)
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

// An include with project_directory, extends of another file, env files: docker compose's own
// rules, so what the workspace runs is what docker compose runs.
func TestImportIncludeProjectDirectory(t *testing.T) {
	needCompose(t)
	src := t.TempDir()
	write(t, src, "docker-compose.yml", `include:
  - path: ymls/announce.yml
    project_directory: .
  - path: [ymls/usync.yml]
    project_directory: .
  - ymls/nested/own.yml
services:
  db:
    image: postgres:16
`)
	write(t, src, "ymls/common.yml", "services:\n  java-base:\n    image: eclipse-temurin:21\n")
	write(t, src, "ymls/announce.yml", `services:
  announce:
    extends:
      file: ymls/common.yml
      service: java-base
    env_file: [./envs/infra/.env.kafka]
    volumes:
      - ./imports/announce:/opt/announce
`)
	write(t, src, "ymls/usync.yml", "services:\n  user-sync:\n    image: alpine\n    env_file: ./envs/infra/.env.kafka\n")
	write(t, src, "ymls/nested/own.yml", "services:\n  own:\n    image: alpine\n    env_file: ./own.env\n")
	write(t, src, "ymls/nested/own.env", "OWN=1\n")
	write(t, src, "envs/infra/.env.kafka", "KAFKA=1\n")
	write(t, src, "imports/announce/app.properties", "x=1\n")

	p, err := Make(Options{Source: src, Target: filepath.Join(t.TempDir(), "ws")})
	if err != nil {
		t.Fatal(err)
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
	for name, want := range map[string]string{"announce": "KAFKA", "user-sync": "KAFKA", "own": "OWN"} {
		if v, _ := c.Service(name).Env.Get(want); v != "1" {
			t.Errorf("%s's env file: %s=%q", name, want, v)
		}
	}
	if got := strings.Join(c.Service("own").EnvFiles, ","); got != "./ymls/nested/own.env" {
		t.Errorf("own's env file, from its own folder: %s", got)
	}
	vols, _ := c.Service("announce").Compose["volumes"].([]any)
	if len(vols) != 1 || vols[0].(map[string]any)["source"] != filepath.Join(root, "imports", "announce") {
		t.Errorf("announce's mount, from the project's folder: %v", vols)
	}
	if c.Service("announce").Group != "announce" || c.Service("db").Group != "core" {
		t.Errorf("groups by file: %s %s", c.Service("announce").Group, c.Service("db").Group)
	}
}

// A copy has no .git: a build context in a checkout is built from the checkout, where a branch
// of it can be picked.
func TestImportBuildFromCheckout(t *testing.T) {
	needCompose(t)
	src := t.TempDir()
	write(t, src, "docker-compose.yml", "services:\n  api:\n    build: ./api\n")
	write(t, src, "api/Dockerfile", "FROM alpine\n")
	if err := os.Mkdir(filepath.Join(src, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := Make(Options{Source: src, Target: filepath.Join(t.TempDir(), "ws")})
	if err != nil {
		t.Fatal(err)
	}
	want := "  api:\n    build:\n      repo: " + filepath.ToSlash(src) + "\n      context: api\n"
	if !strings.Contains(p.YAML, want) {
		t.Errorf("rihtim.yaml lacks %q:\n%s", want, p.YAML)
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	b := c.Service("api").Build
	if b == nil || b.Repo == "" || c.Repos[b.Repo].Dir != src || b.Context != "api" || b.Ref != "." {
		t.Errorf("api's build: %+v %+v", b, c.Repos)
	}
}

// An older workspace (rihtim.yaml defining the services itself) imported again in place: rihtim.yaml
// names the compose files, and keeps its project name, its services off and its builds' checkouts.
func TestMigrateOlderWorkspace(t *testing.T) {
	needCompose(t)
	root := t.TempDir()
	write(t, root, "docker-compose.yml", "services:\n  api:\n    build: ./api\n  db:\n    image: postgres:16\n  web:\n    image: nginx\n")
	write(t, root, "ymls/extra.yml", "services:\n  extra:\n    image: alpine\n")
	write(t, root, "api/Dockerfile", "FROM alpine\n")
	write(t, root, "checkout/api/Dockerfile", "FROM alpine\n")
	if err := os.Mkdir(filepath.Join(root, "checkout", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `project: old-name
repos:
  backend:
    dir: ./checkout
    ref: develop
services:
  api:
    build:
      repo: backend
      context: api
      dockerfile: Dockerfile
  db:
    image: postgres:16
  web:
    image: nginx
    enabled: false
  extra:
    image: alpine
    enabled: false
  gone:
    image: alpine
    enabled: false
`
	write(t, root, "rihtim.yaml", old)

	d, err := Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	if d.Previous == nil || d.Previous.Project != "old-name" {
		t.Fatalf("the older rihtim.yaml: %+v", d.Previous)
	}
	p, err := Make(Options{Source: root, InPlace: true, Overwrite: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "old-name" {
		t.Errorf("the project name is kept: %s", p.Name)
	}
	if got := strings.Join(p.Files, " "); got != "docker-compose.yml ymls/extra.yml" {
		t.Errorf("the files with the older workspace's services: %s", got)
	}
	for _, want := range []string{"  extra:\n    enabled: false\n", "  web:\n    enabled: false\n",
		"  api:\n    build:\n      repo: ./checkout\n      context: api\n      ref: develop\n"} {
		if !strings.Contains(p.YAML, want) {
			t.Errorf("rihtim.yaml lacks %q:\n%s", want, p.YAML)
		}
	}
	if strings.Contains(p.YAML, "gone") {
		t.Errorf("a service the compose files do not have is left out:\n%s", p.YAML)
	}
	if p.Fresh {
		t.Error("a workspace imported again keeps its data")
	}
	if _, err := Apply(p); err != nil {
		t.Fatal(err)
	}
	if st, _ := state.NewStore(root).Load(); st.Fresh {
		t.Error("a workspace imported again is not marked fresh")
	}
	if data, _ := os.ReadFile(filepath.Join(root, "rihtim.yaml.bak")); string(data) != old {
		t.Errorf("the older rihtim.yaml is kept as rihtim.yaml.bak: %q", data)
	}
	c, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsCompose() || c.Project != "old-name" {
		t.Errorf("a compose workspace now: %v %s", c.IsCompose(), c.Project)
	}
	if b := c.Service("api").Build; b == nil || b.Ref != "develop" || c.Repos[b.Repo].Dir != filepath.Join(root, "checkout") {
		t.Errorf("api builds from the checkout at develop: %+v %+v", b, c.Repos)
	}
	if d, _ := Detect(root); d.Previous != nil {
		t.Errorf("nothing left to migrate: %+v", d.Previous)
	}
}

// Links are copied as what they point to (a file, a folder), as a OneDrive file is (Windows): the
// copy has what the project's containers mount. One that points nowhere is named.
func TestImportCopiesLinks(t *testing.T) {
	needCompose(t)
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	src := t.TempDir()
	shared := t.TempDir()
	write(t, src, "docker-compose.yml", "name: links\nservices:\n  app:\n    image: alpine\n    volumes:\n      - ./conf/app.conf:/app.conf\n      - ./initdb:/initdb\n")
	write(t, shared, "app.conf", "port=1")
	write(t, shared, "initdb/01.sql", "select 1;")
	os.MkdirAll(filepath.Join(src, "conf"), 0o755)
	for link, to := range map[string]string{
		"conf/app.conf": filepath.Join(shared, "app.conf"),
		"initdb":        filepath.Join(shared, "initdb"),
		"loop":          src,
		"gone":          filepath.Join(shared, "none"),
	} {
		if err := os.Symlink(to, filepath.Join(src, link)); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(t.TempDir(), "ws")
	p, err := Make(Options{Source: src, Target: target})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "gone") {
		t.Errorf("the link to nowhere is not named: %v", p.Warnings)
	}
	if _, err := Apply(p); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"conf/app.conf": "port=1", "initdb/01.sql": "select 1;"} {
		got, err := os.ReadFile(filepath.Join(target, rel))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", rel, got, err)
		}
		if fi, err := os.Lstat(filepath.Join(target, rel)); err == nil && !fi.Mode().IsRegular() {
			t.Errorf("%s is not a file of the copy: %v", rel, fi.Mode())
		}
	}
	// The folder linked into itself: walked once, not forever.
	if _, err := os.Stat(filepath.Join(target, "loop", "loop")); err == nil {
		t.Error("a folder linked into itself is copied into itself")
	}
}
