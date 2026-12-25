package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/stack"
)

// What Studio shows against what really happened, on a whole workspace: with a gateway, a switch
// and a service on the host.
func TestStudioAccuracyLive(t *testing.T) {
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
	web, dash, local := port(), port(), port()
	project := fmt.Sprintf("studio-accuracy-%d-%d", os.Getpid(), time.Now().UnixNano())
	root := t.TempDir()
	// 1250 ms for a slow one, of which 1200 are asked for below: Node's timers can end a little early.
	const server = `["node","-e","require('http').createServer((q,s)=>setTimeout(()=>s.end(q.url),q.url.includes('slow')?1250:q.url.includes('hang')?6000:0)).listen(3000)"]`
	cfg := fmt.Sprintf(`project: %s
gateway:
  port: %d
  dashboard_port: %d
  static:
    accessLog:
      fields: {headers: {defaultMode: keep}}
    serversTransport:
      forwardingTimeouts: {responseHeaderTimeout: 2s}
    providers: {file: {directory: /etc/traefik/dynamic}}
  compose: {volumes: ["./dynamic:/etc/traefik/dynamic:ro"]}
switch: {stop_timeout: 1}
services:
  api:
    image: node:22-bookworm-slim
    port: 3000
    local_port: %d
    route: /api
    switch: true
    compose: {command: %s}
  echo:
    image: node:22-bookworm-slim
    port: 3000
    compose: {command: %s}
  dead:
    image: node:22-bookworm-slim
    port: 3999 # nothing listens there
    compose: {command: %s}
`, project, web, dash, local, server, server, server)
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	// The project's own middleware. From a file: Traefik's Docker provider starts its scan over at
	// each Docker event, so on a busy engine one from a label can take long to be there.
	if err := os.Mkdir(filepath.Join(root, "dynamic"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dynamic", "retry.yml"), []byte("http: {middlewares: {again: {retry: {attempts: 3}}}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	contexts := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	t.Cleanup(contexts.Close)
	a := &App{ctx: ctx, stack: s, contexts: contexts}
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	scope := StudioScope{Root: s.Root, Project: project, Context: docker.ContextLocal}
	const mockSeconds = 25
	if err := a.StudioApply(scope, 0, generate.StudioPolicy{Access: true, Rules: []generate.StudioRule{
		{Name: "low", Path: "/order", Mode: "docker", Target: "echo", Priority: 100, Strip: true, AddPrefix: "/v2"},
		{Name: "high", Path: "/order/new", Mode: "docker", Target: "echo", Priority: 200, ReplacePath: "/new", AddPrefix: "/v2"},
		{Name: "secure", Path: "/tls", Host: "a.localhost", Mode: "docker", Target: "echo", Priority: 300, TLS: true},
		{Name: "rate", Path: "/rate", Mode: "docker", Target: "echo", Priority: 100, Rate: 1},
		{Name: "echo", Path: "/echo", Mode: "docker", Target: "echo", Priority: 100},
		{Name: "bare", Path: "/bare", Mode: "split", Target: "echo", Secondary: "dead", Percent: 50, Priority: 100},
		{Name: "retry", Path: "/retry", Mode: "split", Target: "echo", Secondary: "dead", Percent: 50, Priority: 100, Chain: "again@file"},
		{Name: "mock", Path: "/mock", Mode: "mock", Status: 202, Seconds: mockSeconds, Priority: 100},
	}}); err != nil {
		t.Fatal(err)
	}
	applied := time.Now()

	base := fmt.Sprintf("http://127.0.0.1:%d", web)
	send := func(ctx context.Context, path string) (int, string) {
		req, _ := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		req.Header.Set("Authorization", "Bearer LEAKED")
		req.Header.Set("Cookie", "session=LEAKED")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(45 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timeout: ", what)
			}
		}
	}
	until("api", func() bool { code, _ := send(ctx, "/api/ready"); return code == 200 })
	until("echo", func() bool { code, _ := send(ctx, "/echo/ready"); return code == 200 })

	// Read as the window does: from the cursor, entries counted by their id.
	var rows []StudioRequest
	var gateway, cursor string
	have := map[string]int{}
	poll := func() {
		t.Helper()
		sample, err := a.TraefikTraffic(s.Root, project, docker.ContextLocal, gateway, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(sample); strings.Contains(string(b), "LEAKED") {
			t.Fatal("a header or query value crossed the bridge")
		}
		batch := map[string]int{}
		for _, r := range sample.Requests {
			if batch[r.LogID]++; batch[r.LogID] > have[r.LogID] {
				have[r.LogID]++
				rows = append(rows, r)
			}
		}
		gateway, cursor = sample.Gateway, sample.Cursor
	}
	find := func(prefix string) (out []StudioRequest) {
		for _, r := range rows {
			if strings.HasPrefix(r.RequestPath, prefix) {
				out = append(out, r)
			}
		}
		return out
	}
	seen := func(prefix string, n int) []StudioRequest {
		t.Helper()
		until(fmt.Sprint(n, " of ", prefix), func() bool { poll(); return len(find(prefix)) >= n })
		return find(prefix)
	}

	// The live routes are those asked for.
	routers := map[string]struct {
		Status, Provider string
		Priority         int
		TLS              *struct{}
		Middlewares      []string
	}{}
	var list []json.RawMessage
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/http/routers", dash))
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range list {
		var name struct{ Name string }
		json.Unmarshal(raw, &name)
		r := routers[name.Name]
		json.Unmarshal(raw, &r)
		routers[name.Name] = r
	}
	for name, want := range map[string]struct {
		priority int
		tls      bool
		chain    string
	}{"low": {100, false, "strip add"}, "high": {200, false, "replace add"}, "secure": {300, true, ""}} {
		r := routers["studio-"+name+"@file"]
		var chain []string
		for _, m := range r.Middlewares {
			m = strings.TrimSuffix(m, "@file")
			chain = append(chain, m[strings.LastIndex(m, "-")+1:])
		}
		if r.Status != "enabled" || r.Provider != "file" || r.Priority != want.priority || (r.TLS != nil) != want.tls || strings.Join(chain, " ") != want.chain {
			t.Errorf("%s in Traefik: %+v", name, r)
		}
	}
	for path, want := range map[string]string{"/order/a": "/v2/a", "/order/new/a": "/v2/new"} {
		if _, body := send(ctx, path); body != want {
			t.Errorf("%s reached the service as %q, want %q", path, body, want)
		}
	}

	// Requests made at once to one address are that many rows.
	var wg sync.WaitGroup
	for range 25 {
		wg.Go(func() {
			if code, body := send(ctx, "/echo/same?token=LEAKED"); code != 200 {
				t.Error(code, body)
			}
		})
	}
	wg.Wait()
	seen("/echo/same", 25)
	poll()
	if n := len(find("/echo/same")); n != 25 {
		t.Errorf("25 equal requests are %d rows", n)
	}

	// A gateway's own answer has no origin status.
	limited := 0
	for range 6 {
		if code, _ := send(ctx, "/rate/x"); code == 429 {
			limited++
		}
	}
	got := 0
	for _, r := range seen("/rate/x", 6) {
		if r.DownstreamStatus == 429 {
			got++
			if r.OriginStatus != 0 {
				t.Errorf("a refused request has origin status %d", r.OriginStatus)
			}
		}
	}
	if limited == 0 || got != limited {
		t.Errorf("clients got %d × 429, Studio shows %d", limited, got)
	}

	// Given up by the client: not a success.
	short, stop := context.WithTimeout(ctx, 300*time.Millisecond)
	send(short, "/echo/slow-aborted")
	stop()
	if r := seen("/echo/slow-aborted", 1)[0]; r.DownstreamStatus < 400 {
		t.Errorf("an aborted request is shown as %d", r.DownstreamStatus)
	}

	// The service does not answer in the gateway's time.
	if code, _ := send(ctx, "/echo/hang"); code != http.StatusGatewayTimeout {
		t.Errorf("the client got %d, want 504", code)
	}
	hang := seen("/echo/hang", 1)[0]
	t.Logf("timeout: downstream %d, origin %d, %.0f ms", hang.DownstreamStatus, hang.OriginStatus, hang.DurationMS)
	if hang.DownstreamStatus != http.StatusGatewayTimeout || (hang.OriginStatus > 0 && hang.OriginStatus < 500) || hang.DurationMS < 2000 || hang.DurationMS > 5000 {
		t.Errorf("a timed out request is shown as %+v", hang)
	}

	// Half the first attempts go to a service that is not there. With the retry middleware every
	// client is served, and Traefik logs one row for it: the last attempt, none of the failed ones.
	for path, failed := range map[string]int{"/bare/x": 5, "/retry/x": 0} {
		for range 10 {
			send(ctx, path)
		}
		n := 0
		for _, r := range seen(path, 10) {
			switch {
			case r.DownstreamStatus == 502 && r.ServiceAddr == "dead:3999":
				n++
			case r.DownstreamStatus != 200 || r.ServiceAddr != "echo:3000":
				t.Errorf("%s: %+v", path, r)
			}
		}
		if n != failed || len(find(path)) != 10 {
			t.Errorf("%s: %d of %d rows failed, want %d of 10", path, n, len(find(path)), failed)
		}
	}

	// Started first, ended last.
	wg.Go(func() { send(ctx, "/echo/slow-first") })
	time.Sleep(300 * time.Millisecond)
	send(ctx, "/echo/quick")
	wg.Wait()
	slow, quick := seen("/echo/slow-first", 1)[0], seen("/echo/quick", 1)[0]
	if !slow.StartUTC.Before(quick.StartUTC) || slow.DurationMS < 1200 || slow.DurationMS > 5000 || quick.DurationMS > 1000 {
		t.Errorf("slow %v %.1f ms, quick %v %.1f ms", slow.StartUTC, slow.DurationMS, quick.StartUTC, quick.DurationMS)
	}

	// The service moves to the host: rows from before keep where they went, the container stops.
	send(ctx, "/api/before")
	before := seen("/api/before", 1)[0]
	ide, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", local))
	if err != nil {
		t.Fatal(err)
	}
	host := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "IDE") }), ReadHeaderTimeout: time.Second}
	go host.Serve(ide)
	defer host.Close()
	until("the switch to the host", func() bool { _, body := send(ctx, "/api/moving"); return body == "IDE" })
	send(ctx, "/api/after")
	after := seen("/api/after", 1)[0]
	if before.ServiceAddr != "api:3000" || after.ServiceAddr != fmt.Sprintf("host.docker.internal:%d", local) || find("/api/before")[0] != before {
		t.Errorf("before the switch %q, after %q, now %+v", before.ServiceAddr, after.ServiceAddr, find("/api/before")[0])
	}
	until("the container to stop", func() bool {
		out, _ := exec.Command("docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=com.docker.compose.service=api").Output()
		return strings.TrimSpace(string(out)) == ""
	})

	// A new gateway: its log starts over, the ended mock does not come back.
	time.Sleep(time.Until(applied.Add((mockSeconds + 3) * time.Second)))
	old := gateway
	if out, err := exec.Command("docker", "rm", "-f", old).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if _, err := a.TraefikTraffic(s.Root, project, docker.ContextLocal, gateway, cursor); err == nil {
		t.Error("no gateway reads as no traffic")
	}
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	until("the new gateway", func() bool { code, _ := send(ctx, "/echo/anew"); return code == 200 })
	if code, _ := send(ctx, "/mock/x"); code != 404 {
		t.Errorf("the ended mock answers %d", code)
	}
	count := len(find("/echo/same"))
	seen("/echo/anew", 1)
	if gateway == old || len(find("/echo/same")) != count {
		t.Error("rows of the old gateway were read again")
	}
}
