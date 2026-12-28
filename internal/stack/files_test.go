package stack

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func sample(t *testing.T) *Stack {
	t.Helper()
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed: a compose workspace is read by it")
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../config/testdata/compose-sample")); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(root, ".rihtim"))
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestServiceFiles(t *testing.T) {
	s := sample(t)
	pg, err := s.Files("postgis")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	var initSQL string
	for _, m := range pg.Mounts {
		kinds = append(kinds, m.Kind+" "+m.Source+" "+m.Target)
		for _, f := range m.Files {
			if f.Name == "01-init.sql" && f.Text {
				initSQL = f.Path
			}
		}
	}
	if got := strings.Join(kinds, "|"); got != "compose ./docker-compose.yml |env ./envs/infra/.env.postgis |dir ./imports/initdb /docker-entrypoint-initdb.d" {
		t.Errorf("postgis mounts: %s", got)
	}
	if len(pg.Volumes) != 1 || !strings.HasPrefix(pg.Volumes[0], "pgdata: ") {
		t.Errorf("named volumes: %v", pg.Volumes)
	}
	if initSQL == "" {
		t.Fatal("01-init.sql is a text file of postgis")
	}
	if err := s.WriteFile(initSQL, "select 1;\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ReadFile(initSQL); got != "select 1;\n" {
		t.Errorf("written: %q", got)
	}
	compose := filepath.Join(s.Root, "docker-compose.yml")
	before, _ := os.ReadFile(compose)
	if err := s.WriteFile(compose, "x"); err == nil {
		t.Error("a compose file docker compose cannot read must not be written")
	}
	if after, _ := os.ReadFile(compose); string(after) != string(before) {
		t.Error("the compose file was left broken")
	}
	if err := s.WriteFile(compose, strings.Replace(string(before), "image: redis:7", "image: redis:7.4", 1)); err != nil {
		t.Fatal(err)
	}
	if c, _, err := s.Load(); err != nil || c.Service("redis").Image != "redis:7.4" {
		t.Errorf("the compose file's change is the workspace's: %v", err)
	}
	if err := s.WriteFile(filepath.Join(s.Root, ".env"), "x"); err == nil {
		t.Error("a file of no service must not be written")
	}
	if err := s.WriteFile(filepath.Join(s.Root, "imports", "initdb", "..", "..", "ymls", "train.yml"), "x"); err == nil {
		t.Error("a path out of the mounted folder must not be written")
	}

	// A mount that leads out of the workspace (to the original project) is shown, not written.
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "app.conf"), []byte("a = 1\n"), 0o644)
	if err := s.CreateFileCheck(outside); err != nil {
		t.Fatal(err)
	}
	files, _ := s.Files("redis")
	var out File
	for _, m := range files.Mounts {
		for _, f := range m.Files {
			if f.Name == "app.conf" {
				out = f
			}
		}
	}
	if !out.Outside {
		t.Fatalf("app.conf is out of the workspace: %+v", files.Mounts)
	}
	if got, err := s.ReadFile(out.Path); err != nil || got != "a = 1\n" {
		t.Errorf("read: %q %v", got, err)
	}
	if err := s.WriteFile(out.Path, "a = 2\n"); err == nil {
		t.Error("a file out of the workspace must not be written")
	}

	gw, err := s.Files("traefik")
	if err != nil {
		t.Fatal(err)
	}
	kinds = nil
	for _, m := range gw.Mounts {
		kinds = append(kinds, m.Kind+" "+m.Source)
	}
	if got := strings.Join(kinds, "|"); !strings.HasPrefix(got, "compose ./docker-compose.yml|static ./imports/traefik/traefik.yml|dir ./imports/traefik/dynamic|dir ./imports/traefik/certs|generated ") {
		t.Errorf("gateway files: %s", got)
	}
	dyn := filepath.Join(s.Root, "imports", "traefik", "dynamic", "middlewares.yml")
	if err := s.WriteFile(dyn, "http: [\n"); err == nil {
		t.Error("broken YAML must not be saved")
	}
}

func TestServiceYAML(t *testing.T) {
	s := sample(t)
	y, err := s.YAML("api")
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Sections) != 2 {
		t.Fatalf("api: %+v", y)
	}
	cf, rf := y.Sections[0], y.Sections[1]
	if cf.ID != "compose" || cf.File != "ymls/app.yml" || cf.Path != "services.api" || !strings.HasPrefix(cf.Text, "api:\n") || cf.Missing {
		t.Errorf("api's compose entry: %+v", cf)
	}
	if rf.ID != "rihtim" || rf.File != "rihtim.yaml" || !rf.Missing || rf.Text != "api:\n" {
		t.Errorf("api's rihtim.yaml entry: %+v", rf)
	}
	if !strings.Contains(y.Compose, "api:") || !strings.Contains(y.Compose, "image: traefik/whoami") || !strings.Contains(y.Compose, "host.docker.internal") {
		t.Errorf("what docker compose runs: %s", y.Compose)
	}
	// The entries alone, for the screen that does not wait for docker compose.
	only, err := s.Entries("api")
	if err != nil || only.Compose != "" || !slices.Equal(only.Sections, y.Sections) {
		t.Errorf("the entries alone: %v %+v", err, only)
	}
	if _, err := s.Entries("nothing-such"); err == nil {
		t.Error("the entries of no service")
	}
	if err := s.SaveYAML("api", "rihtim", "api:\n  local_port: 9081\n  switch: true\n", false); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil || c.Service("api").LocalPort != 9081 || !c.Service("api").Switch {
		t.Fatalf("saved: %v", err)
	}
	if err := s.SaveYAML("api", "rihtim", "api:\n  image: nope\n", false); err == nil {
		t.Error("rihtim.yaml says nothing of the image: the compose file does")
	}
	changed := strings.Replace(cf.Text, "sample-api", "renamed-api", 1)
	if err := s.SaveYAML("api", "compose", changed, false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(s.Root, "ymls", "app.yml")); !strings.Contains(string(data), "renamed-api") || !strings.Contains(string(data), "  web:\n") {
		t.Errorf("ymls/app.yml:\n%s", data)
	}
	before, _ := os.ReadFile(filepath.Join(s.Root, "ymls", "app.yml"))
	if err := s.SaveYAML("api", "compose", "api:\n  depends_on: [nothing-such]\n", false); err == nil {
		t.Error("an entry docker compose does not take must not be saved")
	}
	if after, _ := os.ReadFile(filepath.Join(s.Root, "ymls", "app.yml")); string(after) != string(before) {
		t.Error("the compose file was left changed")
	}
	g, err := s.YAML("traefik")
	if err != nil || len(g.Sections) != 2 || g.Sections[0].File != "docker-compose.yml" || g.Sections[1].Path != "gateway" || !strings.Contains(g.Compose, "--configFile=/rihtim/static/traefik.yml") {
		t.Errorf("gateway: %v %+v", err, g)
	}
}

func TestCreateFile(t *testing.T) {
	s := sample(t)
	p, err := s.CreateFile("postgis", NewFile{Kind: "dir", Dir: "./imports/initdb", Path: "more/02-more.sql"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil || !strings.HasSuffix(filepath.ToSlash(p), "imports/initdb/more/02-more.sql") {
		t.Errorf("made %s: %v", p, err)
	}
	if _, err := s.CreateFile("postgis", NewFile{Kind: "dir", Dir: "./imports/initdb", Path: "../escape.sql"}); err == nil {
		t.Error("a path out of the folder must fail")
	}
	if _, err := s.CreateFile("postgis", NewFile{Kind: "dir", Dir: "./imports/initdb", Path: "01-init.sql"}); err == nil {
		t.Error("a file there already must not be made again")
	}

	p, err = s.CreateFile("jasper-init", NewFile{Kind: "mount", Path: "imports/jasper/extra.properties", Target: "/extra.properties", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := s.Files("jasper-init")
	found := false
	for _, m := range files.Mounts {
		found = found || (m.Target == "/extra.properties" && m.ReadOnly && samePath(m.Files[0].Path, p))
	}
	if !found {
		t.Errorf("the new file is mounted: %+v", files.Mounts)
	}
	y, _ := s.YAML("jasper-init")
	if text := y.Sections[0].Text; !strings.Contains(text, "\n    - ./imports/jasper/extra.properties:/extra.properties:ro\n") || !strings.Contains(text, "<<: *infra-env") || !strings.Contains(text, "restart: no") {
		t.Errorf("docker-compose.yml:\n%s", text)
	}
	if _, err := s.CreateFile("jasper-init", NewFile{Kind: "mount", Path: "imports/jasper/other", Target: "/jasper.sh"}); err == nil {
		t.Error("a target mounted already must fail")
	}

	if _, err := s.CreateFile("redis", NewFile{Kind: "env", Path: "envs/infra/.env.redis-extra"}); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if ef := c.Service("redis").EnvFiles; len(ef) != 2 || ef[1] != "./envs/infra/.env.redis-extra" {
		t.Errorf("env files: %v", ef)
	}
	// In an included file, a path is written from that file's project folder.
	if _, err := s.CreateFile("api", NewFile{Kind: "env", Path: "envs/app/.env.extra"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(s.Root, "ymls", "app.yml")); !strings.Contains(string(data), "      - ./envs/app/.env.extra\n") {
		t.Errorf("ymls/app.yml:\n%s", data)
	}
}

// CreateFileCheck mounts dir/app.conf into redis, as a project with ../ paths would.
func (s *Stack) CreateFileCheck(dir string) error {
	file := filepath.Join(s.Root, "docker-compose.yml")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	out, err := config.AppendServiceItem(data, "redis", "volumes", filepath.ToSlash(filepath.Join(dir, "app.conf"))+":/app.conf")
	if err != nil {
		return err
	}
	return os.WriteFile(file, out, 0o644)
}

// A request followed through the sample's TLS route and its chain of middlewares, from the files
// alone (Traefik not asked).
func TestTrace(t *testing.T) {
	s := sample(t)
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	var info TraefikInfo
	traefikFiles(c, state.State{}, &info)
	missingMiddlewares(&info)
	if len(info.Warnings) > 0 {
		t.Errorf("warnings: %v", info.Warnings)
	}
	if len(info.Certificates) != 1 || info.Certificates[0].Names[0] != "localhost" || !info.Certificates[0].Default {
		t.Errorf("certificates: %+v", info.Certificates)
	}
	tr, err := s.Trace(info, "https://localhost:8443/api/train/actuator/health?full=1")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Service != "train-service" || tr.Ended || tr.Path != "/actuator/health?full=1" || tr.Local != "http://localhost:8090/actuator/health?full=1" {
		t.Errorf("trace: %+v", tr)
	}
	if tr, _ = s.Trace(info, "/api/train/swagger-ui/index.html"); !tr.Ended {
		t.Errorf("block-swagger redirects: %+v", tr.Steps)
	}
	if tr, _ = s.Trace(info, "/api/ping"); tr.Service != "api" || tr.Path != "/ping" {
		t.Errorf("the route's own strip: %+v", tr)
	}
	// On 443 (no port), redirect-to-https with port 8443 sends it there.
	if tr, _ = s.Trace(info, "https://localhost/api/train/x"); !tr.Ended || !strings.Contains(tr.Steps[len(tr.Steps)-1].Note, "https://localhost:8443/x") {
		t.Errorf("redirectScheme by port: %+v", tr.Steps)
	}

	// The base of train-service (extends) is one of its files, read and written like the others.
	ts, err := s.Files("train-service")
	if err != nil || ts.Mounts[0].Kind != "compose" || ts.Mounts[0].Source != "./ymls/train.yml" || ts.Mounts[1].Kind != "extends" || ts.Mounts[1].Base != "golge-env" {
		t.Fatalf("train-service's files: %+v %v", ts.Mounts, err)
	}
	if text, err := s.ReadFile(ts.Mounts[1].Files[0].Path); err != nil || !strings.Contains(text, "golge-env:") {
		t.Errorf("read the base: %v", err)
	}

	// A chain's member defined nowhere: Traefik would turn the routers off.
	path := filepath.Join(s.Root, "imports", "traefik", "dynamic", "middlewares.yml")
	data, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(strings.ReplaceAll(string(data), "\r\n", "\n"), "redirect-to-https:\n      redirectScheme", "redirect-elsewhere:\n      redirectScheme", 1)), 0o644)
	info = TraefikInfo{}
	traefikFiles(c, state.State{}, &info)
	missingMiddlewares(&info)
	if len(info.Warnings) != 1 || !strings.Contains(info.Warnings[0], "redirect-to-https@file, which is defined nowhere") {
		t.Errorf("warnings: %v", info.Warnings)
	}
}

// The editor marks the line a check names: every kind of text it checks says which.
func TestCheckTextNamesTheLine(t *testing.T) {
	for _, c := range []struct{ name, text, line string }{
		{"a.json", "{\n  \"a\": 1,\n}\n", "line 3"},
		{"compose.yml", "services:\n  app: x: y\n", "line 2"},
		{".env", "A=1\nnot a pair\n", "line 2"},
	} {
		err := CheckText(c.name, c.text, false)
		if err == nil || !strings.Contains(err.Error(), c.line) {
			t.Errorf("%s: %v, want an error naming %s", c.name, err, c.line)
		}
	}
	if err := CheckText("ok.json", "{\"a\": 1}", false); err != nil {
		t.Errorf("valid json: %v", err)
	}
}
