package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
)

const chaosChild = "RIHTIM_TEST_CHAOS_CHILD"

func dockerWay(project, image string) (Workspace, Way) {
	c := &config.Config{Project: project, Services: config.Services{{Name: "server", Port: 8888}, {Name: "client"}, {Name: "alone"}}}
	return Workspace{Config: c, Image: func(context.Context) (string, error) { return image, nil }}, Way{Root: "r", Service: "server", Port: 8888, Client: "client", Docker: true}
}

// The Rıhtım that TestE2EChaosInContainers kills in the middle of a test.
func TestChaosChild(t *testing.T) {
	args := strings.Fields(os.Getenv(chaosChild))
	if len(args) != 2 {
		t.Skip("run by TestE2EChaosInContainers")
	}
	w, way := dockerWay(args[0], args[1])
	var p Chaos
	s, err := p.Start(t.Context(), w, way, Fault{Seconds: 300, Disconnect: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(s)
	os.WriteFile(os.Getenv("RIHTIM_TEST_CHAOS_OUT"), raw, 0o600)
	time.Sleep(time.Minute)
}

func TestE2EChaosInContainers(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil || exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("no Docker engine")
	}
	alpine := "alpine:3.22"
	if exec.Command("docker", "image", "inspect", alpine).Run() != nil {
		if out, err := exec.Command("docker", "pull", alpine).CombinedOutput(); err != nil {
			t.Skipf("no Alpine image: %s", out)
		}
	}
	sh := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	dir := t.TempDir()
	build := exec.Command("go", "run", "./tools/kafkaimage", dir)
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	_, image, _ := strings.Cut(sh("docker", "load", "-i", filepath.Join(dir, "kafka-agent.tar.gz")), "Loaded image: ")

	project := fmt.Sprintf("rihtim-chaos-%d", time.Now().UnixNano())
	file := filepath.Join(dir, "compose.yaml")
	text := strings.ReplaceAll(`services:
  server: { image: IMAGE, init: true, command: ["nc","-lk","-p","8888","-e","/bin/cat"] }
  client: { image: IMAGE, init: true, command: ["sleep","600"] }
  alone: { image: IMAGE, init: true, command: ["sleep","600"], networks: [other] }
networks: { other: {} }
`, "IMAGE", alpine)
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec.Command("docker", "compose", "-p", project, "-f", file, "down", "-v", "--timeout", "1").Run()
	})
	sh("docker", "compose", "-p", project, "-f", file, "up", "-d")
	id := func(service string) string {
		return sh("docker", "ps", "-q", "--no-trunc", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=com.docker.compose.service="+service)
	}
	client, server := id("client"), id("server")
	// What a test may not change: the containers, their settings, addresses, names and firewall.
	picture := func() string {
		out := sh("docker", "inspect", "--format", "{{.Id}} {{.State.StartedAt}} {{.RestartCount}} {{json .Config}} {{json .HostConfig}} {{json .NetworkSettings.Networks}}", client, server)
		for _, c := range []string{client, server} {
			out += sh("docker", "exec", c, "sh", "-c", "cat /etc/hosts /etc/resolv.conf; ip addr; ip route")
		}
		return out
	}
	before := picture()
	ask := func(addr string) (string, time.Duration) {
		host, port, _ := strings.Cut(addr, ":")
		start := time.Now()
		out, _ := exec.Command("docker", "exec", client, "sh", "-c", "echo hi | timeout 8 nc "+host+" "+port).Output()
		return strings.TrimSpace(string(out)), time.Since(start)
	}
	helpers := func() string {
		return sh("docker", "ps", "-aq", "--filter", "label=rihtim.helper=chaos", "--filter", "name=rihtim-chaos-")
	}
	if helpers() != "" {
		t.Skip("another chaos test runs on this engine")
	}

	w, way := dockerWay(project, image)
	var p Chaos
	defer p.Close()
	s, err := p.Start(t.Context(), w, way, Fault{Seconds: 4, DelayMS: 1500})
	if err != nil {
		t.Fatal(err)
	}
	if got, took := ask(s.Address); got != "hi" || took < 1500*time.Millisecond {
		t.Fatal("not delayed:", got, took)
	}
	if got, took := ask("server:8888"); got != "hi" || took > 1400*time.Millisecond {
		t.Fatal("the client's own way was touched:", got, took)
	}
	time.Sleep(time.Until(p.cur.until) + 100*time.Millisecond)
	if got, took := ask(s.Address); got != "hi" || took > 1400*time.Millisecond {
		t.Fatal("not as usual when the time was over:", got, took)
	}
	if again, err := p.Start(t.Context(), w, way, Fault{Seconds: 60, Disconnect: true}); err != nil || again.Address != s.Address {
		t.Fatal(again, err)
	}
	if got, _ := ask(s.Address); got != "" {
		t.Fatal("not cut")
	}
	if _, err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if got, _ := ask(s.Address); got != "hi" {
		t.Fatal("cut after the stop")
	}
	p.Close()
	if left := helpers(); left != "" || p.Session().Address != "" {
		t.Fatal("left:", left)
	}
	way.Client = "alone"
	if _, err := p.Start(t.Context(), w, way, Fault{Seconds: 1, DelayMS: 1}); err == nil {
		t.Fatal("no common network")
	}

	// A Rıhtım killed in the middle of a cut: the engine is left as it was, with no one's help.
	out := filepath.Join(dir, "session.json")
	child := exec.Command(os.Args[0], "-test.run", "^TestChaosChild$")
	child.Env = append(os.Environ(), chaosChild+"="+project+" "+image, "RIHTIM_TEST_CHAOS_OUT="+out)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if raw, _ := os.ReadFile(out); json.Unmarshal(raw, &s) == nil {
			break
		}
		if time.Now().After(end) {
			child.Process.Kill()
			t.Fatal("the other Rıhtım did not start its test")
		}
	}
	if helpers() == "" {
		t.Fatal("no relay")
	}
	child.Process.Kill()
	child.Wait()
	for end := time.Now().Add(10 * time.Second); helpers() != ""; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a crash left the relay")
		}
	}
	if got, _ := ask("server:8888"); got != "hi" {
		t.Fatal("the service is not as it was")
	}
	if after := picture(); after != before {
		t.Fatalf("changed:\n%s\n%s", before, after)
	}

	// The client's container restarts: its address is gone, and so is the session.
	way.Client = "client"
	if _, err := p.Start(t.Context(), w, way, Fault{Seconds: 60, DelayMS: 100}); err != nil {
		t.Fatal(err)
	}
	sh("docker", "restart", "-t", "1", client)
	for end := time.Now().Add(15 * time.Second); p.Session().Address != "" || helpers() != ""; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still open for a container that restarted")
		}
	}
}
