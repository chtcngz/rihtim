package stack

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// With a service in the IDE, one that waits for it until it is healthy starts all the same, alone and
// with the whole stack, and the container of the one in the IDE is not started for it.
func TestStartsWhatWaitsForAServiceInTheIDE(t *testing.T) {
	for _, image := range []string{"docker:27-cli", "traefik:v3.6"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	port := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	root := t.TempDir()
	project := fmt.Sprintf("away-%d-%d", os.Getpid(), time.Now().UnixNano())
	local := port()
	for name, text := range map[string]string{
		"docker-compose.yml": `services:
  db:
    image: docker:27-cli
    init: true
    entrypoint: ["sleep", "600"]
  api:
    image: docker:27-cli
    init: true
    entrypoint: ["sleep", "600"]
    healthcheck: {test: ["CMD", "true"], interval: 1s}
    depends_on: [db]
  page:
    image: docker:27-cli
    init: true
    entrypoint: ["sleep", "600"]
    depends_on: {api: {condition: service_healthy}}
`,
		"rihtim.yaml": fmt.Sprintf(`project: %s
compose: {files: [docker-compose.yml]}
gateway: {port: %d, dashboard_port: %d}
switch: {grace: 2, stop_timeout: 1}
services:
  api: {port: 3000, local_port: %d, route: /api, switch: true}
`, project, port(), port(), local),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", project+"-api-local").Run()
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	inspect := func(service, format string) string {
		out, _ := exec.Command("docker", "inspect", "-f", format, project+"-"+service+"-1").Output()
		return strings.TrimSpace(string(out))
	}
	up := func(names ...string) {
		t.Helper()
		var log strings.Builder
		if err := s.Up(ctx, &log, names...); err != nil {
			t.Fatalf("up %v: %v\n%s", names, err, log.String())
		}
	}
	up()
	page := inspect("page", "{{.Id}}")

	l, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", local))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for end := time.Now().Add(30 * time.Second); inspect("api", "{{.State.Running}}") != "false"; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the switch does not stop api")
		}
	}
	started := inspect("api", "{{.State.StartedAt}}")

	for _, names := range [][]string{{"page"}, nil} {
		if err := exec.Command("docker", "stop", "-t", "1", project+"-page-1", project+"-db-1").Run(); err != nil {
			t.Fatal(err)
		}
		up(names...)
		if inspect("page", "{{.State.Running}}") != "true" || inspect("db", "{{.State.Running}}") != "true" {
			t.Errorf("up %v: page and db (which api needs) do not both run", names)
		}
		if got := inspect("api", "{{.State.StartedAt}}"); got != started {
			t.Errorf("up %v: api's container was started at %s", names, got)
		}
	}
	if got := inspect("page", "{{.Id}}"); got != page {
		t.Error("page's container was made again")
	}

	// Not made before either: its container is only made, so that its name leads to the machine.
	if err := s.Down(ctx, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	up("page")
	if got := inspect("api", "{{.State.Status}}"); got != "created" {
		t.Errorf("api's container after a first start of page: %q, want created", got)
	}
	if inspect("db", "{{.State.Running}}") != "true" {
		t.Error("db, which api needs, does not run")
	}
	standin := func() string {
		out, _ := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", project+"-api-local").Output()
		return strings.TrimSpace(string(out))
	}
	for end := time.Now().Add(30 * time.Second); standin() != "true"; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("api's name does not lead to the machine")
		}
	}
}
