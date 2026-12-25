package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestServiceEnvCheckAndSaveRejectInvalidDraft(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"rihtim.yaml": "project: demo\nservices:\n  api:\n    image: alpine\n    env_files: [demo.env]\n",
		"demo.env":    "KEY=original\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{stack: s}
	const draft = "KEY=changed\nINVALID KEY=test\n"
	for _, err := range []error{a.CheckText("demo.env", draft, true), a.SaveEnvFile("demo.env", draft, s.Root)} {
		if err == nil || !strings.Contains(err.Error(), "demo.env") || !strings.Contains(err.Error(), "line 2") {
			t.Fatalf("expected an error on demo.env line 2, got %v", err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "demo.env")); err != nil || string(data) != "KEY=original\n" {
		t.Fatalf("original env changed or unreadable: %q, %v", data, err)
	}
}

func TestRejectStaleWorkspaceSave(t *testing.T) {
	a := &App{stack: &stack.Stack{Root: t.TempDir()}}
	for _, old := range []string{"", t.TempDir()} {
		for _, err := range []error{
			a.SaveServiceYAML("api", "compose", "old", old),
			a.SaveFile("compose.yaml", "old", old),
			a.SaveConfig("old", "", old),
			a.SaveEnvFile(".env", "old", old),
			a.SaveLocalRun("api", stack.LocalRunInput{}, old),
		} {
			if err == nil || !strings.Contains(err.Error(), "workspace changed") {
				t.Fatalf("save from %q: %v", old, err)
			}
		}
	}
}

// A file that is there and cannot be read is no empty one: the editor would save it empty.
func TestReadConfigTellsAFileItCannotRead(t *testing.T) {
	root := t.TempDir()
	yaml := "project: demo\nservices:\n  api:\n    image: alpine\n"
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	if c, err := a.ReadConfig(); err != nil || c.Main != yaml || c.Env != "" {
		t.Fatalf("without .env: %+v, %v", c, err)
	}
	// A folder of that name: there, and not to be read, on every system.
	if err := os.Mkdir(filepath.Join(root, ".env"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c, err := a.ReadConfig(); err == nil {
		t.Errorf(".env cannot be read, and was given as %q", c.Env)
	}
}

// A workspace linked to a project: Configuration shows and saves the project's own .env, and
// rihtim.yaml in Rıhtım's folder; only what changed is written.
func TestConfigOfLinkedWorkspace(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("docker compose is not installed")
	}
	project, root := t.TempDir(), t.TempDir()
	yaml := "project: demo\ncompose:\n  dir: " + filepath.ToSlash(project) + "\n  files: [compose.yaml]\n"
	for path, text := range map[string]string{
		filepath.Join(project, "compose.yaml"): "services:\n  api:\n    image: alpine\n",
		filepath.Join(root, "rihtim.yaml"):     yaml,
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{stack: &stack.Stack{Root: root, Store: state.NewStore(root)}, watcher: newWatcher(nil)}
	if err := a.SaveConfig(yaml+"gateway:\n  port: 8090\n", "", root); err != nil {
		t.Fatal(err)
	}
	if list, _ := os.ReadDir(project); len(list) != 1 {
		t.Errorf("a file was made in a project that has no .env: %v", list)
	}
	if err := a.SaveConfig(yaml, "TAG=1\n", root); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(project, ".env")); string(data) != "TAG=1\n" {
		t.Errorf("the project's .env: %q", data)
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); err == nil {
		t.Error(".env is in Rıhtım's folder")
	}
	if c, err := a.ReadConfig(); err != nil || c.Env != "TAG=1\n" || c.Main != yaml || c.Root != root {
		t.Errorf("read %+v, %v", c, err)
	}
	if dir := a.defaultHostDir(""); dir != project {
		t.Errorf("the terminal opens in %s", dir)
	}
}
