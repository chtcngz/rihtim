package stack

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/generate"
)

// The switch with Studio's rules on: a service's container stops when the service opens its port on
// the developer's machine and comes back when it closes, whatever rules name the service; the rules
// go where the service is. `down` takes the rules off.
func TestStudioKeepsTheSwitchLive(t *testing.T) {
	for _, image := range []string{"node:22-bookworm-slim", "docker:27-cli", "traefik:v3.6"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	listen := func(addr string) net.Listener {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	port := func() int {
		l := listen("127.0.0.1:0")
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	web, local := port(), port()
	root := t.TempDir()
	project := fmt.Sprintf("studio-switch-%d-%d", os.Getpid(), time.Now().UnixNano())
	service := func(name, more string) string {
		return fmt.Sprintf("  %s:\n    image: node:22-bookworm-slim\n    command: [\"node\",\"-e\",\"require('http').createServer((q,s)=>s.end('%s')).listen(3000)\"]\n%s", name, name, more)
	}
	// Variants of a service with the same route, each behind a profile of its own.
	variant := func(profile string) string {
		return fmt.Sprintf("    profiles: [%s]\n    labels: [\"traefik.http.routers.user-%s.rule=PathPrefix(`/user`)\", \"traefik.http.services.user-%s.loadbalancer.server.port=3000\"]\n", profile, profile, profile)
	}
	for name, text := range map[string]string{
		"docker-compose.yml": "services:\n" + service("api", "") + service("other", "") + service("user-a", variant("a")) + service("user-b", variant("b")),
		"rihtim.yaml": fmt.Sprintf(`project: %s
compose: {files: [docker-compose.yml]}
gateway: {port: %d, dashboard_port: %d}
switch: {grace: 2, stop_timeout: 1}
services:
  api: {port: 3000, local_port: %d, route: /api, switch: true}
  other: {port: 3000}
`, project, web, port(), local),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	if err := s.SetProfile(ctx, io.Discard, "b", true); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}

	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(path string) string {
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", web, path))
		if err != nil {
			return err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			return resp.Status
		}
		return string(b)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timeout: ", what)
			}
		}
	}
	running := func() bool { return s.running(ctx, project, "api") }
	// Every rule of api, and its own route, is answered by who.
	goesTo := func(who string) {
		t.Helper()
		for _, path := range []string{"/api", "/docker", "/inspect", "/chaos", "/mirror", "/header"} {
			until(path+" to "+who, func() bool { return get(path) == who })
		}
		seen := map[string]bool{}
		for range 10 {
			seen[get("/split")] = true
		}
		if len(seen) != 2 || !seen[who] || !seen["other"] {
			t.Errorf("split with %s: %v", who, seen)
		}
		if got := get("/user"); got != "user-b" {
			t.Errorf("the variant whose profile is on lost its route: %q", got)
		}
	}
	var rules []generate.StudioRule
	for _, mode := range []string{"docker", "inspect", "chaos", "mirror", "split"} {
		rules = append(rules, generate.StudioRule{Name: mode, Path: "/" + mode, Mode: mode, Target: "api", Secondary: "other", Priority: 1000, Method: "GET", Seconds: 600, Status: 503, Percent: 50})
	}
	rules[2].Percent, rules[2].Delay = 0, 10
	rules = append(rules, generate.StudioRule{Name: "header", Path: "/header", Mode: "docker", Target: "api", Priority: 1000})
	policy := generate.StudioPolicy{Rules: rules}
	apply := func() {
		t.Helper()
		settings, err := s.StudioSettings()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveStudio(ctx, settings.Store.Revision, policy); err != nil {
			t.Fatal(err)
		}
	}
	until("user-b", func() bool { return get("/user") == "user-b" })
	apply()
	if !running() {
		t.Fatal("api does not run in Docker")
	}
	goesTo("api")

	ide := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "IDE") }), ReadHeaderTimeout: time.Second}
	go ide.Serve(listen(fmt.Sprintf("0.0.0.0:%d", local)))
	defer ide.Close()
	until("the container to stop for the IDE", func() bool { return !running() })
	goesTo("IDE")
	// Neither time nor applying again starts it beside the IDE.
	apply()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if running() {
			t.Fatal("the container runs beside the IDE")
		}
	}
	goesTo("IDE")

	ide.Close()
	until("the container to come back", running)
	goesTo("api")

	// An older rihtim's switch writes only rihtim.yml: a rule in another file would outlive it.
	if out, err := exec.Command("docker", "exec", containerOf(ctx, project, c.SwitchName()), "ls", "-A", "/routes").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "rihtim.yml" {
		t.Errorf("the routes' volume: %v %s", err, out)
	}

	log.Reset()
	if err := s.Down(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	if !strings.Contains(log.String(), "Traefik Studio: 6 routes taken off") || strings.Contains(log.String(), "is kept") {
		t.Error("down does not say what became of the rules: ", log.String())
	}
	if out, err := exec.Command("docker", "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+project).CombinedOutput(); err != nil || len(strings.TrimSpace(string(out))) != 0 {
		t.Errorf("the routes' volume is still there: %v %s", err, out)
	}
	if out, _ := exec.Command("docker", "ps", "-aq", "--filter", "label=com.docker.compose.project="+project).CombinedOutput(); len(out) != 0 {
		t.Errorf("containers left: %s", out)
	}
	settings, err := s.StudioSettings()
	if err != nil || len(settings.Store.Current.Rules) != 0 || len(settings.Store.History[0].Rules) != 6 {
		t.Fatalf("%v: %+v", err, settings.Store)
	}
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	until("api after down and up", func() bool { return get("/api") == "api" })
	for _, r := range rules {
		if got := get(r.Path); !strings.HasPrefix(got, "404") {
			t.Errorf("%s still works after down and up: %q", r.Path, got)
		}
	}
	// A rule from before can be put back.
	policy = settings.Store.History[0]
	apply()
	goesTo("api")
}
