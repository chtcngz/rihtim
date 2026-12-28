package agent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

// A version that came by an update runs with its own containerd and runc; without one, the first does.
func TestEngineAt(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "docker")
	if p, env := engineAt(link); p != "dockerd" || len(env) != len(os.Environ()) {
		t.Error(p)
	}
	v := filepath.Join(dir, "docker-30.0.0")
	if err := errors.Join(os.Mkdir(v, 0o755), os.Symlink(v, link)); err != nil {
		t.Fatal(err)
	}
	if p, _ := engineAt(link); p != "dockerd" {
		t.Error("a folder without a dockerd is used:", p)
	}
	if err := os.WriteFile(filepath.Join(v, "dockerd"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	p, env := engineAt(link)
	if p != filepath.Join(v, "dockerd") || !strings.HasPrefix(env[len(env)-1], "PATH="+v+":") {
		t.Error(p, env[len(env)-1])
	}
}
