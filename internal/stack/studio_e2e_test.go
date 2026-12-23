package stack

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"github.com/chtcngz/rihtim/internal/generate"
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

func TestStudioLive(t *testing.T) {
	for _, image := range []string{"node:22-bookworm-slim", "docker:27-cli", "traefik:v3.6", "jaegertracing/all-in-one:1.76.0"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	port := func() int {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	web, dash := port(), port()
	ide, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ide.Close()
	ideServer := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "IDE") }), ReadHeaderTimeout: time.Second}
	go ideServer.Serve(ide)
	defer ideServer.Close()
	root := t.TempDir()
	project := fmt.Sprintf("studio-live-%d-%d", os.Getpid(), time.Now().UnixNano())
	cfg := fmt.Sprintf(`project: %s
gateway:
  port: %d
  dashboard_port: %d
services:
  api:
    image: node:22-bookworm-slim
    port: 3000
    route: /base
    compose:
      command: ["node","-e","require('http').createServer((q,s)=>{s.setHeader('content-type','application/json');s.end(JSON.stringify({path:q.url,secret:'redact'}))}).listen(3000)"]
  laptop:
    image: node:22-bookworm-slim
    port: 3000
    local_port: %d
    switch: false
  other:
    image: node:22-bookworm-slim
    port: 3000
    compose:
      command: ["node","-e","require('http').createServer((q,s)=>s.end('alternate')).listen(3000)"]
`, project, web, dash, ide.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	t.Cleanup(func() {
		cmd := exec.Command("docker", "compose", "-p", project, "-f", generate.FilesOf(root).Compose, "down", "-v", "--remove-orphans", "-t", "1")
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Error(e, string(b))
		}
	})
	var log strings.Builder
	if err = s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	p := generate.StudioPolicy{Access: true, Trace: true}
	for _, mode := range []string{"docker", "inspect", "chaos", "mock", "mirror", "split"} {
		r := generate.StudioRule{Name: mode, Path: "/" + mode, Mode: mode, Target: "api", Secondary: "other", Priority: 1000, Seconds: 120, Status: 503, Percent: 50, Method: "GET"}
		switch mode {
		case "chaos":
			r.Percent = 100
		case "mock":
			r.Status = 201
			r.Body = `{"mock":true}`
		case "docker":
			r.Strip = true
			r.Origin = "http://localhost:5000"
			r.Rate = 10
		}
		p.Rules = append(p.Rules, r)
	}
	p.Rules = append(p.Rules,
		generate.StudioRule{Name: "debug", Path: "/base", Priority: 2000, Header: "X-Debug", Value: "yes", Target: "laptop", Mode: "ide"},
		generate.StudioRule{Name: "secure", Path: "/tls", Priority: 1000, Host: "test.localhost", Target: "api", Mode: "docker", TLS: true},
		generate.StudioRule{Name: "short", Path: "/short", Priority: 1000, Mode: "mock", Seconds: 14, Status: 202},
	)
	if err = s.SaveStudio(ctx, 0, p); err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 3 * time.Second}
	request := func(path string) (int, string) {
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d%s", web, path), nil)
		req.Header.Set("Origin", "http://localhost:5000")
		if path == "/base/ide" {
			req.Header.Set("X-Debug", "yes")
		}
		resp, e := client.Do(req)
		if e != nil {
			return 0, e.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if path == "/docker/test" && resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5000" {
			return 0, "no CORS"
		}
		return resp.StatusCode, string(b)
	}
	for _, tc := range []struct {
		path   string
		status int
		want   string
	}{{"/mock", 201, "mock"}, {"/docker/test", 200, "\"/test\""}, {"/chaos", 503, ""}, {"/inspect", 200, "redact"}, {"/mirror", 200, "redact"}, {"/split", 200, ""}} {
		for i := 0; ; i++ {
			code, b := request(tc.path)
			if code == tc.status && strings.Contains(b, tc.want) {
				break
			}
			if i >= 15 {
				t.Fatalf("%s: %d %s", tc.path, code, b)
			}
			time.Sleep(400 * time.Millisecond)
		}
	}
	if code, b := request("/base/ide"); code != 200 || b != "IDE" {
		t.Fatalf("IDE %d %s", code, b)
	}
	if code, b := request("/base/docker"); code != 200 || !strings.Contains(b, "redact") {
		t.Fatalf("Docker %d %s", code, b)
	}
	cert, err := os.ReadFile(filepath.Join(filepath.Dir(generate.FilesOf(root).Traefik), "studio.crt"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(cert)
	secure := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "test.localhost"}}}
	req, _ := http.NewRequest("GET", fmt.Sprintf("https://127.0.0.1:%d/tls", web), nil)
	req.Host = "test.localhost"
	tlsResponse, err := secure.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	tlsResponse.Body.Close()
	if tlsResponse.StatusCode != 200 {
		t.Fatal(tlsResponse.Status)
	}
	if code, _ := request("/short"); code != 202 {
		t.Fatal("short mock not active", code)
	}
	events, err := s.StudioEvents(ctx, false)
	if err != nil || !strings.Contains(events, "[redacted]") || strings.Contains(events, "\"redact\"") {
		t.Fatal(events, err)
	}
	addr, err := s.StudioTracePort(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		res, e := client.Get("http://" + addr + "/api/traces?service=" + project + "-gateway")
		if e == nil {
			var traces struct{ Data []json.RawMessage }
			json.NewDecoder(res.Body).Decode(&traces)
			res.Body.Close()
			if len(traces.Data) > 0 {
				break
			}
		}
		if i == 30 {
			t.Fatal("no Jaeger traces", e)
		}
		time.Sleep(500 * time.Millisecond)
	}
	for i := 0; ; i++ {
		if code, _ := request("/short"); code == 404 {
			break
		}
		if i == 40 {
			t.Fatal("expired mock still intercepts traffic")
		}
		time.Sleep(500 * time.Millisecond)
	}
	settings, err := s.StudioSettings()
	if err != nil {
		t.Fatal(err)
	}
	broken := p
	broken.Rules = append([]generate.StudioRule{}, p.Rules...)
	broken.Rules[0].Chain = "missing@file"
	if err = s.SaveStudio(ctx, settings.Store.Revision, broken); err == nil || !strings.Contains(err.Error(), "restored") {
		t.Fatalf("expected rollback, got %v", err)
	}
	if code, _ := request("/docker/test"); code != 200 {
		t.Fatal("rollback failed", code)
	}
	if err = s.SaveStudio(ctx, settings.Store.Revision, generate.StudioPolicy{}); err != nil {
		if output, e := exec.Command("docker", "logs", "--tail", "10", project+"-gateway-1").CombinedOutput(); e == nil {
			t.Log(string(output))
		}
		t.Fatal(err)
	}
	// The history says when each of its settings was applied.
	after, err := s.StudioSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Store.History[0].RevisionID; got == 0 || got != settings.Store.Revision {
		t.Fatalf("history entry of revision %d says %d", settings.Store.Revision, got)
	}
}
