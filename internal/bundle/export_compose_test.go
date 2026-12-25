package bundle

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

// The exported folder is a compose project of its own: docker compose reads it where it is moved
// to, and nothing in it names the workspace it came from.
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

	c, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	st := state.State{Enabled: map[string]bool{"mail": false}}
	dest := filepath.Join(t.TempDir(), "out")
	warnings, err := ExportCompose(c, st, dest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "mail") {
		t.Errorf("api runs without mail, which is off, and nobody is told: %q", warnings)
	}
	for _, rel := range []string{"docker-compose.yml", "envs/api.env", "conf/app.json", ComposeFile} {
		if _, err := os.Stat(filepath.Join(dest, rel)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
		t.Error(".git was exported")
	}
	data, err := os.ReadFile(filepath.Join(dest, ComposeFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), root) {
		t.Errorf("the file names the workspace's folder:\n%s", data)
	}
	var doc struct {
		Services map[string]struct {
			DependsOn map[string]any `yaml:"depends_on"`
			Labels    map[string]string
		}
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	api := doc.Services["api"]
	if _, ok := api.DependsOn["db"]; !ok || len(api.DependsOn) != 1 || api.Labels["team"] != "shop" {
		t.Errorf("api: %+v", api)
	}
	if out, err := exec.Command("docker", "compose", "-f", filepath.Join(dest, ComposeFile), "config", "-q").CombinedOutput(); err != nil {
		t.Errorf("docker compose does not read it: %s", out)
	}
	if _, err := ExportCompose(c, st, dest); err == nil {
		t.Error("written over a folder that is not empty")
	}
}
