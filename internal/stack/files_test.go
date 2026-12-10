package stack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

func sample(t *testing.T) *Stack {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../examples/compose-sample")); err != nil {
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
	if got := strings.Join(kinds, "|"); got != "env ./envs/infra/.env.postgis |dir ./imports/initdb /docker-entrypoint-initdb.d" {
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
	if err := s.WriteFile(filepath.Join(s.Root, "docker-compose.yml"), "x"); err == nil {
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

	gw, err := s.Files(Gateway)
	if err != nil {
		t.Fatal(err)
	}
	kinds = nil
	for _, m := range gw.Mounts {
		kinds = append(kinds, m.Kind+" "+m.Source)
	}
	if got := strings.Join(kinds, "|"); !strings.HasPrefix(got, "static ./imports/traefik/traefik.yml|dir ./imports/traefik/dynamic|dir ./imports/traefik/certs|generated ") {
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
	if !strings.HasPrefix(y.Config, "api:\n") || y.Path != "services.api" {
		t.Fatalf("api: %+v", y)
	}
	if !strings.Contains(y.Compose, "api:") || !strings.Contains(y.Compose, "image: traefik/whoami") {
		t.Errorf("generated compose: %s", y.Compose)
	}
	changed := strings.Replace(y.Config, "local_port: 8081", "local_port: 9081", 1)
	if changed == y.Config {
		t.Fatalf("no local_port in %s", y.Config)
	}
	if err := s.SaveYAML("api", changed, false); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil || c.Service("api").LocalPort != 9081 {
		t.Fatalf("saved: %v", err)
	}
	if err := s.SaveYAML("api", "api:\n  port: nope\n", false); err == nil {
		t.Error("an entry that does not load must not be saved")
	}
	g, err := s.YAML(Gateway)
	if err != nil || !strings.HasPrefix(g.Config, "gateway:\n") || !strings.Contains(g.Compose, "traefik") {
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
	if !strings.Contains(y.Config, "- ./imports/jasper/extra.properties:/extra.properties:ro") || !strings.Contains(y.Config, `restart: "no"`) {
		t.Errorf("rihtim.yaml:\n%s", y.Config)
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
}

// CreateFileCheck mounts dir/app.conf into redis, as an import of a project with ../ paths would.
func (s *Stack) CreateFileCheck(dir string) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	out, err := config.AppendItem(data, []string{"services", "redis"}, []string{"compose", "volumes"}, filepath.ToSlash(filepath.Join(dir, "app.conf"))+":/app.conf")
	if err != nil {
		return err
	}
	return os.WriteFile(c.File, out, 0o644)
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
	traefikFiles(c, &info)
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
	if err != nil || ts.Mounts[0].Kind != "extends" || ts.Mounts[0].Base != "golge-env" {
		t.Fatalf("train-service's files: %+v %v", ts.Mounts, err)
	}
	if text, err := s.ReadFile(ts.Mounts[0].Files[0].Path); err != nil || !strings.Contains(text, "golge-env:") {
		t.Errorf("read the base: %v", err)
	}

	// A chain's member defined nowhere: Traefik would turn the routers off.
	path := filepath.Join(s.Root, "imports", "traefik", "dynamic", "middlewares.yml")
	data, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(data), "redirect-to-https:\n      redirectScheme", "redirect-elsewhere:\n      redirectScheme", 1)), 0o644)
	info = TraefikInfo{}
	traefikFiles(c, &info)
	missingMiddlewares(&info)
	if len(info.Warnings) != 1 || !strings.Contains(info.Warnings[0], "redirect-to-https@file, which is defined nowhere") {
		t.Errorf("warnings: %v", info.Warnings)
	}
}
