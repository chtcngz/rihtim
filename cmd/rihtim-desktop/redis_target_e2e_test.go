//go:build e2e

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/stack"
)

type redisTarget struct {
	t             *testing.T
	stack         *stack.Stack
	name, project string
	id, addr      string
}

func redisDocker(t *testing.T, args ...string) string {
	t.Helper()
	b, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v %s", args[0], err, b)
	}
	return strings.TrimSpace(string(b))
}

func newRedisTarget(t *testing.T, label string) *redisTarget {
	t.Helper()
	r := &redisTarget{t: t, project: fmt.Sprintf("redistarget%s%d", label, time.Now().UnixNano())}
	r.name = r.project + "-cache-1"
	root := t.TempDir()
	for name, data := range map[string]string{
		"rihtim.yaml":  "project: " + r.project + "\ncompose:\n  files: [compose.yaml]\n",
		"compose.yaml": "services:\n  cache:\n    image: redis:7-alpine\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if r.stack, err = stack.Open(root); err != nil {
		t.Fatal(err)
	}
	remove := func() { exec.Command("docker", "rm", "-fv", r.name).Run() }
	t.Cleanup(remove)
	for try := 1; ; try++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		r.addr = l.Addr().String()
		l.Close()
		out, err := r.start()
		if err == nil {
			r.ready()
			return r
		}
		remove()
		// Another process can take a free port before Docker binds it.
		if try == 5 || !strings.Contains(out, "port is already allocated") && !strings.Contains(out, "ports are not available") {
			t.Fatalf("docker run: %v %s", err, out)
		}
	}
}

// start runs a server with the same name and port every time.
func (r *redisTarget) start() (string, error) {
	b, err := exec.Command("docker", "run", "--pull=never", "-d", "--name", r.name, "-p", r.addr+":6379",
		"--label", "com.docker.compose.project="+r.project, "--label", "com.docker.compose.service=cache", "redis:7-alpine").CombinedOutput()
	r.id = strings.TrimSpace(string(b))
	return r.id, err
}

func (r *redisTarget) ready() {
	r.t.Helper()
	for range 50 {
		if b, _ := exec.Command("docker", "exec", r.name, "redis-cli", "PING").Output(); strings.TrimSpace(string(b)) == "PONG" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.t.Fatal("Redis did not start")
}

func (r *redisTarget) recreate() {
	r.t.Helper()
	redisDocker(r.t, "rm", "-fv", r.name)
	if out, err := r.start(); err != nil {
		r.t.Fatalf("docker run: %v %s", err, out)
	}
	r.ready()
}

func (r *redisTarget) cli(args ...string) string {
	r.t.Helper()
	return redisDocker(r.t, append([]string{"exec", r.name, "redis-cli", "-n", "1"}, args...)...)
}

func (r *redisTarget) want(value string) {
	r.t.Helper()
	if got := r.cli("GET", "sample"); got != value {
		r.t.Errorf("%s holds %q, want %q", r.name, got, value)
	}
	if n := r.cli("DBSIZE"); n != "1" {
		r.t.Errorf("%s has %s keys", r.name, n)
	}
}

// Same service, DB and key in two live workspaces. Only the approved, still
// open target may ever change; every value is read back with redis-cli.
func TestRedisTargetChangeE2E(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	update := explorer.RedisChange{Action: "update", Key: "sample", Value: "stale"}
	key := base64.StdEncoding.EncodeToString([]byte("sample"))
	newApp := func(s *stack.Stack) *App {
		return &App{ctx: context.Background(), contexts: docker.DefaultManager(), stack: s}
	}
	// App.open also writes user settings and needs a window, so repeat only
	// its locked section.
	switchTo := func(a *App, s *stack.Stack) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.resetRedisLocked()
		a.stack = s
	}
	read := func(t *testing.T, a *App, token string) string {
		t.Helper()
		if _, err := a.RedisRead(token, explorer.RedisQuery{DB: 1, Cursor: "0", Pattern: "*"}); err != nil {
			t.Fatal(err)
		}
		p, err := a.RedisRead(token, explorer.RedisQuery{DB: 1, Cursor: "0", Key: &key})
		if err != nil || p.Ticket == "" {
			t.Fatal("no edit grant", err)
		}
		return p.Ticket
	}
	open := func(t *testing.T, a *App, r *redisTarget) (string, string) {
		t.Helper()
		s, err := a.OpenRedisView(r.stack.Root, r.id, "cache")
		if err != nil {
			t.Fatal(err)
		}
		return s.Token, read(t, a, s.Token)
	}
	yes := func(string) bool { return true }

	t.Run("workspace", func(t *testing.T) {
		t.Parallel()
		x, y := newRedisTarget(t, "a"), newRedisTarget(t, "b")
		x.cli("SET", "sample", "from-a")
		y.cli("SET", "sample", "from-b")
		a := newApp(x.stack)
		token, ticket := open(t, a, x)
		var newToken, newTicket string
		ok, err := a.changeRedis(token, ticket, update, func(string) bool {
			switchTo(a, y.stack)
			newToken, newTicket = open(t, a, y)
			return true
		})
		if ok || !errors.Is(err, errRedisTarget) {
			t.Fatal("switch while confirming", ok, err)
		}
		no := func(string) bool { t.Error("stale request reached confirmation"); return true }
		for name, req := range map[string][2]string{"replay": {token, ticket}, "old grant": {newToken, ticket}, "old session": {token, newTicket}} {
			if ok, err := a.changeRedis(req[0], req[1], update, no); ok || err == nil {
				t.Error(name, ok, err)
			}
		}
		for _, root := range []string{x.stack.Root, y.stack.Root} {
			if _, err := a.OpenRedisView(root, x.id, "cache"); !errors.Is(err, errRedisTarget) {
				t.Error("opened the previous workspace's container", err)
			}
		}
		x.want("from-a")
		y.want("from-b")
		if ok, err := a.changeRedis(newToken, newTicket, explorer.RedisChange{Action: "update", Key: "sample", Value: "saved"}, yes); !ok || err != nil {
			t.Fatal("current target", ok, err)
		}
		x.want("from-a")
		y.want("saved")
	})

	// The new server holds the same key and value, so only its identity differs.
	t.Run("recreated container", func(t *testing.T) {
		t.Parallel()
		x := newRedisTarget(t, "c")
		x.cli("SET", "sample", "same")
		a := newApp(x.stack)
		token, ticket := open(t, a, x)
		ok, err := a.changeRedis(token, ticket, update, func(string) bool {
			x.recreate()
			x.cli("SET", "sample", "same")
			return true
		})
		if ok || !errors.Is(err, errRedisTarget) {
			t.Fatal(ok, err)
		}
		if ok, err := a.changeRedis(token, ticket, update, yes); ok || err == nil {
			t.Error("replay", ok, err)
		}
		if _, err := a.RedisRead(token, explorer.RedisQuery{DB: 1, Cursor: "0", Key: &key}); !errors.Is(err, errRedisTarget) {
			t.Error("old session read the new container", err)
		}
		x.want("same")
	})

	t.Run("restarted container", func(t *testing.T) {
		t.Parallel()
		x := newRedisTarget(t, "d")
		x.cli("SET", "sample", "same")
		a := newApp(x.stack)
		token, ticket := open(t, a, x)
		ok, err := a.changeRedis(token, ticket, update, func(string) bool {
			redisDocker(t, "restart", x.name)
			x.ready()
			x.cli("SET", "sample", "same")
			return true
		})
		if ok || !errors.Is(err, explorer.ErrRedisConflict) {
			t.Fatal(ok, err)
		}
		x.want("same")
	})

	t.Run("direct address reused", func(t *testing.T) {
		t.Parallel()
		x := newRedisTarget(t, "e")
		x.cli("SET", "sample", "same")
		a := newApp(x.stack)
		s, err := a.OpenRedisEndpoint(explorer.RedisEndpoint{Mode: "standalone", Address: x.addr})
		if err != nil {
			t.Fatal(err)
		}
		defer a.CloseRedisView(s.Token)
		ticket := read(t, a, s.Token)
		ok, err := a.changeRedis(s.Token, ticket, update, func(string) bool {
			x.recreate()
			x.cli("SET", "sample", "same")
			return true
		})
		// A dropped pooled connection is ambiguous, a new one is a conflict.
		if ok || !errors.Is(err, explorer.ErrRedisConflict) && !errors.Is(err, explorer.ErrRedisUnknown) {
			t.Fatal(ok, err)
		}
		if _, err := a.RedisRead(s.Token, explorer.RedisQuery{DB: 1, Cursor: "0", Key: &key}); err == nil {
			t.Error("old session read the new server")
		}
		x.want("same")
	})
}
