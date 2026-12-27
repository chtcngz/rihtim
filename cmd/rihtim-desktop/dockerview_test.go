package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/guardrails"
	"github.com/chtcngz/rihtim/internal/stack"
)

// Docker's own view leaves the workspace without stopping what is under way, is remembered for the next
// start, and gives way to a workspace opened again.
func TestCloseWorkspace(t *testing.T) {
	a, root := snapshotApp(t, "dockerview")
	stopped := false
	a.tasks["1"] = &task{Running: true, cancel: context.CancelFunc(func() { stopped = true })}

	info, err := a.CloseWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.current(); err == nil || info.Root != "" {
		t.Errorf("a workspace is still open: %q", info.Root)
	}
	if stopped {
		t.Error("a task of the workspace was stopped")
	}
	var saved Settings
	data, err := os.ReadFile(settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIHTIM_HOME", root)
	if got := (&App{settings: saved}).initialWorkspace(); got != "" {
		t.Errorf("the next start opens %s, want Docker's own view", got)
	}

	if err := a.open(root); err != nil {
		t.Fatal(err)
	}
	if got := (&App{settings: a.settings}).initialWorkspace(); got != root {
		t.Errorf("the next start opens %q, want %s", got, root)
	}
}

func TestCloseWorkspaceWaitsForSnapshot(t *testing.T) {
	a, _ := snapshotApp(t, "dockerviewheld")
	a.snaps.holds = "a snapshot is being taken"
	if _, err := a.CloseWorkspace(); err == nil {
		t.Error("the workspace was left while a snapshot holds it")
	}
	if _, err := a.current(); err != nil || a.dockerView() {
		t.Error("the workspace should still be open")
	}
}

// away is the app in Docker's own view with the workspace left, and the notices it gives.
func away(t *testing.T) (*watcher, string, *[]map[string]string) {
	t.Helper()
	a, root := snapshotApp(t, "dockerviewwatch")
	a.ctx = context.WithValue(a.ctx, "events", true) //nolint:staticcheck // Wails' own key
	a.guardrails = guardrails.NewManager(filepath.Join(t.TempDir(), "guardrails.json"), a.contexts, nil)
	notices := &[]map[string]string{}
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	eventsEmit = func(_ context.Context, name string, data ...any) {
		if name == "notice" {
			*notices = append(*notices, data[0].(map[string]string))
		}
	}
	if _, err := a.CloseWorkspace(); err != nil {
		t.Fatal(err)
	}
	if s, left := a.watched(); s == nil || s.Root != root || !left {
		t.Fatal("the workspace left is not watched")
	}
	return newWatcher(a), root, notices
}

func services(where string, exit int) []stack.ServiceStatus {
	return []stack.ServiceStatus{{Name: "db", Label: "db", Enabled: true, Where: where, Container: &stack.Container{ID: "c1", ExitCode: exit}}}
}

func TestAwayTellsOnlyWhatWentDown(t *testing.T) {
	for name, c := range map[string]struct {
		now     string
		stopped bool // by the developer, in Docker's view
		want    int
	}{
		"it crashed":                    {stack.WhereDown, false, 1},
		"stopped by hand, exits with 1": {stack.WhereDown, true, 0},
		"stopped by a signal":           {stack.WhereStopped, false, 0},
		"runs on the developer's side":  {stack.WhereHost, false, 0},
		"its job is over":               {stack.WhereDone, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w, root, notices := away(t)
			w.seen(root, services(stack.WhereDocker, 0), true)
			if c.stopped {
				w.app.guardrails.MarkUserAction("c1")
			}
			w.seen(root, services(c.now, 1), true)
			w.seen(root, services(c.now, 1), true)
			if len(*notices) != c.want {
				t.Fatalf("notices: %v", *notices)
			}
			if want := workspaceName(root) + ": db stopped"; c.want == 1 && (*notices)[0]["title"] != want {
				t.Errorf("title %q, want %q", (*notices)[0]["title"], want)
			}
		})
	}
}

// Docker restarted under the workspace left: told once, and nothing is started in it.
func TestAwayDockerRestart(t *testing.T) {
	w, root, notices := away(t)
	w.beforeOutage = map[string]stack.ServiceStatus{"db": services(stack.WhereDocker, 0)[0]}
	w.last = w.beforeOutage
	w.seen(root, services(stack.WhereDown, 255), true)
	w.seen(root, services(stack.WhereDown, 255), true)
	if len(*notices) != 1 || (*notices)[0]["body"] != "Not running now: db" {
		t.Errorf("notices: %v", *notices)
	}
	if len(w.app.tasks) != 0 {
		t.Error("a task was started")
	}
}

// A workspace taken off the list, or another one opened, ends the watch of the one left.
func TestWatcherForgetsLeftWorkspace(t *testing.T) {
	w, root, _ := away(t)
	w.of, w.failed = root, 3
	w.last = map[string]stack.ServiceStatus{"db": {Name: "db"}}
	w.beforeOutage = w.last
	if err := w.app.RemoveWorkspace(root); err != nil {
		t.Fatal(err)
	}
	w.tick()
	if w.of != "" || w.last != nil || w.beforeOutage != nil || w.failed != 0 {
		t.Errorf("the watcher still remembers the workspace: %+v", w)
	}
	if w.app.settings.Workspace != "" {
		t.Error("the next start would watch it again")
	}
	if err := w.app.open(root); err != nil {
		t.Fatal(err)
	}
	if _, left := w.app.watched(); left {
		t.Error("the open workspace is taken for one that was left")
	}
}

// Without a docker command a compose project cannot be read: the window is told of both, so that it
// offers to bring Docker and looks again by itself.
func TestWorkspaceWithoutDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	a, root := snapshotApp(t, "nodocker")
	for name, text := range map[string]string{
		"docker-compose.yml": "services:\n  web:\n    image: nginx\n",
		"rihtim.yaml":        "project: nodocker\ncompose:\n  dir: " + filepath.ToSlash(root) + "\n  files: [docker-compose.yml]\nservices:\n  web: {route: /, port: 80}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if info := a.Workspace(); info.Error == "" || info.DockerError == "" {
		t.Errorf("error %q, of Docker %q", info.Error, info.DockerError)
	}
}
