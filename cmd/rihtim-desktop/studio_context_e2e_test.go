package main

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

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
)

// The app is switched to a second, real engine while StudioApply works: everything still happens
// on the first. The second has containers with the same project's labels, so a command that went
// there would find something to change, and its event log would say so.
func TestStudioApplyStaysOnItsEngine(t *testing.T) {
	const dind = "docker:29.1.4-dind"
	for _, image := range []string{dind, "node:22-bookworm-slim", "docker:27-cli", "traefik:v3.6"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	cli := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	port := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	project := fmt.Sprintf("studio-context-%d-%d", os.Getpid(), time.Now().UnixNano())

	// The second engine, reachable from this computer only.
	engine := project + "-engine"
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", engine).Run() })
	cli("run", "-d", "--privileged", "--name", engine, "-e", "DOCKER_TLS_CERTDIR=", "-p", "127.0.0.1::2375", dind)
	second := func(args ...string) string {
		t.Helper()
		return cli(append([]string{"exec", engine, "docker"}, args...)...)
	}
	for i := 0; exec.Command("docker", "exec", engine, "docker", "info").Run() != nil; i++ {
		if i == 60 {
			t.Fatal("the second engine did not start: ", cli("logs", "--tail", "20", engine))
		}
		time.Sleep(500 * time.Millisecond)
	}
	image, err := exec.Command("docker", "save", "docker:27-cli").Output()
	if err != nil {
		t.Fatal(err)
	}
	load := exec.Command("docker", "exec", "-i", engine, "docker", "load")
	load.Stdin = bytes.NewReader(image)
	if out, err := load.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, service := range []string{"gateway", "switch", generate.StudioAgent} {
		second("create", "--name", project+"-"+service+"-1", "--label", "com.docker.compose.project="+project,
			"--label", "com.docker.compose.service="+service, "--label", "rihtim.studio=true", "docker:27-cli")
	}
	inventory := func() string {
		return second("ps", "-a", "--no-trunc", "--format", "{{.ID}} {{.Names}} {{.State}}") + "\n" +
			second("volume", "ls", "-q") + "\n" + second("network", "ls", "-q", "--no-trunc")
	}

	root := t.TempDir()
	cfg := fmt.Sprintf(`project: %s
gateway: {port: %d, dashboard_port: %d}
services:
  api:
    image: node:22-bookworm-slim
    port: 3000
    compose:
      command: ["node","-e","require('http').createServer((q,s)=>s.end('api')).listen(3000)"]
`, project, port(), port())
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	contexts := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	t.Cleanup(contexts.Close)
	a := &App{ctx: ctx, stack: s, contexts: contexts}
	other, err := contexts.Upsert(docker.DockerContext{Name: "second", Type: docker.ContextTCP, Host: "tcp://" + cli("port", engine, "2375/tcp")})
	if err != nil {
		t.Fatal(err)
	}
	// As App.startup does.
	run.SetExtraEnv(func() []string { return contexts.ActiveClient().CLIEnv() })
	t.Cleanup(func() { run.SetExtraEnv(nil) })

	t.Cleanup(func() {
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}

	before := inventory()
	since := second("info", "--format", "{{.SystemTime}}")
	store := filepath.Join(root, ".rihtim", "studio.json")
	scope := StudioScope{Root: s.Root, Project: project, Context: docker.ContextLocal}
	// apply switches the app over once the new policy is written: before the first compose command.
	apply := func(policy generate.StudioPolicy) error {
		t.Helper()
		if _, err := contexts.Switch(docker.ContextLocal); err != nil {
			t.Fatal(err)
		}
		settings, err := s.StudioSettings()
		if err != nil {
			t.Fatal(err)
		}
		old, _ := os.ReadFile(store)
		done := make(chan error, 1)
		go func() { done <- a.StudioApply(scope, settings.Store.Revision, policy) }()
		for {
			select {
			case err := <-done:
				t.Fatal("applying ended before the switch: ", err)
			case <-time.After(2 * time.Millisecond):
			}
			if now, err := os.ReadFile(store); err == nil && !bytes.Equal(now, old) {
				break
			}
		}
		if _, err := contexts.Switch(other.ID); err != nil {
			t.Fatal(err)
		}
		err = <-done
		if contexts.ActiveID() != other.ID {
			t.Fatal("the app is not on the second engine")
		}
		return err
	}
	agents := func() string {
		return cli("ps", "-aq", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=com.docker.compose.service="+generate.StudioAgent)
	}

	mock := generate.StudioRule{Name: "mock", Path: "/mock", Mode: "mock", Status: 201, Seconds: 600, Priority: 1000}
	if err := apply(generate.StudioPolicy{Rules: []generate.StudioRule{mock}}); err != nil {
		t.Error("apply: ", err)
	}
	if agents() == "" {
		t.Error("the helper is not on the first engine")
	}
	broken := mock
	broken.Chain = "missing@file"
	if err := apply(generate.StudioPolicy{Rules: []generate.StudioRule{broken}}); err == nil || !strings.HasPrefix(err.Error(), "previous settings restored") {
		t.Error("rollback: ", err)
	}
	if err := apply(generate.StudioPolicy{}); err != nil {
		t.Error("removing the rules: ", err)
	}
	if agents() != "" {
		t.Error("the unused helper is still on the first engine")
	}
	if err := a.StudioApply(scope, 0, generate.StudioPolicy{}); err == nil {
		t.Error("applying started on an engine the window was not opened on")
	}

	if after := inventory(); after != before {
		t.Errorf("the second engine changed:\n%s\nwas\n%s", after, before)
	}
	until := second("info", "--format", "{{.SystemTime}}")
	if events := second("events", "--since", since, "--until", until); events != "" {
		t.Errorf("commands reached the second engine:\n%s", events)
	}
}
