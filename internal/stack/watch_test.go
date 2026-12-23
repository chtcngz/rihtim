package stack

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer is read while a command writes to it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

const watchCompose = `services:
  web:
    build: .
    init: true
    command: sleep 600
    develop:
      watch:
        - {action: sync, path: ./src, target: /src}
  plain:
    image: alpine:3.20
    command: sleep 600
    init: true
`

// freePort is a port for a test's gateway: 80 may be another program's, or another test's.
func freePort(t *testing.T) string {
	t.Helper()
	port, release := holdPort(t)
	release()
	return strconv.Itoa(port)
}

func watchStack(t *testing.T) (*Stack, string) {
	t.Helper()
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed: a compose workspace is read by it")
	}
	root := t.TempDir()
	project := fmt.Sprintf("rihtim-watch-%d", time.Now().UnixNano())
	for name, text := range map[string]string{
		"docker-compose.yml": watchCompose,
		"Dockerfile":         "FROM alpine:3.20\nCOPY src /src\n",
		"src/a.txt":          "one\n",
		"rihtim.yaml":        "project: " + project + "\ngateway: {port: " + freePort(t) + "}\ncompose:\n  files: [docker-compose.yml]\n",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, project
}

func TestWatchable(t *testing.T) {
	s, _ := watchStack(t)
	names, err := s.Watchable()
	if err != nil || strings.Join(names, ",") != "web" {
		t.Fatalf("watchable %v %v", names, err)
	}
	if err := s.Watch(context.Background(), &bytes.Buffer{}, "plain"); err == nil || !strings.Contains(err.Error(), "develop.watch") {
		t.Errorf("a service with nothing to watch: %v", err)
	}
	if err := s.Enable(context.Background(), &bytes.Buffer{}, "web", false); err != nil {
		t.Fatal(err)
	}
	if names, _ = s.Watchable(); len(names) != 0 {
		t.Errorf("a service that is off is not watched: %v", names)
	}
	if err := s.Watch(context.Background(), &bytes.Buffer{}); err == nil {
		t.Error("nothing to watch is said")
	}
}

// A file changed while watching reaches the container; stopping the watch leaves the container
// running and no compose process behind.
func TestWatchSyncs(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker daemon")
	}
	s, project := watchStack(t)
	t.Cleanup(func() {
		if err := s.Down(context.Background(), &bytes.Buffer{}); err != nil {
			t.Error(err)
		}
		exec.Command("docker", "rmi", "-f", project+"-web").Run()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out lockedBuffer
	done := make(chan error, 1)
	go func() { done <- s.Watch(ctx, &out, "web") }()
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(2 * time.Minute); !ok(); time.Sleep(300 * time.Millisecond) {
			select {
			case err := <-done:
				t.Fatalf("the watch ended before %s: %v\n%s", what, err, out.String())
			default:
			}
			if time.Now().After(end) {
				t.Fatalf("no %s:\n%s", what, out.String())
			}
		}
	}
	until("watch", func() bool { return strings.Contains(out.String(), "Watch enabled") })
	inside := func() string {
		b, _ := exec.Command("docker", "exec", project+"-web-1", "cat", "/src/a.txt").Output()
		return strings.TrimSpace(string(b))
	}
	if got := inside(); got != "one" {
		t.Fatalf("in the container before the change: %q", got)
	}
	if err := os.WriteFile(filepath.Join(s.Root, "src", "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	until("change in the container", func() bool { return inside() == "two" })
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("a watch that is stopped is no failure: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the watch does not stop")
	}
	// Stopped for good: a change no longer goes in, and the container runs on.
	time.Sleep(2 * time.Second)
	if err := os.WriteFile(filepath.Join(s.Root, "src", "a.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if got := inside(); got != "two" {
		t.Errorf("after the watch stopped the container has %q: compose is still watching", got)
	}
}

func TestWatchFailures(t *testing.T) {
	ctx := context.Background()
	s, _ := watchStack(t)
	if err := s.Watch(ctx, &bytes.Buffer{}, "nobody"); err == nil {
		t.Error("a service that is not there")
	}
	if err := os.WriteFile(filepath.Join(s.Root, "rihtim.yaml"), []byte("project: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Watchable(); err == nil {
		t.Error("a file that does not read")
	}
	if err := s.Watch(ctx, &bytes.Buffer{}); err == nil {
		t.Error("a file that does not read")
	}
}
