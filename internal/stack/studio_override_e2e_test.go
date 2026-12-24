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
	"sync/atomic"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/run"
)

// Studio over a project's own compose file, through a variant: its Traefik service is the gateway
// and its services are on a network of their own. What each service got is counted in its log.
func TestStudioOverrideLive(t *testing.T) {
	// Another version of the project's gateway: RIHTIM_TEST_TRAEFIK=traefik:v3.8.
	traefik := os.Getenv("RIHTIM_TEST_TRAEFIK")
	if traefik == "" {
		traefik = "traefik:v3.6"
	}
	for _, image := range []string{"node:22-bookworm-slim", "docker:27-cli", traefik} {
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
	dir := t.TempDir()
	base, root := filepath.Join(dir, "base"), filepath.Join(dir, "variant")
	for _, d := range []string{base, root} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project := fmt.Sprintf("studio-override-%d-%d", os.Getpid(), time.Now().UnixNano())
	web := port()
	write(filepath.Join(base, "docker-compose.yml"), `services:
  traefik:
    image: `+traefik+`
    command: ["--providers.docker=true", "--entrypoints.web.address=:80"]
    ports: ["80:80"]
    networks: [backend]
  api:
    image: node:22-bookworm-slim
    command: ["node","-e","require('http').createServer((q,s)=>{console.log('HIT',q.method,q.url);s.end('api')}).listen(3000)"]
    networks: [backend]
  other:
    image: node:22-bookworm-slim
    command: ["node","-e","require('http').createServer((q,s)=>{console.log('HIT',q.method,q.url);s.end('other')}).listen(3000)"]
    networks: [backend]
networks:
  backend: {}
`)
	write(filepath.Join(base, "rihtim.yaml"), fmt.Sprintf(`project: %s-base
compose:
  files: [docker-compose.yml]
gateway:
  port: %d
  dashboard_port: %d
services:
  api: {port: 3000, route: /base}
  other: {port: 3000}
`, project, web, port()))
	if err := config.WriteVariant(root, config.Variant{Base: "../base", Project: project}); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Gateway.Service != "traefik" || !c.IsVariant() || !c.IsCompose() {
		t.Fatalf("not the workspace this test is about: %+v", c.Gateway)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 210*time.Second)
	defer cancel()
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}

	// The app is switched to an engine that does not answer as soon as applying has begun.
	var asked atomic.Int32
	switching := func() {
		asked.Store(0)
		run.SetExtraEnv(func() []string {
			if asked.Add(1) == 1 {
				return nil
			}
			return []string{"DOCKER_HOST=tcp://127.0.0.1:1"}
		})
	}
	t.Cleanup(func() { run.SetExtraEnv(nil) })

	policy := generate.StudioPolicy{Rules: []generate.StudioRule{
		{Name: "split", Path: "/split", Mode: "split", Target: "api", Secondary: "other", Percent: 30, Priority: 1000},
		{Name: "mirror", Path: "/mirror", Method: "GET", Mode: "mirror", Target: "api", Secondary: "other", Percent: 50, Priority: 1000},
		{Name: "header", Path: "/header", Header: "X-Debug", Value: "yes", Mode: "docker", Target: "api", Priority: 1000},
		{Name: "rate", Path: "/rate", Mode: "docker", Target: "api", Rate: 5, Priority: 1000},
		{Name: "cors", Path: "/cors", Method: "GET", Mode: "docker", Target: "api", Origin: "http://localhost:5000", Priority: 1000},
	}}
	switching()
	if err := s.SaveStudio(ctx, 0, policy); err != nil {
		t.Fatal("applying followed the context switch: ", err)
	}
	run.SetExtraEnv(nil)
	if _, err := os.Stat(filepath.Join(base, ".rihtim", "studio.json")); !os.IsNotExist(err) {
		t.Error("the variant's policy is in its base", err)
	}

	client := http.Client{Timeout: 5 * time.Second}
	do := func(method, path string, headers map[string]string) (*http.Response, string) {
		req, _ := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", web, path), nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	ready := func(path string) {
		t.Helper()
		for i := 0; ; i++ {
			resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", web, path))
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return
				}
			}
			if i == 60 {
				t.Fatal(path, " is not served: ", err)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	hits := func(service, what string) int {
		out, err := exec.Command("docker", "logs", containerOf(ctx, project, service)).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.Count(string(out), "HIT "+what)
	}
	// hitsOf waits for the lines of requests that were answered: docker writes a container's log a
	// moment after the container does, later still on a busy machine.
	hitsOf := func(service, what string, want int) int {
		for i := 0; ; i++ {
			if n := hits(service, what); n >= want || i == 40 {
				return n
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	ready("/base/ready")
	ready("/cors/ready")

	answered := map[string]int{}
	for i := 0; i < 100; i++ {
		_, body := do("GET", fmt.Sprintf("/split/n%d", i), nil)
		answered[body]++
	}
	if api, other := hitsOf("api", "GET /split/n", answered["api"]), hitsOf("other", "GET /split/n", answered["other"]); api != answered["api"] || other != answered["other"] || api+other != 100 || other < 28 || other > 32 {
		t.Errorf("split 70/30: api got %d, other %d, clients saw %v", api, other, answered)
	}

	for i := 0; i < 40; i++ {
		if _, body := do("GET", fmt.Sprintf("/mirror/n%d", i), nil); body != "api" {
			t.Fatalf("the mirror's answer reached the client: %q", body)
		}
	}
	time.Sleep(time.Second) // the copies are sent after the answer
	if api, other := hits("api", "GET /mirror/n"), hits("other", "GET /mirror/n"); api != 40 || other < 18 || other > 22 {
		t.Errorf("mirror 50%%: api got %d of 40, other %d", api, other)
	}

	if with, _ := do("GET", "/header/x", map[string]string{"X-Debug": "yes"}); with.StatusCode != 200 {
		t.Error("with the header: ", with.Status)
	}
	if without, _ := do("GET", "/header/x", nil); without.StatusCode != 404 {
		t.Error("without the header: ", without.Status)
	}

	codes := map[int]int{}
	for i := 0; i < 30; i++ {
		resp, _ := do("GET", fmt.Sprintf("/rate/n%d", i), nil)
		codes[resp.StatusCode]++
	}
	if api := hitsOf("api", "GET /rate/n", codes[200]); codes[200] < 5 || codes[429] == 0 || codes[200]+codes[429] != 30 || api != codes[200] {
		t.Errorf("rate limit: %v, api got %d", codes, api)
	}

	for origin, allowed := range map[string]string{"http://localhost:5000": "http://localhost:5000", "http://evil.example": ""} {
		resp, _ := do("OPTIONS", "/cors/preflight", map[string]string{"Origin": origin, "Access-Control-Request-Method": "GET"})
		if got := resp.Header.Get("Access-Control-Allow-Origin"); resp.StatusCode != 200 || got != allowed {
			t.Errorf("preflight from %s: %s, allowed %q", origin, resp.Status, got)
		}
	}
	if n := hits("api", "OPTIONS /cors/"); n != 0 {
		t.Errorf("%d preflights reached the service", n)
	}

	// A broken change is taken back on the same engine, too.
	settings, err := s.StudioSettings()
	if err != nil {
		t.Fatal(err)
	}
	broken := policy
	broken.Rules = append([]generate.StudioRule{}, policy.Rules...)
	broken.Rules[4].Chain = "missing@file"
	switching()
	err = s.SaveStudio(ctx, settings.Store.Revision, broken)
	run.SetExtraEnv(nil)
	if err == nil || !strings.HasPrefix(err.Error(), "previous settings restored") {
		t.Fatal("rollback after a context switch: ", err)
	}
	ready("/cors/restored")

	// A middleware from a label Traefik learns of late, as on a busy engine: not taken back.
	if settings, err = s.StudioSettings(); err != nil {
		t.Fatal(err)
	}
	late := policy
	late.Rules = append([]generate.StudioRule{}, policy.Rules...)
	late.Rules[4].Chain = "late@docker"
	started := make(chan error, 1)
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", project+"-late").Run() })
	go func() {
		time.Sleep(22 * time.Second)
		out, err := exec.Command("docker", "run", "-d", "--name", project+"-late", "--network", project+"_backend",
			"--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.service=late",
			"--label", "traefik.enable=true", "--label", "traefik.http.services.late.loadbalancer.server.port=3000",
			"--label", "traefik.http.middlewares.late.headers.customresponseheaders.X-Late=yes",
			"node:22-bookworm-slim", "sleep", "300").CombinedOutput()
		if err != nil {
			err = fmt.Errorf("%w: %s", err, out)
		}
		started <- err
	}()
	err = s.SaveStudio(ctx, settings.Store.Revision, late)
	if startErr := <-started; startErr != nil {
		t.Fatal(startErr)
	}
	if err != nil {
		t.Fatal("a late middleware: ", err)
	}
	if resp, _ := do("GET", "/cors/late", nil); resp.StatusCode != 200 || resp.Header.Get("X-Late") != "yes" {
		t.Error("the late middleware is not on the route: ", resp.Status, resp.Header)
	}

	// A gateway made anew has the routes again.
	if out, err := exec.Command("docker", "rm", "-f", containerOf(ctx, project, "traefik")).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	ready("/cors/recreated")

	// rihtim.yaml changes under the rules: the workspace starts, without those that no longer fit.
	data, err := os.ReadFile(filepath.Join(base, "rihtim.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(base, "rihtim.yaml"), strings.Replace(string(data), "  other: {port: 3000}\n", "", 1))
	log.Reset()
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal("a rule for a service that is gone stops the workspace: ", err, log.String())
	}
	if !strings.Contains(log.String(), "route split left out") {
		t.Error("the left out route is not named: ", log.String())
	}
	ready("/cors/stale")
	for i := 0; ; i++ {
		if resp, _ := do("GET", "/split/stale", nil); resp.StatusCode == 404 {
			break
		}
		if i == 60 {
			t.Fatal("the left out route is still live")
		}
		time.Sleep(250 * time.Millisecond)
	}
}
