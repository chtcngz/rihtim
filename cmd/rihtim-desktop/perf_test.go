package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/perf"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestTrafficSums(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	name := func(addr string) string { return strings.TrimSuffix(addr, ":80") }
	at := func(ago time.Duration, addr string, ms float64) StudioRequest {
		return StudioRequest{StartUTC: now.Add(-ago), ServiceAddr: addr, DurationMS: ms}
	}
	w := traffic{from: now.Add(-time.Minute)}
	w.add(StudioSample{Cursor: "c1", Requests: []StudioRequest{at(70*time.Second, "orders:80", 900), at(30*time.Second, "orders:80", 10), at(20*time.Second, "", 5)}}, false, name)
	w.add(StudioSample{Requests: []StudioRequest{at(time.Second, "orders:80", 30), at(time.Second, "mail:80", 7)}}, false, name)
	got := w.sums(now)
	if len(got) != 2 || got["orders"] != (PerfRequests{2, 20}) || got["mail"] != (PerfRequests{1, 7}) || w.cursor != "c1" || !w.logs {
		t.Errorf("%+v %+v", got, w)
	}
	// Cut off: the rate is of the time that was read, not of the whole minute.
	many := StudioSample{}
	for i := range 100 {
		many.Requests = append(many.Requests, at(6*time.Second-time.Duration(i)*time.Millisecond, "orders:80", 1))
	}
	w.add(many, true, name)
	if got := w.sums(now)["orders"]; math.Abs(got.PerMinute-1010) > 1 {
		t.Errorf("%+v", got)
	}
	if got := w.sums(now.Add(2 * time.Minute)); len(got) != 0 {
		t.Error("old ones are counted:", got)
	}
}

func TestServedBy(t *testing.T) {
	addresses := map[string]perf.Peer{"172.18.0.4": {Name: "orders", Kind: perf.Service}, "172.18.0.9": {Name: "x-1", Kind: perf.Other}}
	ports := map[string]string{"8081": "payments"}
	for addr, want := range map[string]string{"172.18.0.4:80": "orders", "stock:80": "stock-api", "host.docker.internal:8081": "payments", "172.18.0.9:8081": "", "": "", "1.2.3.4:9": ""} {
		if got := servedBy(addr, addresses, map[string]string{"stock": "stock-api"}, ports); got != want {
			t.Errorf("servedBy(%q) = %q, want %q", addr, got, want)
		}
	}
}

func TestIsPostgres(t *testing.T) {
	good := docker.Container{Project: "shop", Service: "db", State: "running", ExplorerType: "postgres", Image: "postgres:17"}
	if !isPostgres(good, "shop") || isPostgres(good, "other") {
		t.Error("the workspace's own server")
	}
	for name, change := range map[string]func(*docker.Container){
		"stopped": func(c *docker.Container) { c.State = "exited" }, "redis": func(c *docker.Container) { c.ExplorerType = "redis" },
		"a pooler": func(c *docker.Container) { c.Image = "edoburu/PgBouncer:1" }, "one-off": func(c *docker.Container) { c.Labels = map[string]string{"com.docker.compose.oneoff": "True"} },
	} {
		c := good
		if change(&c); isPostgres(c, "shop") {
			t.Error(name)
		}
	}
}

func perfWorkspace(t *testing.T, yaml string) (*App, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return &App{ctx: t.Context(), contexts: docker.DefaultManager(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}, root
}

// A service that is stopped now is counted among those that use an account, as what it asked is in the sums.
func TestMayUse(t *testing.T) {
	_, root := perfWorkspace(t, `project: shop
services:
  db: {image: "postgres:17", port: 5432}
  orders: {image: x, env: {DB: "postgres://shop:pw@db:5432/shop"}}
  report: {image: x, env: {DB_HOST: "db:5432", DB_USER: shop}}
  stock: {image: x, env: {DB: "postgres://stock:pw@db:5432/shop"}}
  mail: {image: x, env: {NAME: shop}}
  file: {image: x, env: {DB_HOST: "db:5432"}}
  pool: {image: "edoburu/pgbouncer:1", env: {DB_HOST: "db:5432", DB_USER: shop}}
`)
	c, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	account := perf.Account{User: "shop", Database: "shop"}
	o := perf.Owners{}
	o.Add(account, "orders", perf.Service)
	mayUse(o, c, state.State{}, "db")
	if s := o.Of("orders"); s.Exact || !slices.Equal(s.With, []string{"file", "report"}) {
		t.Errorf("%+v", s)
	}
}

func TestPerfOfAnotherWorkspace(t *testing.T) {
	a, _ := perfWorkspace(t, "project: shop\nservices: {}\n")
	if _, err := a.PerfRead(t.TempDir(), false); err == nil {
		t.Error("another workspace is read")
	}
	a.perf.of("/a").logins["x"] = perf.Login{}
	if len(a.perf.of("/a").logins) != 1 || len(a.perf.of("/b").logins) != 0 {
		t.Error("what was known of one workspace is taken for another's")
	}
}

// A workspace in Docker: each connection and request goes to its own service, and the query statistics
// are turned on and off as the window does it.
func TestE2EPerf(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	for _, image := range []string{"postgres:17-alpine", "traefik:v3.6"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			if out, err := exec.Command("docker", "pull", "-q", image).CombinedOutput(); err != nil {
				t.Skipf("no %s: %s", image, out)
			}
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	web := l.Addr().(*net.TCPAddr).Port
	l.Close()
	project := fmt.Sprintf("rihtim-perf-%d-%d", os.Getpid(), time.Now().UnixNano()%1e6)
	root := t.TempDir()
	// Clients of the server's own image: each runs one query for as long as the test goes on.
	client := func(name, user, query, more string) string {
		return fmt.Sprintf("  %s:\n    image: postgres:17-alpine\n    env: {PGHOST: db, PGUSER: %s, PGPASSWORD: x, PGDATABASE: shop}\n%s    compose: {init: true, entrypoint: [sh, -c, %q]}\n",
			name, user, more, `until psql -Xqc "`+query+`"; do sleep 1; done; exec sleep 600`)
	}
	yaml := fmt.Sprintf("project: %s\ngateway: {port: %d, dashboard_port: 0}\nservices:\n  db:\n    image: postgres:17-alpine\n    port: 5432\n    env: {POSTGRES_USER: shop, POSTGRES_PASSWORD: x, POSTGRES_DB: shop}\n    compose: {volumes: [\"./init.sql:/docker-entrypoint-initdb.d/init.sql:ro\"]}\n", project, web) +
		client("orders", "shop", "select pg_sleep(600), 'gizli'", "") + client("reports", "shop", "select pg_sleep(600)", "") +
		client("mail", "mail", "select count(*) from generate_series(1, 777), pg_sleep(1); select pg_sleep(600)", "") +
		"  page:\n    image: postgres:17-alpine\n    port: 80\n    route: /page\n    compose: {init: true, entrypoint: [sh, -c, \"while true; do printf 'HTTP/1.1 200 OK\\\\r\\\\nContent-Length: 2\\\\r\\\\nConnection: close\\\\r\\\\n\\\\r\\\\nok' | nc -l -p 80; done\"]}\n"
	for name, text := range map[string]string{"rihtim.yaml": yaml, "init.sql": "create role mail login password 'x';\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	contexts := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	t.Cleanup(contexts.Close)
	a := &App{ctx: t.Context(), stack: s, contexts: contexts, tasks: map[string]*task{}}
	if a.explorers, err = explorer.NewManager(a.explorerEngine); err != nil {
		t.Fatal(err)
	}
	docker.SetExplorerDetector(a.explorers.Detect)
	t.Cleanup(func() {
		docker.SetExplorerDetector(nil)
		if out, err := exec.Command("docker", "compose", "-p", project, "down", "-v", "--remove-orphans", "-t", "1").CombinedOutput(); err != nil {
			t.Error(err, string(out))
		}
	})
	var log strings.Builder
	if err := s.Up(t.Context(), &log); err != nil {
		t.Fatal(err, log.String())
	}
	if err := a.StudioApply(StudioScope{Root: s.Root, Project: project, Context: docker.ContextLocal}, 0, generate.StudioPolicy{Access: true}); err != nil {
		t.Fatal(err)
	}

	var v PerfView
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(300 * time.Millisecond) {
			if v, err = a.PerfRead(s.Root, false); err == nil && ok() {
				return
			}
			if time.Now().After(end) {
				out, _ := exec.Command("docker", "compose", "-p", project, "logs", "--tail", "5").CombinedOutput()
				t.Fatalf("%s: %+v %v\n%s", what, v, err, out)
			}
		}
	}
	groups := func() map[string]perf.Group {
		out := map[string]perf.Group{}
		for _, g := range v.Servers[0].Groups {
			out[g.Name] = g
		}
		return out
	}
	until("the three clients", func() bool {
		if len(v.Servers) != 1 || v.Servers[0].Error != "" {
			return false
		}
		g := groups()
		return g["orders"].Active == 1 && g["reports"].Active == 1 && g["mail"].Active == 1
	})
	db := v.Servers[0]
	if db.Service != "db" || db.Total != 3 || db.Max != 100 || db.Version != "17" || db.Limited || db.Statistics != "off" {
		t.Errorf("%+v", db)
	}
	// Containers that started after the addresses were read are still told by their names.
	scope, server, login, err := a.perfServer(t.Context(), s.Root, db.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := perf.Read(t.Context(), scope.cl.ExecOutputAPI, login)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range perf.Look(got, scope.who(t.Context(), map[string]perf.Peer{}, server, got), false).Groups {
		if g.Kind != perf.Service || g.Name == "" {
			t.Errorf("not told whose: %+v", g)
		}
	}
	if b, _ := json.Marshal(v); strings.Contains(string(b), "gizli") {
		t.Error("a value crossed the bridge")
	}
	if with, err := a.PerfRead(s.Root, true); err != nil || !strings.Contains(fmt.Sprintf("%+v", with), "gizli") {
		t.Error("the values are not shown when they are asked for:", err)
	}

	// All that were answered: the page's server is away for a moment after each, and the gateway's own
	// answer then (502) is one of its requests too.
	sent := 0
	until("the requests", func() bool {
		if resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/page", web)); err == nil {
			resp.Body.Close()
			sent++
			if resp.StatusCode != 200 {
				t.Log("answered with ", resp.StatusCode)
			}
		}
		return v.Traffic == "on" && v.Requests["page"].PerMinute >= 3
	})
	if got := v.Requests["page"]; len(v.Requests) != 1 || got.PerMinute > float64(sent) || got.MeanMS <= 0 {
		t.Errorf("%+v of %d", v.Requests, sent)
	}

	turn := func(on bool) {
		t.Helper()
		id, err := a.PerfStatistics(s.Root, db.ID, on)
		if err != nil {
			t.Fatal(err)
		}
		a.working.Wait()
		if e := a.tasks[id].Error; e != "" {
			t.Fatal(e, a.tasks[id].out)
		}
	}
	if top, err := a.PerfTop(s.Root, db.ID, ""); err != nil || top.Statistics != "off" || top.Refused != "" || top.CanTurnOff || len(top.Rows) != 0 {
		t.Errorf("%+v %v", top, err)
	}
	turn(true)
	// They ended with the restart and connect again by themselves.
	until("the clients again", func() bool {
		g := groups()
		return g["orders"].Active == 1 && g["reports"].Active == 1 && g["mail"].Active == 1 && v.Servers[0].Statistics == "on"
	})
	var mail PerfTop
	until("the query of its own user", func() bool {
		if mail, err = a.PerfTop(s.Root, db.ID, "mail"); err != nil {
			t.Fatal(err)
		}
		return len(mail.Rows) > 0
	})
	if !mail.Split.Exact || mail.Split.By != "user" || !strings.Contains(mail.Rows[0].Query, "generate_series($1, $2)") || mail.Rows[0].Service != "mail" || mail.Since == "" || !mail.CanTurnOff {
		t.Errorf("%+v", mail)
	}
	if orders, err := a.PerfTop(s.Root, db.ID, "orders"); err != nil || orders.Split.Exact || !slices.Equal(orders.Split.With, []string{"reports"}) || len(orders.Rows) != 0 {
		t.Errorf("one that shares its user: %+v %v", orders, err)
	}
	if err := a.PerfReset(s.Root, db.ID); err != nil {
		t.Error(err)
	}
	if top, err := a.PerfTop(s.Root, db.ID, "mail"); err != nil || len(top.Rows) != 0 {
		t.Errorf("after a reset: %+v %v", top, err)
	}
	turn(false)
	if v, err = a.PerfRead(s.Root, false); err != nil || v.Servers[0].Statistics != "off" {
		t.Errorf("%+v %v", v, err)
	}
	if _, err := a.PerfTop(s.Root, "gone", ""); err == nil {
		t.Error("a server that is not there is read")
	}
}

// The window reads this all the time: it only looks, and an engine that sleeps has no server that runs.
func TestPerfReadOfAnEngineThatSleeps(t *testing.T) {
	uses := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(run.LookHeader) == "" {
			uses++
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, `{"message":%q}`, run.AsleepText)
	}))
	t.Cleanup(srv.Close)
	mgr := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	c, err := mgr.Upsert(docker.DockerContext{Name: "fake", Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Switch(c.ID); err != nil {
		t.Fatal(err)
	}
	a, root := perfWorkspace(t, "project: shop\nservices:\n  db: {image: \"postgres:17\"}\n")
	a.contexts = mgr
	if v, err := a.PerfRead(root, false); err != nil || len(v.Servers) != 0 || uses != 0 {
		t.Errorf("%+v %v, %d uses", v, err, uses)
	}
}

func TestSlowDocker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	cl := docker.NewClient(docker.DockerContext{ID: "slow", Type: docker.ContextTCP, Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://")})
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := running(ctx, cl)
	if got := slowDocker(err); got == nil || !strings.HasPrefix(got.Error(), "Docker is slow to answer") {
		t.Errorf("slowDocker(%v) = %v", err, got)
	}
	other := errors.New("permission denied")
	if slowDocker(other) != other || slowDocker(nil) != nil {
		t.Error("another error, or none, is changed")
	}
}
