package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/audit"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/snapshot"
	"github.com/chtcngz/rihtim/internal/stack"
)

// snapshotApp is the app with a workspace of its own open, its settings folder in a temporary one.
func snapshotApp(t *testing.T, project string) (*App, string) {
	t.Helper()
	home, root := t.TempDir(), t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "LocalAppData", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	writeIn(t, root, "compose.yaml", "services:\n  db:\n    image: "+snapshot.HelperImage+"\n    command: [sleep, '600']\n    init: true\n    volumes: [data:/data]\nvolumes:\n  data:\n")
	writeIn(t, root, "rihtim.yaml", "project: "+project+"\ncompose:\n  files: [compose.yaml]\n")
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{ctx: ctx, stack: s, tasks: map[string]*task{}, contexts: docker.NewContextManager(filepath.Join(home, "contexts.json")),
		audit: audit.NewLogger(filepath.Join(home, "audit.jsonl"))}
	// A task still writes to the activity log once it is over: not into a folder being deleted.
	t.Cleanup(func() { cancel(); a.working.Wait() })
	return a, s.Root
}

func writeIn(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func idle(ctx context.Context, _ *eventWriter) error { <-ctx.Done(); return ctx.Err() }

// While a snapshot holds the app nothing else starts or changes, and while something else runs no
// snapshot does.
func TestSnapshotHoldsTheApp(t *testing.T) {
	a, root := snapshotApp(t, "held")
	id, err := a.startSnapshot(titleRestore, holdsRestore, idle)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.startTask("Start db", "db", false, idle); err == nil {
		t.Error("a task started beside a restore")
	}
	if _, err := a.beginChange(); err == nil {
		t.Error("something was changed beside a restore")
	}
	if a.SaveConfig("project: other\n", "", root) == nil || a.SetRef("db", "main") == nil {
		t.Error("the settings were changed beside a restore")
	}
	if a.open(root) == nil {
		t.Error("a workspace was opened beside a restore")
	}
	if _, err := a.startSnapshot(titleCopy, "", idle); err == nil {
		t.Error("two at a time")
	}
	a.CancelTask(id)
	if e, _ := finish(t, a, id); e != "cancelled" {
		t.Fatal(e)
	}

	other, err := a.startTask("Start db", "db", false, idle)
	if err != nil {
		t.Fatal("still held:", err)
	}
	if _, err = a.startSnapshot(titleTake, holdsTake, idle); err == nil || !strings.Contains(err.Error(), "Start db") {
		t.Error("a snapshot started beside a task:", err)
	}
	a.CancelTask(other)
	finish(t, a, other)
	done, err := a.beginChange()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.startSnapshot(titleTake, holdsTake, idle); err == nil {
		t.Error("a snapshot started beside a change")
	}
	done()
	if id, err = a.startSnapshot(titleTake, holdsTake, idle); err != nil {
		t.Fatal(err)
	}
	a.CancelTask(id)
	finish(t, a, id)
}

// The app does not quit under a restore: the window comes up to say why, and quits once all is back.
func TestQuitWaitsForASnapshot(t *testing.T) {
	quits, wakes := make(chan bool, 9), make(chan bool, 9)
	oldQuit, oldWake := quitApp, wakeWindow
	quitApp = func(context.Context) { quits <- true }
	wakeWindow = func(*App) { wakes <- true }
	t.Cleanup(func() { quitApp, wakeWindow = oldQuit, oldWake })
	wait := func(c chan bool, what string) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Fatal("no", what)
		}
	}
	a, _ := snapshotApp(t, "quits")
	if a.beforeClose(a.ctx) {
		t.Fatal("nothing runs, and it stays")
	}
	undone, began, back := false, make(chan bool), make(chan bool)
	id, err := a.startSnapshot(titleRestore, holdsRestore, func(ctx context.Context, _ *eventWriter) error {
		close(began)
		<-ctx.Done()
		<-back
		undone = true
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	a.tray.quitting.Store(true) // Quit in the tray's menu
	if !a.beforeClose(a.ctx) || a.quitRequested() {
		t.Fatal("it quits under a restore")
	}
	wait(wakes, "window")
	<-began
	a.StopSnapshotAndQuit()
	select {
	case <-quits:
		t.Fatal("it quit before the data was back")
	case <-time.After(100 * time.Millisecond):
	}
	close(back)
	wait(quits, "quit")
	finish(t, a, id)
	if !undone || a.beforeClose(a.ctx) {
		t.Error("it does not quit after the restore")
	}

	// A restore left halfway keeps the window, to tell.
	began = make(chan bool)
	id, err = a.startSnapshot(titleRestore, holdsRestore, func(ctx context.Context, _ *eventWriter) error {
		close(began)
		<-ctx.Done()
		return errors.Join(ctx.Err(), &snapshot.PendingError{})
	})
	if err != nil {
		t.Fatal(err)
	}
	<-began
	a.StopSnapshotAndQuit()
	finish(t, a, id)
	// A recovery is not cancelled: the app quits at its end.
	end := make(chan bool)
	if id, err = a.startSnapshot(titleRecover, holdsRecover, func(ctx context.Context, _ *eventWriter) error {
		<-end
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	a.StopSnapshotAndQuit()
	select {
	case <-quits:
		t.Error("it quit with a restore left halfway, or under a recovery")
	case <-time.After(100 * time.Millisecond):
	}
	close(end)
	wait(quits, "quit after the recovery")
	if e, _ := finish(t, a, id); e != "" {
		t.Error("the recovery was cancelled:", e)
	}
}

// ran is a call that starts a task, waited for.
func ran(t *testing.T, a *App) func(id string, err error) string {
	return func(id string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		e, out := finish(t, a, id)
		if e != "" {
			t.Fatal(e, out)
		}
		return out
	}
}

func TestSnapshotOfSettings(t *testing.T) {
	a, root := snapshotApp(t, "settings")
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(root, name))
		return string(data)
	}
	if _, err := a.Snapshots("/another"); err == nil {
		t.Error("the snapshots of a workspace that is not open")
	}
	ran(t, a)(a.TakeSnapshot(root, " first ", false))
	v, err := a.Snapshots(root)
	if err != nil || len(v.List) != 1 || v.List[0].Note != "first" || v.Interrupted != nil || v.Task != "" {
		t.Fatal(v, err)
	}
	id, was := v.List[0].ID, read("compose.yaml")
	if _, err = a.RestoreSnapshot(root, id, "setting"); err == nil {
		t.Error("restored without the project's name")
	}
	// Broken settings are what a restore can mend.
	writeIn(t, root, "compose.yaml", "services: [")
	out := ran(t, a)(a.RestoreSnapshot(root, id, "settings"))
	if read("compose.yaml") != was || !strings.Contains(out, "Restored") {
		t.Error("not restored:", out)
	}
	if v, _ = a.Snapshots(root); len(v.List) != 2 || !v.List[0].Safety {
		t.Error("no safety snapshot:", v.List)
	}
	if _, err = a.CopySnapshot(root, id, "Settings"); err == nil {
		t.Error("a copy with the same project name")
	}
	ran(t, a)(a.CopySnapshot(root, id, "other"))
	if v, _ = a.Snapshots(root); v.Made == "" || filepath.Base(v.Made) != "other" {
		t.Error("the copy is not told:", v.Made)
	}
	if s, err := stack.Open(v.Made); err != nil {
		t.Error(err)
	} else if c, _, err := s.Load(); err != nil || c.Project != "other" {
		t.Error("the copy does not load as its own project:", err)
	}
	if plan, err := a.PlanDeleteWorkspace(root); err != nil || plan.Snapshots != 2 || plan.DatabaseBackups != 0 {
		t.Error("deleting the workspace does not tell of its snapshots:", plan.Snapshots, err)
	}
	if err = a.DeleteSnapshot(root, id); err != nil || logged(a) != "delete snapshot:"+id[:min(12, len(id))]+" ok" {
		t.Error(err, logged(a))
	}

	// A restore interrupted before now: told, the stack does not start, and it is brought back.
	store, err := snapshot.For(root)
	if err != nil {
		t.Fatal(err)
	}
	safety := v.List[0].ID
	journal := fmt.Sprintf(`{"Started":"2026-12-23T10:00:00Z","Root":%q,"Project":"settings","Target":%q,"Safety":%q}`, root, safety, safety)
	if err = os.WriteFile(filepath.Join(store.Base, "restore.json"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, _ = a.Snapshots(root); v.Interrupted == nil || !interrupted(root) {
		t.Error("the interrupted restore is not told")
	}
	var pending *snapshot.PendingError
	if err = a.stack.Up(t.Context(), &strings.Builder{}); !errors.As(err, &pending) {
		t.Error("the stack starts on data half restored:", err)
	}
	if err = a.stack.Reset(t.Context(), &strings.Builder{}); !errors.As(err, &pending) {
		t.Error("the volumes are deleted under an interrupted restore:", err)
	}
	if _, err = a.TakeSnapshot(root, "", false); !errors.As(err, &pending) {
		t.Error("a snapshot of data half restored:", err)
	}
	ran(t, a)(a.RecoverRestore(root, false))
	if interrupted(root) {
		t.Error("still interrupted")
	}
	if _, err = a.RecoverRestore(root, false); err == nil {
		t.Error("recovered twice")
	}
}

// A running stack is stopped for a snapshot and runs again after it; a restore leaves it stopped, with
// the snapshot's data.
func TestE2ESnapshotOfAStack(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil || exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	project := fmt.Sprintf("rihtim-shot-%d", time.Now().UnixNano())
	a, root := snapshotApp(t, project)
	a.startPulls(a.ctx)
	do := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v: %s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	compose := func(args ...string) string {
		return do(append([]string{"compose", "-p", project, "-f", filepath.Join(root, "compose.yaml")}, args...)...)
	}
	t.Cleanup(func() { compose("down", "-v", "--remove-orphans") })
	compose("up", "-d")
	compose("exec", "-T", "db", "sh", "-c", "echo before > /data/x")

	out := ran(t, a)(a.TakeSnapshot(root, "", true))
	if !strings.Contains(out, "Stopped: db") || !strings.Contains(out, "Starting again: db") {
		t.Error(out)
	}
	compose("exec", "-T", "db", "sh", "-c", "echo after > /data/x") // it runs
	v, err := a.Snapshots(root)
	if err != nil || len(v.List) != 1 || len(v.List[0].Volumes) != 1 {
		t.Fatal(v, err)
	}

	// Another's container on the volume: refused, and the stack runs again.
	other := do("run", "-d", "--rm", "-v", project+"_data:/d", snapshot.HelperImage, "sleep", "300")
	id, err := a.RestoreSnapshot(root, v.List[0].ID, project)
	if err != nil {
		t.Fatal(err)
	}
	if e, out := finish(t, a, id); e == "" || !strings.Contains(out, "as it was") {
		t.Error("restored under another container:", e, out)
	}
	do("rm", "-f", other)
	if got := compose("exec", "-T", "db", "cat", "/data/x"); got != "after" {
		t.Error("the data is not as it was:", got)
	}

	ran(t, a)(a.RestoreSnapshot(root, v.List[0].ID, project))
	if ids := do("ps", "-aq", "--filter", "label=com.docker.compose.project="+project); ids != "" {
		t.Error("containers are left:", ids)
	}
	compose("up", "-d")
	if got := compose("exec", "-T", "db", "cat", "/data/x"); got != "before" {
		t.Error("the data is not the snapshot's:", got)
	}
}

// A running database is backed up while it, and all else, goes on; one of another project is refused.
func TestE2EDatabaseBackup(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil || exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	const image = "redis:7-alpine"
	if out, err := exec.Command("docker", "pull", "-q", image).CombinedOutput(); err != nil && exec.Command("docker", "image", "inspect", image).Run() != nil {
		t.Skipf("no %s: %s", image, out)
	}
	project := fmt.Sprintf("rihtim-dbb-%d", time.Now().UnixNano())
	a, root := snapshotApp(t, project)
	var err error
	if a.explorers, err = explorer.NewManager(a.explorerEngine); err != nil {
		t.Fatal(err)
	}
	writeIn(t, root, "compose.yaml", "services:\n  cache:\n    image: "+image+"\n    command: [redis-server, --requirepass, hush]\n  app:\n    image: "+snapshot.HelperImage+"\n    command: [sleep, '600']\n    init: true\n")
	do := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v: %s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	compose := func(args ...string) string {
		return do(append([]string{"compose", "-p", project, "-f", filepath.Join(root, "compose.yaml")}, args...)...)
	}
	t.Cleanup(func() { compose("down", "-v", "--remove-orphans") })
	compose("up", "-d")
	compose("exec", "-T", "-e", "REDISCLI_AUTH=hush", "cache", "redis-cli", "SET", "a", "b")
	since := do("inspect", "-f", "{{.State.StartedAt}}", project+"-cache-1", project+"-app-1")

	v, err := a.Snapshots(root)
	if err != nil || len(v.Databases) != 1 || v.Databases[0].Service != "cache" || v.Databases[0].Kind != "redis" {
		t.Fatalf("%+v %v", v.Databases, err)
	}
	out := ran(t, a)(a.BackUpDatabase(root, v.Databases[0].ID))
	if !strings.Contains(out, "Backing up cache") || !strings.Contains(out, "Saved and checked") || strings.Contains(out, "hush") {
		t.Error(out)
	}
	if now := do("inspect", "-f", "{{.State.StartedAt}}", project+"-cache-1", project+"-app-1"); now != since {
		t.Error("something was restarted:", since, now)
	}
	if v, err = a.Snapshots(root); err != nil || len(v.Backups) != 1 || v.Backups[0].Broken || len(v.List) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	if plan, err := a.PlanDeleteWorkspace(root); err != nil || plan.DatabaseBackups != 1 {
		t.Error("deleting the workspace does not tell of it:", plan.DatabaseBackups, err)
	}
	if err = a.DeleteDatabaseBackup(root, v.Backups[0].ID); err != nil {
		t.Error(err)
	}
	if v, _ = a.Snapshots(root); len(v.Backups) != 0 {
		t.Error("not deleted")
	}

	other := do("run", "-d", "--rm", image)
	defer do("stop", "-t", "1", other)
	id, err := a.BackUpDatabase(root, other)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := finish(t, a, id); e == "" {
		t.Error("another project's Redis was backed up")
	}
}
