package stack

import (
	"context"
	"crypto/tls"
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
)

// A page opened by a host name (a Host rule, http led to https by a middleware of its own labels):
// the switch sends it to the developer's machine, and back to the container. The port on the machine
// is given while the stack runs, and taken away again.
func TestSwitchedServiceWithAHostRule(t *testing.T) {
	for _, image := range []string{"node:22-bookworm-slim", "docker:27-cli", "traefik:v3.6"} {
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
	web, secure, dash, local := port(), port(), port(), port()
	root := t.TempDir()
	project := fmt.Sprintf("hostrule-%d-%d", os.Getpid(), time.Now().UnixNano())
	for name, text := range map[string]string{
		"docker-compose.yml": fmt.Sprintf(`services:
  traefik:
    image: traefik:v3.6
    command: ["--providers.docker=true","--providers.docker.exposedbydefault=false","--entrypoints.web.address=:80","--entrypoints.websecure.address=:443"]
    ports: ["%d:80","%d:443"]
  ui:
    image: node:22-bookworm-slim
    command: ["node","-e","require('http').createServer((q,s)=>s.end('container '+q.headers['x-own'])).listen(80)"]
    labels:
      traefik.enable: "true"
      traefik.http.routers.ui.rule: Host(%[3]sfirma.test%[3]s)
      traefik.http.routers.ui.entrypoints: websecure
      traefik.http.routers.ui.tls: "true"
      traefik.http.routers.ui.middlewares: own
      traefik.http.routers.plain.rule: Host(%[3]sfirma.test%[3]s)
      traefik.http.routers.plain.entrypoints: web
      traefik.http.routers.plain.middlewares: secure
      traefik.http.middlewares.secure.redirectscheme.scheme: https
      traefik.http.middlewares.own.headers.customrequestheaders.X-Own: own
      traefik.http.services.ui.loadbalancer.server.port: "80"
`, web, secure, "`"),
		"rihtim.yaml": fmt.Sprintf("project: %s\ncompose: {files: [docker-compose.yml]}\ngateway: {dashboard_port: %d}\nswitch: {grace: 2, stop_timeout: 1}\n", project, dash),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", project+"-ui-local").Run()
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}

	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(scheme string, port int) string {
		req, _ := http.NewRequest("GET", fmt.Sprintf("%s://127.0.0.1:%d/", scheme, port), nil)
		req.Host = "firma.test"
		resp, err := client.Do(req)
		if err != nil {
			return err.Error()
		}
		defer resp.Body.Close()
		if to := resp.Header.Get("Location"); to != "" {
			return to
		}
		b, _ := io.ReadAll(resp.Body)
		return strings.TrimSpace(string(b))
	}
	answers := func(when, want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if got = get("https", secure); got == want {
				if to := get("http", web); !strings.HasPrefix(to, "https://firma.test") {
					t.Errorf("%s: http leads to %q", when, to)
				}
				return
			}
		}
		logs, _ := exec.Command("sh", "-c", fmt.Sprintf("docker logs --tail 20 %[1]s-switch-1 2>&1; docker logs --tail 20 %[1]s-traefik-1 2>&1", project)).CombinedOutput()
		t.Fatalf("%s: %q, want %q\n%s\n%s", when, got, want, log.String(), logs)
	}
	routers := func() string {
		out, _ := exec.Command("docker", "inspect", "-f", "{{.Config.Labels}}", project+"-ui-1").Output()
		return string(out)
	}
	answers("as the project has it", "container own")

	if err := s.SaveLocalRun("ui", LocalRunInput{Switch: true, LocalPort: local}); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyLocalRun(ctx, &log, nil, nil); err != nil {
		t.Fatal(err, log.String())
	}
	if strings.Contains(routers(), "traefik.http.routers") {
		t.Error("the container still has its routers")
	}
	answers("nothing in the IDE", "container own")

	l, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", local))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "IDE "+r.Header.Get("X-Own")) })}
	go srv.Serve(l)
	defer srv.Close()
	answers("in the IDE", "IDE own")
	for end := time.Now().Add(20 * time.Second); s.running(ctx, project, "ui") && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
	}
	if s.running(ctx, project, "ui") {
		t.Error("its container was not stopped")
	}
	answers("its container stopped", "IDE own")
	all, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ui := all[0]; ui.Name != "ui" || ui.Where != WhereHost || ui.Route != "firma.test" || ui.URL != fmt.Sprintf("https://firma.test:%d/", secure) {
		t.Errorf("status: %s %s %s %s", ui.Name, ui.Where, ui.Route, ui.URL)
	}
	srv.Close()
	answers("the IDE closed", "container own")

	if err := s.SaveLocalRun("ui", LocalRunInput{}); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyLocalRun(ctx, &log, []string{"ui"}, nil); err != nil {
		t.Fatal(err, log.String())
	}
	if !strings.Contains(routers(), "traefik.http.routers.ui.rule") {
		t.Error("the container has not got its routers back")
	}
	answers("switched no more", "container own")
}
