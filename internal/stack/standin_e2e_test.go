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
)

// While a switched service runs on the developer's machine, the stack's others reach it there by its
// names on each of its networks, and the ports its container publishes lead to it too.
// They are the container's again afterwards, and `down` leaves nothing. A process that listens on
// localhost only, which Docker does not reach, is not taken for the service.
func TestSwitchedServiceIsReachedByItsName(t *testing.T) {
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
	web, dash, local, published := port(), port(), port(), port()
	root := t.TempDir()
	project := fmt.Sprintf("standin-%d-%d", os.Getpid(), time.Now().UnixNano())
	for name, text := range map[string]string{
		"docker-compose.yml": fmt.Sprintf(`services:
  api:
    image: node:22-bookworm-slim
    container_name: %[1]s-named
    command: ["node","-e","require('http').createServer((q,s)=>s.end('container')).listen(3000)"]
    ports: ["127.0.0.1:%[2]d:3000"]
    networks: {default: {}, inner: {aliases: [api.internal]}}
  caller:
    image: node:22-bookworm-slim
    environment: {API_URL: "http://api:3000"}
    command: ["node","-e","require('http').createServer((q,s)=>fetch('http://'+q.url.split('/').pop()+':3000').then(r=>r.text()).then(t=>s.end(t),e=>s.end('error '+e.cause))).listen(3000)"]
    networks: [inner, default]
networks: {inner: {internal: true}}
`, project, published),
		"rihtim.yaml": fmt.Sprintf(`project: %s
compose: {files: [docker-compose.yml]}
gateway: {port: %d, dashboard_port: %d}
switch: {grace: 2, stop_timeout: 1}
services:
  api: {port: 3000, local_port: %d, route: /api, switch: true}
  caller: {port: 3000, route: /caller, strip_prefix: false}
`, project, web, dash, local),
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
		_ = exec.Command("docker", "rm", "-f", project+"-api-local").Run()
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}

	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(port int, path string) string {
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, path))
		if err != nil {
			return err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	answeredBy := func(who string) {
		t.Helper()
		ask := map[string]func() string{
			"the gateway":        func() string { return get(web, "/api") },
			"its published port": func() string { return get(published, "/") },
			"its name":           func() string { return get(web, "/caller/api") },
			"its alias":          func() string { return get(web, "/caller/api.internal") },
			"its container name": func() string { return get(web, "/caller/"+project+"-named") },
		}
		for what, f := range ask {
			got := f()
			for end := time.Now().Add(40 * time.Second); got != who && time.Now().Before(end); got = f() {
				time.Sleep(200 * time.Millisecond)
			}
			if got != who {
				logs, _ := exec.Command("docker", "logs", project+"-switch-1").CombinedOutput()
				seen, _ := exec.Command("sh", "-c", fmt.Sprintf("docker exec %[1]s-switch-1 cat /routes/rihtim.yml; docker logs --tail 20 %[1]s-traefik-1 2>&1; docker logs --tail 20 %[1]s-gateway-1 2>&1; docker logs --tail 5 %[1]s-api-local 2>&1; docker exec %[1]s-api-local cat /standin.yml; docker exec %[1]s-switch-1 wget -qO- http://api:3000/ 2>&1", project)).CombinedOutput()
				t.Fatalf("%s is answered by %q, want %s\n%s\n%s", what, got, who, logs, seen)
			}
		}
	}
	status := func() ServiceStatus {
		t.Helper()
		all, err := s.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all {
			if x.Name == "api" {
				return x
			}
		}
		t.Fatal("no api")
		return ServiceStatus{}
	}
	ide := func(addr string) *http.Server {
		t.Helper()
		l, err := net.Listen("tcp", fmt.Sprintf("%s:%d", addr, local))
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "IDE") })}
		go srv.Serve(l)
		return srv
	}
	answeredBy("container")

	srv := ide("0.0.0.0")
	answeredBy("IDE")
	if x := status(); x.Where != WhereHost || x.Unreached {
		t.Errorf("on this machine: %s unreached=%v", x.Where, x.Unreached)
	}
	srv.Close()
	answeredBy("container")

	// On a machine whose Docker reaches localhost (Docker Desktop) this is the service.
	if resp, err := exec.Command("docker", "info", "--format", "{{.OperatingSystem}}").Output(); err == nil && !strings.Contains(string(resp), "Docker Desktop") {
		srv = ide("127.0.0.1")
		time.Sleep(5 * time.Second)
		if x := status(); x.Where != WhereDocker || !x.Unreached {
			t.Errorf("on localhost only: %s unreached=%v", x.Where, x.Unreached)
		}
		answeredBy("container")
		srv.Close()
	}

	// Down while it runs on the machine: the stand-in holds none of the project's networks.
	srv = ide("0.0.0.0")
	defer srv.Close()
	answeredBy("IDE")
	if err := s.Down(ctx, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, what := range []string{"ps -aq --filter name=" + project, "network ls -q --filter name=" + project} {
		if out, err := exec.Command("docker", strings.Fields(what)...).Output(); err != nil || len(strings.TrimSpace(string(out))) > 0 {
			t.Errorf("left after down: docker %s: %s %v", what, out, err)
		}
	}
}
