package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/guardrails"
	"github.com/chtcngz/rihtim/internal/lab"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestLabRejectsStaleTarget(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("project: dev\nservices:\n  api:\n    image: demo\n    local_port: 8123\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	model, err := a.LabInspect(root)
	if err != nil {
		t.Fatal(err)
	}
	target := LabTarget{Root: root, Revision: model.Revision, Service: "api", Port: 8123}
	if _, err = a.labCheck(target, true); err != nil {
		t.Fatal(err)
	}
	target.Port = 8124
	if _, err = a.labCheck(target, true); err == nil {
		t.Fatal("accepted unconfigured port")
	}
	target.Port = 8123
	if _, err = a.stack.Store.Update(func(s *state.State) { s.Stopped = []string{"api"} }); err != nil {
		t.Fatal(err)
	}
	if _, err = a.labCheck(target, true); err == nil {
		t.Fatal("accepted stale revision")
	}
	a.stack = nil
	if _, err = a.LabInspect(root); err == nil {
		t.Fatal("accepted closed workspace")
	}
}

func TestLabRestoreGuards(t *testing.T) {
	a := &App{labRestoring: true}
	if !a.beforeClose(t.Context()) {
		t.Fatal("closed during restore")
	}
	if _, err := a.SwitchWorkspace("other", true, nil); err == nil {
		t.Fatal("switched during restore")
	}
	if _, err := a.startTask("start", "api", false, nil); err == nil {
		t.Fatal("started conflicting task")
	}
	a.labCapture.Lock()
	defer a.labCapture.Unlock()
	if _, err := a.LabStart(LabTarget{}, lab.Fault{}); err == nil {
		t.Fatal("started proxy during restore")
	}
}

// What changes files, containers or volumes without being a task is refused during a restore too.
func TestLabRestoreRefusesDirectChanges(t *testing.T) {
	a := &App{labRestoring: true}
	calls := map[string]func() error{
		"DockerContainerAction": func() error { return a.DockerContainerAction("start", "x") },
		"DockerRemoveProject":   func() error { _, err := a.DockerRemoveProject("x"); return err },
		"DockerRemoveVolume":    func() error { return a.DockerRemoveVolume("x") },
		"DockerPrune":           func() error { _, err := a.DockerPrune("volumes"); return err },
		"DockerWriteFile":       func() error { return a.DockerWriteFile("x", "/a", "") },
		"DockerRemovePath":      func() error { return a.DockerRemovePath("x", "/a") },
		"SwitchDockerContext":   func() error { _, err := a.SwitchDockerContext("x"); return err },
		"RunAutoPruneNow":       func() error { _, err := a.RunAutoPruneNow(true); return err },
		"RunBackupJobNow":       func() error { _, err := a.RunBackupJobNow("x"); return err },
		"BackupVolumeNow":       func() error { _, err := a.BackupVolumeNow("x", "dir", true); return err },
		"RestoreVolume":         func() error { _, err := a.RestoreVolume("x", "file", false); return err },
		"DeleteWorkspace":       func() error { _, err := a.DeleteWorkspace("x"); return err },
		"SaveEnvFile":           func() error { return a.SaveEnvFile(".env", "", "x") },
		"SaveConfig":            func() error { return a.SaveConfig("", "", "x") },
		"SaveLocalRun":          func() error { return a.SaveLocalRun("x", stack.LocalRunInput{}, "x") },
		"SetRef":                func() error { return a.SetRef("x", "main") },
		"SaveFile":              func() error { return a.SaveFile("x", "", "x") },
		"SaveServiceYAML":       func() error { return a.SaveServiceYAML("x", "rihtim", "", "x") },
		"CreateFile":            func() error { _, err := a.CreateFile("x", stack.NewFile{}); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil || err.Error() != "restore in progress" {
			t.Errorf("%s during a restore: %v", name, err)
		}
	}
}

// A change under way (a volume restored from Backups...) holds the in-place restore off.
func TestLabInPlaceWaitsForDirectChanges(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("project: dev\nservices:\n  api:\n    image: demo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{ctx: t.Context(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	model, err := a.LabInspect(root)
	if err != nil {
		t.Fatal(err)
	}
	done, err := a.beginChange()
	if err != nil {
		t.Fatal(err)
	}
	target := LabTarget{Root: root, Revision: model.Revision}
	if _, err = a.LabInPlace(target, "x", "dev"); err == nil || !strings.Contains(err.Error(), "change under way") {
		t.Fatal("restored during a change", err)
	}
	done()
	if _, err = a.LabInPlace(target, "x", "dev"); err == nil || !strings.Contains(err.Error(), "invalid snapshot ID") {
		t.Fatal("still held off", err)
	}
	if a.restoreBusy() || a.labChanges != 0 {
		t.Fatal("locks left behind")
	}
}

// The schedules go through the same lock as the changes made by hand.
func TestSchedulesHeldOffByRestore(t *testing.T) {
	dir := t.TempDir()
	contexts := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	a := &App{
		backups:    backup.NewManager(filepath.Join(dir, "backups.json"), contexts),
		guardrails: guardrails.NewManager(filepath.Join(dir, "guardrails.json"), contexts, nil),
	}
	a.gateSchedules()
	for name, gate := range map[string]func() (func(), error){"backups": a.backups.Gate, "auto-prune": a.guardrails.Gate} {
		done, err := gate()
		if err != nil || a.labChanges != 1 {
			t.Errorf("%s does not hold the restore off: %d, %v", name, a.labChanges, err)
		}
		done()
		a.labRestoring = true
		if _, err = gate(); err == nil {
			t.Errorf("%s runs during a restore", name)
		}
		a.labRestoring = false
	}
	if a.labChanges != 0 {
		t.Error("lock left behind")
	}
}
