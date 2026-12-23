package stack

import (
	"bytes"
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

// e2eDocker runs docker, which has to work.
func e2eDocker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func e2eWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// e2eProject is a compose project's name and an image whose container only sleeps, whatever its
// command: it stands for the services, the gateway and the switch. It is made here, so nothing is
// pulled. Both are removed at the end; without Docker the test is skipped.
func e2eProject(t *testing.T, name string) (project, image string) {
	t.Helper()
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker engine")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	project = fmt.Sprintf("rihtim-%s-%d", name, time.Now().UnixNano())
	image = project + ":test"
	img := t.TempDir()
	e2eWrite(t, img, "main.go", "package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(time.Hour) }\n")
	build := exec.Command("go", "build", "-o", filepath.Join(img, "sleep"), filepath.Join(img, "main.go"))
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+e2eDocker(t, "version", "-f", "{{.Server.Arch}}"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Named sh: the switch's entrypoint asks for it.
	e2eWrite(t, img, "Dockerfile", "FROM scratch\nENV PATH=/bin\nCOPY sleep /bin/sh\nENTRYPOINT [\"sh\"]\n")
	t.Cleanup(func() {
		exec.Command("docker", "compose", "-p", project, "down", "-v", "-t", "0").Run()
		exec.Command("docker", "rmi", "-f", image).Run()
	})
	e2eDocker(t, "build", "-q", "-t", image, img)
	return project, image
}

// Starting a workspace whose container is paused resumes it: its own port is not reported as held by
// a program, and docker compose does not fail on the paused container.
func TestE2EUpResumesPaused(t *testing.T) {
	project, image := e2eProject(t, "paused")
	container := project + "-web-1"

	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	root := t.TempDir()
	e2eWrite(t, root, "docker-compose.yml", fmt.Sprintf("services:\n  web:\n    image: %s\n    ports: [\"%d:80\"]\n", image, port))
	e2eWrite(t, root, "rihtim.yaml", "project: "+project+"\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\nswitch:\n  image: "+image+"\n")

	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.Up(context.Background(), &out); err != nil {
		t.Fatalf("first start: %v\n%s", err, out.String())
	}
	e2eDocker(t, "pause", container)
	out.Reset()
	if err := s.Up(context.Background(), &out); err != nil {
		t.Fatalf("start with the container paused: %v\n%s", err, out.String())
	}
	if state := e2eDocker(t, "inspect", "-f", "{{.State.Status}}", container); state != "running" {
		t.Errorf("the container is %s, want running\n%s", state, out.String())
	}
}
