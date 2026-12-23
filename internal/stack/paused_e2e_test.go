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

// Starting a workspace whose container is paused resumes it: its own port is not reported as held by
// a program, and docker compose does not fail on the paused container. The image is made here, so
// nothing is pulled.
func TestE2EUpResumesPaused(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker engine")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project := fmt.Sprintf("rihtim-paused-%d", time.Now().UnixNano())
	image, container := project+":test", project+"-web-1"

	img := t.TempDir()
	write(img, "main.go", "package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(time.Hour) }\n")
	build := exec.Command("go", "build", "-o", filepath.Join(img, "sleep"), filepath.Join(img, "main.go"))
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+docker("version", "-f", "{{.Server.Arch}}"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Named sh: what the workspace's switch container runs too.
	write(img, "Dockerfile", "FROM scratch\nENV PATH=/bin\nCOPY sleep /bin/sh\nCMD [\"sh\"]\n")
	t.Cleanup(func() {
		exec.Command("docker", "compose", "-p", project, "down", "-t", "0").Run()
		exec.Command("docker", "rmi", "-f", image).Run()
	})
	docker("build", "-q", "-t", image, img)

	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	root := t.TempDir()
	write(root, "docker-compose.yml", fmt.Sprintf("services:\n  web:\n    image: %s\n    ports: [\"%d:80\"]\n", image, port))
	write(root, "rihtim.yaml", "project: "+project+"\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\nswitch:\n  image: "+image+"\n")

	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.Up(context.Background(), &out); err != nil {
		t.Fatalf("first start: %v\n%s", err, out.String())
	}
	docker("pause", container)
	out.Reset()
	if err := s.Up(context.Background(), &out); err != nil {
		t.Fatalf("start with the container paused: %v\n%s", err, out.String())
	}
	if state := docker("inspect", "-f", "{{.State.Status}}", container); state != "running" {
		t.Errorf("the container is %s, want running\n%s", state, out.String())
	}
}
