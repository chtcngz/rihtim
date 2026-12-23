package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/stack"
)

func TestStudioE2ETraefik(t *testing.T) {
	const image = "traefik:v3.6"
	if exec.Command("docker", "image", "inspect", image).Run() != nil {
		t.Skip("local Traefik v3.6 image unavailable")
	}
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	dir := t.TempDir()
	rules := `http:
  routers:
    ok:
      rule: "PathPrefix('/ok/')"
      service: ping@internal
    bad:
      rule: "PathPrefix('/bad/')"
      service: unavailable
  services:
    unavailable:
      loadBalancer:
        servers:
          - url: http://127.0.0.1:1
`
	if err := os.WriteFile(filepath.Join(dir, "routes.yml"), []byte(strings.ReplaceAll(rules, "'", "\x60")), 0644); err != nil {
		t.Fatal(err)
	}
	project := fmt.Sprintf("studio-test-%d", time.Now().UnixNano())
	out, err := exec.Command("docker", "run", "--pull=never", "--rm", "-d", "-p", "127.0.0.1::80",
		"--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.service=gateway",
		"-v", dir+":/rules:ro", image, "--entrypoints.web.address=:80", "--providers.file.filename=/rules/routes.yml",
		"--ping.manualrouting=true", "--accesslog.format=json", "--accesslog.addinternals=true").Output()
	if err != nil {
		t.Fatal(err, string(out))
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if err := exec.Command("docker", "rm", "-f", id).Run(); err != nil {
			t.Error(err)
		}
	})
	addr, err := exec.Command("docker", "port", id, "80/tcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: time.Second}
	base := "http://" + strings.TrimSpace(string(addr))
	request := func(path string) int {
		resp, err := client.Get(base + path + "?token=SECRET")
		if err != nil {
			return 0
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := 0; request("/ok/ready") != 200; i++ {
		if i >= 50 {
			t.Fatal("gateway not ready")
		}
		time.Sleep(100 * time.Millisecond)
	}
	expected := map[string]int{}
	for i := 0; i < 100; i++ {
		prefix, status := "/ok/", 200
		if i >= 95 {
			prefix, status = "/bad/", 502
		} else if i >= 80 {
			prefix, status = "/missing/", 404
		}
		path := fmt.Sprintf("%s%d", prefix, i)
		if got := request(path); got != status {
			t.Fatalf("%s got %d want %d", path, got, status)
		}
		expected[path] = status
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	cfg := "project: " + project + "\ngateway: {kind: traefik}\nservices:\n  api: {image: example, port: 8080}\n"
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	app := App{ctx: ctx, stack: &stack.Stack{Root: root}, contexts: docker.DefaultManager()}
	for attempt := 0; ; attempt++ {
		sample, err := app.TraefikTraffic(root, project, app.contexts.ActiveID(), "", "")
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, r := range sample.Requests {
			if r.RequestPath == "/ok/ready" {
				continue
			}
			if seen[r.RequestPath] || expected[r.RequestPath] != r.DownstreamStatus {
				t.Fatal(r)
			}
			seen[r.RequestPath] = true
		}
		if len(seen) == 100 {
			if sample.Cursor == "" {
				t.Fatal("missing Docker timestamp")
			}
			for i := range 250 {
				if request(fmt.Sprintf("/ok/burst%d", i)) != 200 {
					t.Fatal(i)
				}
			}
			for j := range 30 {
				next, err := app.TraefikTraffic(root, project, app.contexts.ActiveID(), sample.Gateway, sample.Cursor)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, r := range next.Requests {
					if strings.HasPrefix(r.RequestPath, "/ok/burst") {
						n++
					}
				}
				if n == 250 {
					break
				}
				if j == 29 {
					t.Fatalf("burst got %d", n)
				}
				time.Sleep(100 * time.Millisecond)
			}
			return
		}
		if attempt >= 30 || ctx.Err() != nil {
			t.Fatalf("got %d requests, skipped %d", len(seen), sample.Skipped)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
