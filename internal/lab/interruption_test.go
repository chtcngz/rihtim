package lab

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

func TestInterruptedSnapshot(t *testing.T) {
	if dir := os.Getenv("RIHTIM_LAB_CRASH_FIXTURE"); dir != "" {
		store := ArchiveStore{filepath.Join(dir, "backup")}
		c := &config.Config{Root: dir, Project: "fixture", File: filepath.Join(dir, "rihtim.yaml")}
		_, _ = store.Capture(context.Background(), c, false, func() error { os.Exit(42); return nil })
		t.Fatal("did not reach validation")
	}
	root := t.TempDir()
	file := filepath.Join(root, "rihtim.yaml")
	if err := os.WriteFile(file, []byte("project: fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s := ArchiveStore{filepath.Join(root, "backup")}
	before, err := s.Capture(t.Context(), &config.Config{Root: root, Project: "fixture", File: file}, false, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInterruptedSnapshot$")
	cmd.Env = append(os.Environ(), "RIHTIM_LAB_CRASH_FIXTURE="+root)
	if err = cmd.Run(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 42 {
		t.Fatal("crash subprocess", err)
	}
	list, err := s.List(root, "fixture")
	if err != nil || len(list) != 1 || list[0].ID != before.ID {
		t.Fatal("partial snapshot exposed", list, err)
	}
	if _, err = s.Restore(root, "fixture", before.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotENOSPC(t *testing.T) {
	// Run inside a private container with --tmpfs /limited:size=1m.
	if os.Getenv("RIHTIM_LAB_LIMITED_FS") != "1" {
		return
	}
	dir, e := os.MkdirTemp("/limited", "test-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	s := ArchiveStore{dir}
	root := t.TempDir()
	c := &config.Config{Root: root, Project: "fixture", File: filepath.Join(root, "rihtim.yaml")}
	if e = os.WriteFile(c.File, make([]byte, 2<<20), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Capture(t.Context(), c, false, func() error { return nil }); !errors.Is(e, syscall.ENOSPC) {
		t.Fatal("expected ENOSPC", e)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 0 {
		t.Fatal("partial backup leaked", e)
	}
}
