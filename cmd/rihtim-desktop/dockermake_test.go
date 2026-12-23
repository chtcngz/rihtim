package main

import (
	"context"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestArchiveName(t *testing.T) {
	for in, want := range map[string]string{
		"nginx:1.27":               "nginx-1.27.tar",
		"nexus:8082/team/app:1.0":  "team-app-1.0.tar",
		"team/app":                 "team-app.tar",
		"ghcr.io/a/b@sha256:01":    "a-b-sha256-01.tar",
		"localhost:5000/../../x:1": "x-1.tar",
	} {
		if got := archiveName(in); got != want {
			t.Errorf("archiveName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAuditActionOfDockerTasks(t *testing.T) {
	for title, want := range map[string]string{
		watchTitle:                             "watch",
		"Use the builder multi":                "builder",
		"Stop the builder multi":               "builder",
		"Clear the cache of the builder multi": "builder",
		"Run nginx":                            "run",
		"Push app:1":                           "push",
		"Save app:1":                           "image_save",
		"Load app.tar":                         "image_load",
		"Move Docker's disk image":             "settings_apply",
		"Change Docker's shared folders":       "settings_apply",
	} {
		if got := auditActionFromTask(title); got != want {
			t.Errorf("auditActionFromTask(%q) = %q, want %q", title, got, want)
		}
	}
}

// A container the app did not open as a helper is never removed as one.
func TestCloseToolOnlyItsOwn(t *testing.T) {
	a := &App{}
	if err := a.DockerCloseTool("someone-elses"); err != nil {
		t.Fatal(err)
	}
	if id, err := openTool("mine", nil); id != "mine" || err != nil || !tools.m["mine"] {
		t.Fatalf("not kept: %q %v", id, err)
	}
	delete(tools.m, "mine")
	if _, err := openTool("", context.Canceled); err == nil || len(tools.m) != 0 {
		t.Fatalf("a helper that did not start is kept: %v", tools.m)
	}
}

func TestBadInputStartsNoTask(t *testing.T) {
	a := &App{}
	if _, err := a.DockerBuilderAction("format", "x"); err == nil {
		t.Error("an unknown builder action")
	}
	if _, err := a.DockerPush("not a name"); err == nil {
		t.Error("a push without a name")
	}
	if _, err := a.DockerRun(docker.RunSpec{}); err == nil {
		t.Error("a run without an image")
	}
	if len(a.tasks) != 0 {
		t.Errorf("tasks: %v", a.tasks)
	}
}

// Quitting ends the watch and waits for it; other tasks are left to run.
func TestStopWatch(t *testing.T) {
	a := &App{tasks: map[string]*task{}}
	watch, other := false, false
	w := &task{Service: watchTask, Running: true}
	w.cancel = func() {
		watch = true
		go func() {
			time.Sleep(100 * time.Millisecond)
			a.mu.Lock()
			w.Running = false
			a.mu.Unlock()
		}()
	}
	a.tasks["1"], a.tasks["2"] = &task{Service: "api", Running: true, cancel: func() { other = true }}, w
	a.stopWatch()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !watch || other || w.Running {
		t.Errorf("watch cancelled %v, other cancelled %v, watch runs %v", watch, other, w.Running)
	}
}
