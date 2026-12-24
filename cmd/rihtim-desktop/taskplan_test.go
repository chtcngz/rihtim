package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/stack"
)

// What an operation says it will do stays with its task, also after it ended: a window loaded
// later still draws it.
func TestATaskKeepsItsPlan(t *testing.T) {
	a := stopStartApp(t)
	id, err := a.start("Start the stack", "*", false, func(_ context.Context, _ *stack.Stack, out *eventWriter) error {
		var to stack.Planner = out
		to.Plan(stack.Plan{Project: "shop", Services: []stack.PlanService{{Name: "db"}}})
		to.Plan(stack.Plan{Images: []string{"redis:7"}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := a.waitTask(t, id).Plan
	want := &stack.Plan{Project: "shop", Images: []string{"redis:7"}, Services: []stack.PlanService{{Name: "db"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// The window tells a failure from task:done, so there is no notice of it beside that.
func TestAFailureIsToldOnce(t *testing.T) {
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	var told []string
	eventsEmit = func(_ context.Context, name string, _ ...any) { told = append(told, name) }
	a := stopStartApp(t)
	a.ctx = context.WithValue(context.Background(), "events", true) //nolint:staticcheck // Wails' own key
	a.tellEnd(task{Title: "Start web", Notify: true, Error: "exit status 1"})
	if len(told) != 0 {
		t.Fatalf("a failure: %v", told)
	}
	a.tellEnd(task{Title: "Start web", Notify: true})
	if !reflect.DeepEqual(told, []string{"notice"}) {
		t.Fatalf("a success: %v", told)
	}
}

// "Back up now" shows its own end in the window, so only a scheduled run has a notice there too.
func TestABackupIsToldOnce(t *testing.T) {
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	notices := 0
	eventsEmit = func(_ context.Context, name string, _ ...any) {
		if name == "notice" {
			notices++
		}
	}
	a := stopStartApp(t)
	a.ctx = context.WithValue(context.Background(), "events", true) //nolint:staticcheck // Wails' own key
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a.backups = backup.NewManager(filepath.Join(dir, "backups.json"), nil)
	a.backups.SetHooks(nil, a.tell)
	// Its folder cannot be made, so the run fails.
	job, err := a.backups.Save(backup.BackupJob{Name: "db", Volumes: []string{"pgdata"}, Destination: backup.BackupDestination{Type: "local", LocalDir: filepath.Join(file, "x")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunBackupJobNow(job.ID); err == nil {
		t.Fatal("the run did not fail")
	}
	if notices != 0 {
		t.Fatalf("asked for in the window: %d notices beside the window's own", notices)
	}
	a.tell("backup-1", "Backup failed: db", "no space", false)
	if notices != 1 {
		t.Fatalf("a scheduled run: %d notices, want 1", notices)
	}
}
