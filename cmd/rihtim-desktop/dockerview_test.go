package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"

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

// What the services did while no workspace was open is no news, and starts none of them again.
func TestWatcherForgetsLeftWorkspace(t *testing.T) {
	a, _ := snapshotApp(t, "dockerviewwatch")
	w := newWatcher(a)
	w.root, w.failed = "/w", 3
	w.last = map[string]stack.ServiceStatus{"db": {Name: "db"}}
	w.beforeOutage = w.last
	if _, err := a.CloseWorkspace(); err != nil {
		t.Fatal(err)
	}
	w.tick()
	if w.root != "" || w.last != nil || w.beforeOutage != nil || w.failed != 0 {
		t.Errorf("the watcher still remembers the workspace: %+v", w)
	}
}
