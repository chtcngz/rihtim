package bundle

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

// The exported folder is the project alone: its files as they are, nothing of Rıhtım's, whatever was
// set there.
func TestExportCompose(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("no docker compose")
	}
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("rihtim.yaml", `project: shop
compose: {files: [docker-compose.yml]}
gateway: {port: 8088, dashboard_port: 8089}
services:
  api: {port: 3000, local_port: 13000, route: /api, switch: true}
`)
	write("docker-compose.yml", `services:
  api:
    image: node:22
    env_file: [envs/api.env]
    volumes: ["./conf:/conf:ro"]
    labels: {team: shop}
    depends_on: [db, mail]
  db:
    image: postgres:16
    volumes: ["data:/var/lib/postgresql/data"]
  mail:
    image: mailpit
volumes: {data: {}}
`)
	write("envs/api.env", "GREETING=hello\n")
	write("conf/app.json", "{}")
	write(".git/HEAD", "x")

	write("rihtim.yaml.bak", "x")
	write("rihtim-bundle.json", "{}")
	port, value := 14000, "rihtim-value"
	if _, err := state.NewStore(root).Update(func(st *state.State) {
		st.Enabled = map[string]bool{"mail": false}
		st.Env = map[string]map[string]string{"api": {"SPRING_APPLICATION_JSON": value}}
		st.Local = map[string]state.Local{"api": {Port: &port, Env: map[string]*string{"A": &value}}}
	}); err != nil {
		t.Fatal(err)
	}

	c, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	if _, err := ExportCompose(c, st, dest); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "p.zip")
	if _, _, err := ExportZip(root, zipPath, "test", ZipOptions{}); err != nil {
		t.Fatal(err)
	}
	zipped := unzip(t, zipPath)
	var folder []string
	if err := filepath.Walk(dest, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			rel, _ := filepath.Rel(dest, p)
			folder = append(folder, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{"conf/app.json", "docker-compose.yml", "envs/api.env"}
	if slices.Sort(folder); !slices.Equal(folder, want) {
		t.Errorf("in the folder: %v", folder)
	}
	if got := slices.Sorted(maps.Keys(zipped)); !slices.Equal(got, want) {
		t.Errorf("in the zip: %v", got)
	}
	for _, rel := range want {
		data, _ := os.ReadFile(filepath.Join(dest, filepath.FromSlash(rel)))
		if strings.Contains(strings.ToLower(string(data)+zipped[rel]), "rihtim") {
			t.Errorf("%s names Rıhtım", rel)
		}
	}
	if RunCommand(c) != "docker compose up -d" {
		t.Errorf("run with %s", RunCommand(c))
	}
	if out, err := exec.Command("docker", "compose", "--project-directory", dest, "config", "-q").CombinedOutput(); err != nil {
		t.Errorf("docker compose does not read it: %s", out)
	}
	if _, err := ExportCompose(c, st, dest); err == nil {
		t.Error("written over a folder that is not empty")
	}
}

func TestRunCommand(t *testing.T) {
	for want, p := range map[string]*config.ComposeProject{
		"docker compose up -d": {},
		`docker compose --env-file a.env -f base.yml -f "my app.yml" up -d`: {Files: []string{"base.yml", "my app.yml"}, EnvFiles: []string{"a.env"}},
		"docker compose -f rihtim-compose.yaml up -d":                       nil,
	} {
		if got := RunCommand(&config.Config{Compose: p}); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
