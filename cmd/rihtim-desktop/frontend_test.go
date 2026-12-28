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
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/pageprobe"
	"github.com/chtcngz/rihtim/internal/perf"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

func frontendWorkspace(t *testing.T, files map[string]string) *App {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{ctx: t.Context(), contexts: docker.DefaultManager(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	t.Cleanup(a.spring.Close)
	t.Cleanup(a.browser.Close)
	return a
}

// What the tab says of a service that has nothing to collect from now.
func TestFrontendApp(t *testing.T) {
	a := frontendWorkspace(t, map[string]string{
		"rihtim.yaml":       "project: rihtim-frontend-test\nservices:\n  shop:\n    build: {context: shop, dockerfile: Dockerfile}\n    port: 80\n    route: /\n  api:\n    build: {context: api, dockerfile: Dockerfile}\n    port: 80\n",
		"shop/package.json": `{"dependencies":{"vue":"3"}}`, "shop/Dockerfile": "FROM x", "api/package.json": `{"dependencies":{"express":"5"}}`, "api/Dockerfile": "FROM x",
	})
	root := a.stack.Root
	if app, err := a.FrontendApp(root, "shop"); err != nil || !app.Page || app.Framework != "Vue" || app.Why != "stopped" || !strings.HasPrefix(app.URL, "http://localhost") {
		t.Errorf("%+v %v", app, err)
	}
	if app, err := a.FrontendApp(root, "api"); err != nil || app.Page {
		t.Errorf("%+v %v", app, err)
	}
	if _, err := a.FrontendApp(root, "gone"); err == nil {
		t.Error("a service there is not")
	}
	if _, err := a.FrontendCollect(root, "shop", true); err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Error(err)
	}
	if _, err := a.FrontendCheck(root, "shop"); err == nil {
		t.Error("a page that does not run is checked")
	}
	if v, err := a.FrontendSeen(root, "shop"); err != nil || v.On || v.Problems == nil {
		t.Errorf("%+v %v", v, err)
	}
	if v, err := a.FrontendClear(root, "shop"); err != nil || v.On {
		t.Errorf("%+v %v", v, err)
	}
	a.FrontendRebuilt(root, "shop")
	if _, err := a.FrontendSeen("/another", "shop"); err == nil {
		t.Error("another workspace's")
	}
}

// With the real gateway and switch: the page at its usual address gets the script, what it tells is
// listed with the source's line, and it answers all along, also while the collecting ends.
func TestE2EFrontendErrors(t *testing.T) {
	a := frontendWorkspace(t, nil)
	if a.contexts.ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	for _, image := range []string{"nginx:1.27-alpine", "docker:27-cli", "traefik:v3.6"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	var err error
	if a.explorers, err = explorer.NewManager(a.explorerEngine); err != nil {
		t.Fatal(err)
	}
	if _, err := a.relayImage(t.Context()); err != nil {
		t.Skip("built without the relay: ", err)
	}
	port := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	web, project := port(), fmt.Sprintf("frontend-%d", time.Now().UnixNano())
	read := func(name string) string {
		data, err := os.ReadFile("../../internal/browser/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	explorers := a.explorers
	a = frontendWorkspace(t, map[string]string{
		"docker-compose.yml": "services:\n  shop:\n    image: nginx:1.27-alpine\n    volumes: [\"./site:/usr/share/nginx/html:ro\"]\n",
		"rihtim.yaml":        fmt.Sprintf("project: %s\ncompose: {files: [docker-compose.yml]}\ngateway: {port: %d, dashboard_port: %d}\nservices:\n  shop: {port: 80, route: /shop}\n", project, web, port()),
		"site/index.html":    "<!doctype html><head><script src=\"/shop/vite.js\"></script></head>", "site/vite.js": read("vite.js"), "site/vite.js.map": read("vite.js.map"),
	})
	a.explorers = explorers
	root := a.stack.Root
	t.Cleanup(func() { // after a.browser is closed
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	t.Cleanup(func() {
		ids, _ := exec.Command("docker", "ps", "-aq", "--filter", "label=rihtim.standin.project="+project).Output()
		if f := strings.Fields(string(ids)); len(f) > 0 {
			_ = exec.Command("docker", append([]string{"rm", "-f"}, f...)...).Run()
		}
	})
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	at := fmt.Sprintf("http://localhost:%d", web)
	page := func() (int, string) {
		req, _ := http.NewRequest(http.MethodGet, at+"/shop/", nil)
		req.Header.Set("Accept", "text/html")
		resp, err := client.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	const script = "/shop/__rihtim/browser.js"
	wait := func(what string, ok func(int, string) bool) {
		t.Helper()
		var code int
		var body string
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if code, body = page(); ok(code, body) {
				return
			}
		}
		t.Fatalf("%s: %d %s", what, code, body)
	}
	wait("the page", func(code int, _ string) bool { return code == 200 })

	if app, err := a.FrontendApp(root, "shop"); err != nil || !app.Page || app.Why != "" || app.URL != at+"/shop/" {
		t.Fatalf("%+v %v", app, err)
	}
	checks, err := a.FrontendCheck(root, "shop")
	if err != nil || checks.Scripts != 1 || checks.Dev || checks.Root != "/shop/" && checks.Root != "/" || len(checks.List) == 0 {
		t.Errorf("%+v %v", checks, err)
	}
	if v, err := a.FrontendCollect(root, "shop", true); err != nil || !v.On {
		t.Fatal(v, err)
	}
	if code, body := page(); code != 200 || !strings.Contains(body, script) {
		t.Fatalf("a page opened right after has no script: %d %s", code, body)
	}
	report, _ := json.Marshal(pageprobe.Batch{Origin: at, Page: "/shop/", Reports: []pageprobe.Report{{Kind: "page"},
		{Kind: "error", Text: "TypeError: x", Stack: "at c (" + at + "/shop/vite.js:1:740)", Count: 2}}})
	resp, err := client.Post(at+"/shop/__rihtim/browser", "text/plain", strings.NewReader(string(report)))
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatal(resp, err)
	}
	resp.Body.Close()
	var v FrontendView
	for end := time.Now().Add(20 * time.Second); len(v.Problems) == 0 && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if v, err = a.FrontendSeen(root, "shop"); err != nil {
			t.Fatal(err)
		}
	}
	if len(v.Problems) != 1 || v.Problems[0].Count != 2 || len(v.Problems[0].Places) != 1 || v.Problems[0].Places[0].File != "src/cart.js" || v.Problems[0].Places[0].Line != 3 {
		t.Errorf("%+v", v)
	}
	if v, err := a.FrontendCollect(root, "shop", false); err != nil || v.On {
		t.Error(v, err)
	}
	wait("the page as it was", func(code int, body string) bool {
		if code != 200 {
			t.Errorf("no page while it ends: %d %s", code, body)
		}
		return !strings.Contains(body, script)
	})
}

func TestWhomARequestGoesTo(t *testing.T) {
	to := leads(map[string]string{"/": "web", "/api": "api", "/api/v2/": "next", "/shop": "shop"})
	for path, want := range map[string]string{"/": "web", "/x": "web", "/api": "api", "/api/orders/1": "api", "/apix": "web", "/api/v2/x": "next", "/shop/a.js": "shop", "": ""} {
		if got := to(path); got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
	if got := leads(map[string]string{"/api": "api"})("/x"); got != "" {
		t.Error(got)
	}
}

func TestTheQueryBehindARequest(t *testing.T) {
	op := func(pid int, who, state string, ms int64, by ...int) perf.Op {
		return perf.Op{PID: pid, Who: who, State: state, QueryMS: ms, Query: fmt.Sprint("q", pid), By: by}
	}
	servers := []PerfServer{{Service: "db", View: perf.View{Ops: []perf.Op{
		op(1, "api", perf.Running, 90_000), op(2, "api", perf.Running, 200), op(3, "api", perf.Open, 300), op(4, "jobs", perf.Running, 400)}}},
		{Service: "db2", View: perf.View{Ops: []perf.Op{op(5, "api", perf.Waiting, 350, 6), op(6, "jobs", perf.Left, 9000)}}}}
	// The one of 90 s was there before the request, and an open transaction runs nothing.
	if b := behind(servers, "api", time.Second); b == nil || b.Query != "q5" || b.DB != "db2" || !b.Lock || b.By != "jobs" {
		t.Errorf("%+v", b)
	}
	if b := behind(servers[:1], "api", time.Second); b == nil || b.Query != "q2" || b.Lock {
		t.Errorf("%+v", b)
	}
	if b := behind(servers, "web", time.Second); b != nil {
		t.Errorf("%+v", b)
	}
}

func TestTheTextForAnAIHasNobodysNames(t *testing.T) {
	a := frontendWorkspace(t, nil)
	if _, err := a.FrontendHide("x", nil); err == nil {
		t.Error("given without stand-ins")
	}
	a.diag.names = anon.With([]byte("key"))
	a.settings.HiddenWords = []string{"bereket"} // as kept: nothing is saved
	got, err := a.FrontendHide("src/cart.js:6 fetch(\"https://pay.firma.com.tr/x?token=abc123def456\") Bereket ali@firma.com.tr 10.1.2.3 src/cart.js:9", []string{" bereket ", ""})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"firma", "abc123def456", "ereket", "ali@", "10.1.2.3"} {
		if strings.Contains(got, w) {
			t.Errorf("%s is in %s", w, got)
		}
	}
	if !strings.Contains(got, "src/cart.js:6") || !strings.Contains(got, "src/cart.js:9") {
		t.Error("the places are gone: " + got)
	}
	const code = "    src/cart.js:6  cart.push({ name: item.ad, no: u.no }); // ask firma.no, or\n    src/App.vue:9  {{ u.ad }} <a :id=\"u.no\">firma.no</a> see firma.ad, too\n"
	got, err = a.FrontendHide(code+"see firma.no, or (firma.no)", nil)
	if err != nil || strings.Contains(got, "firma") || !strings.Contains(got, "name: item.ad, no: u.no }") || !strings.Contains(got, "{{ u.ad }} <a :id=\"u.no\">") {
		t.Error(got, err)
	}
	// One finding's Copy names no words: those kept go on.
	if got, err = a.FrontendHide("order of Bereket", nil); err != nil || strings.Contains(got, "ereket") || len(a.settings.HiddenWords) != 1 {
		t.Error(got, err, a.settings.HiddenWords)
	}
}
