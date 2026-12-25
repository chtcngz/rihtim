package importer

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// A project started with docker compose up -d is opened where it is: its containers go on, the same
// ones, and are shown running; Start all starts what does not run and leaves them alone, also as a
// dependency; a restart of the stack makes them again over the same data; and the project's folder has
// nothing new in it at the end.
func TestE2ELinkRunningProject(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	for _, image := range []string{"busybox:latest", "traefik:v3.6", "docker:27-cli"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("RIHTIM_WORKSPACES", filepath.Join(cfg, "ws"))
	name := fmt.Sprintf("rihtim-link-%d", os.Getpid())
	project := filepath.Join(t.TempDir(), "shop")
	writeFiles(t, project, map[string]string{
		"docker-compose.yml": `services:
  web:
    image: busybox:latest
    command: ["httpd", "-f", "-p", "80", "-h", "/data"]
    volumes: ["data:/data"]
    stop_grace_period: 1s
  tool:
    image: busybox:latest
    command: ["sleep", "1000"]
    profiles: [tools]
    stop_grace_period: 1s
  late:
    image: busybox:latest
    command: ["sleep", "1000"]
    depends_on: [web]
    stop_grace_period: 1s
  off:
    image: busybox:latest
    command: ["sleep", "1000"]
    profiles: [tools]
volumes: {data: {}}
`,
	})
	compose := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", append([]string{"compose", "-p", name}, args...)...)
		cmd.Dir = project
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("docker compose %v: %v %s", args, err, errOut.String())
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = docker.PurgeProject(ctx, name, nil)
	})
	compose("up", "-d", "web", "tool", "late")
	compose("exec", "-T", "web", "sh", "-c", "echo kept > /data/x")
	ids := func() []string {
		out := strings.Fields(compose("--profile", "tools", "ps", "-q", "web", "tool"))
		slices.Sort(out)
		return out
	}
	was, before := ids(), tree(t, project)

	// The name given with -p is found on the containers, not in the folder.
	p, err := Make(Options{Source: project, Link: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != name || !slices.Equal(p.Running, []string{"late", "tool", "web"}) {
		t.Fatalf("plan %s, running %v", p.Name, p.Running)
	}
	root, err := Apply(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	s.KeepVolumesOnStart = true
	if err := workspaces.Add("", root, true); err != nil {
		t.Fatal(err)
	}
	status := func() map[string]string {
		t.Helper()
		list, err := s.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, x := range list {
			out[x.Name] = fmt.Sprintf("%s %v", x.Where, x.Enabled)
		}
		return out
	}
	if st := status(); st["web"] != "docker true" || st["tool"] != "docker true" || !strings.HasSuffix(st["off"], "false") {
		t.Errorf("status %v", st)
	}
	if now := ids(); len(was) != 2 || !slices.Equal(now, was) {
		t.Errorf("opening it changed the containers: %v, were %v", now, was)
	}

	idle := func() bool {
		t.Helper()
		list, err := s.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, x := range list {
			if x.Generated && x.Idle {
				n++
			}
		}
		return n == 2
	}
	if !idle() {
		t.Error("the gateway and the switch are shown as missing though everything of the project runs")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	var out bytes.Buffer
	// One of them stopped: Start all starts it, and neither what it depends on nor the rest is touched.
	compose("stop", "late")
	if err := s.Up(ctx, &out); err != nil {
		t.Fatalf("Start all: %v\n%s", err, out.String())
	}
	if now := ids(); !slices.Equal(now, was) {
		t.Errorf("Start all made running containers again: %v, were %v\n%s", now, was, out.String())
	}
	if st := status(); st["late"] != "docker true" || st["web"] != "docker true" || idle() {
		t.Errorf("after Start all %v\n%s", st, out.String())
	}
	out.Reset()
	if err := s.RestartAll(ctx, &out, false); err != nil {
		t.Fatalf("restart: %v\n%s", err, out.String())
	}
	if now := ids(); len(now) != 2 || slices.Contains(was, now[0]) || slices.Contains(was, now[1]) {
		t.Errorf("a restart of the stack did not make them again: %v, were %v", now, was)
	}
	if got := compose("exec", "-T", "web", "cat", "/data/x"); got != "kept" {
		t.Errorf("the volume's data: %q", got)
	}
	if st := status(); st["web"] != "docker true" || st["tool"] != "docker true" {
		t.Errorf("after the restart %v\n%s", st, out.String())
	}
	if got := changed(before, tree(t, project)); len(got) != 0 {
		t.Errorf("changed in the project: %v", got)
	}
	// Taken off the list, it is found again by its folder, and still by what runs.
	if err := workspaces.Remove(root); err != nil {
		t.Fatal(err)
	}
	if got := workspaces.LinkedTo(project); got != root {
		t.Errorf("found %q", got)
	}
	if again, err := Make(Options{Source: project, Link: true}); err != nil || again.Name != name || !slices.Equal(again.Files, p.Files) {
		t.Errorf("made again: %+v, %v", again, err)
	}
}
