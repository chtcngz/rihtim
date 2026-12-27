package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func fakeProc(t *testing.T, stats map[int]string) string {
	proc := t.TempDir()
	for pid, stat := range stats {
		dir := filepath.Join(proc, fmt.Sprint(pid))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(fmt.Sprintf("%d %s 0 0\n", pid, stat)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return proc
}

func TestContained(t *testing.T) {
	proc := fakeProc(t, map[int]string{
		1: "(init) S 0", 40: "(containerd-shim) S 1", 41: "(nginx: a) b) S 40", 42: "(worker) S 41",
		43: "(ended) Z 40", 50: "(containerd) S 1", 51: "(other) S 50", 60: "(containerd-shim) S 1", 61: "(postgres) S 60",
	})
	if got := contained(proc); !slices.Equal(got, []int{41, 61}) {
		t.Error(got)
	}
}

func TestEndContainers(t *testing.T) {
	for _, script := range []string{"exec sleep 100", `trap "" TERM; while :; do sleep 0.05; done`} {
		c := exec.Command("sh", "-c", script)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		pid := c.Process.Pid
		proc := fakeProc(t, map[int]string{40: "(containerd-shim) S 1", pid: "(it) S 40"})
		ended := make(chan bool)
		go func() { _ = c.Wait(); os.RemoveAll(filepath.Join(proc, fmt.Sprint(pid))); close(ended) }()
		endContainers(proc, 300*time.Millisecond)
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Error("it goes on: ", script)
			_ = c.Process.Kill()
		}
	}
}
