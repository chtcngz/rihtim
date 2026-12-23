package stack

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const waitingCompose = `services:
  db:
    image: alpine:3.20
    command: sleep 600
    init: true
    healthcheck:
      test: ["CMD", "test", "-f", "/ok"]
      interval: 1s
      start_period: 120s
  web:
    image: alpine:3.20
    command: sleep 600
    init: true
    depends_on:
      db: {condition: service_healthy}
`

// Cancelling a start that waits (a dependency is not healthy yet) ends compose itself, not only the
// docker program that ran it: nothing is started afterwards behind the developer's back.
func TestUpCancelledStartsNothingLater(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker daemon")
	}
	root := t.TempDir()
	project := fmt.Sprintf("rihtim-cancel-%d", time.Now().UnixNano())
	for name, text := range map[string]string{
		"docker-compose.yml": waitingCompose,
		"rihtim.yaml":        "project: " + project + "\ngateway: {port: " + freePort(t) + "}\ncompose:\n  files: [docker-compose.yml]\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var out lockedBuffer
	t.Cleanup(func() {
		if err := s.Down(context.Background(), &out); err != nil {
			t.Error(err)
		}
	})
	running := func(service string) bool {
		b, _ := exec.Command("docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=com.docker.compose.service="+service).Output()
		return strings.TrimSpace(string(b)) != ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Up(ctx, &out, "web") }()
	for end := time.Now().Add(time.Minute); !running("db"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("db does not run:\n%s", out.String())
		}
	}
	time.Sleep(time.Second)
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the start does not stop")
	}
	if err := exec.Command("docker", "exec", project+"-db-1", "touch", "/ok").Run(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	if running("web") {
		t.Error("web was started after the start had been cancelled")
	}
}
