//go:build e2e

package explorer

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

type redisNodes struct {
	t     *testing.T
	ctx   context.Context
	id    string
	ports []string
}

// startRedisNodes publishes identical host and container ports, so advertised
// addresses work both inside the container and from the test.
func startRedisNodes(t *testing.T, n int) *redisNodes {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	r := &redisNodes{t: t, ctx: ctx}
	name := "rihtim-redis-e2e-" + strings.ToLower(rand.Text())
	// By name, so a container which was created but never started goes too.
	remove := func() { exec.Command("docker", "rm", "-fv", name).Run() }
	t.Cleanup(remove)
	for try := 1; ; try++ {
		r.ports = nil
		args := []string{"run", "--pull=never", "-d", "--name", name}
		var held []net.Listener
		for range n {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, l)
			p := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
			r.ports = append(r.ports, p)
			args = append(args, "-p", "127.0.0.1:"+p+":"+p)
		}
		for _, l := range held {
			l.Close()
		}
		out, err := exec.CommandContext(ctx, "docker", append(args, redisTestImage(), "sleep", "90")...).CombinedOutput()
		if err == nil {
			r.id = name
			return r
		}
		remove()
		// Another process can take a free port before Docker binds it.
		if try == 5 || !strings.Contains(string(out), "port is already allocated") && !strings.Contains(string(out), "ports are not available") {
			t.Fatalf("docker run: %v %s", err, out)
		}
	}
}

func (r *redisNodes) docker(args ...string) string {
	r.t.Helper()
	b, err := exec.CommandContext(r.ctx, "docker", args...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("docker %s: %v %s", args[0], err, b)
	}
	return strings.TrimSpace(string(b))
}

func (r *redisNodes) server(args ...string) {
	r.t.Helper()
	r.docker(append([]string{"exec", r.id, "redis-server", "--daemonize", "yes", "--protected-mode", "no", "--save", ""}, args...)...)
}

// cli is the independent client which decides what each node really holds.
func (r *redisNodes) cli(node int, args ...string) string {
	r.t.Helper()
	return r.docker(append([]string{"exec", r.id, "redis-cli", "-p", r.ports[node]}, args...)...)
}

func (r *redisNodes) ok(node int, args ...string) {
	r.t.Helper()
	if out := r.cli(node, args...); out != "OK" {
		r.t.Fatalf("%v: %s", args, out)
	}
}

func (r *redisNodes) until(what string, f func() bool) {
	r.t.Helper()
	for r.ctx.Err() == nil {
		if f() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.t.Fatal("timeout: " + what)
}

func (r *redisNodes) connect(cfg RedisEndpoint) *RedisDirect {
	r.t.Helper()
	d, err := cfg.Connect(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(d.Close)
	return d
}

func (r *redisNodes) snapshot(d *RedisDirect, key string) RedisSnapshot {
	r.t.Helper()
	q := RedisQuery{Cursor: "0", Pattern: "*"}
	if key != "" {
		b := base64.StdEncoding.EncodeToString([]byte(key))
		q = RedisQuery{Cursor: "0", Key: &b}
	}
	p, err := d.Read(r.ctx, q)
	if err != nil {
		r.t.Fatal(err)
	}
	s, ok := Snapshot(q, p)
	if !ok {
		r.t.Fatalf("no snapshot for %q", key)
	}
	return s
}

// The user confirms a change while Sentinel promotes the replica.
func TestRedisSentinelFailoverE2E(t *testing.T) {
	r := startRedisNodes(t, 3)
	r.server("--port", r.ports[0])
	r.server("--port", r.ports[1], "--replicaof", "127.0.0.1 "+r.ports[0])
	r.until("replication", func() bool {
		return strings.Contains(r.cli(1, "INFO", "replication"), "master_link_status:up")
	})
	r.ok(0, "SET", "key", "before")
	r.docker("exec", r.id, "sh", "-c", `printf 'port %s\nprotected-mode no\nsentinel monitor fixture 127.0.0.1 %s 1\n' "$0" "$1" >/tmp/s.conf && redis-server /tmp/s.conf --sentinel --daemonize yes`, r.ports[2], r.ports[0])
	r.until("replica discovery", func() bool {
		return strings.Contains(r.cli(2, "SENTINEL", "replicas", "fixture"), r.ports[1])
	})
	cfg := RedisEndpoint{Mode: "sentinel", Address: "127.0.0.1:" + r.ports[2], Master: "fixture", Node: "127.0.0.1:" + r.ports[0]}
	d := r.connect(cfg)
	old, create := r.snapshot(d, "key"), r.snapshot(d, "")

	// Sentinel only offers a replica once it has seen its INFO.
	r.until("failover accepted", func() bool { return r.cli(2, "SENTINEL", "failover", "fixture") == "OK" })
	r.until("promotion", func() bool {
		return strings.Contains(r.cli(2, "SENTINEL", "get-master-addr-by-name", "fixture"), r.ports[1])
	})
	for name, err := range map[string]error{
		"update": d.Apply(r.ctx, old, RedisChange{Action: "update", Key: "key", Value: "stale"}),
		"delete": d.Apply(r.ctx, old, RedisChange{Action: "delete", Key: "key"}),
		"create": d.Apply(r.ctx, create, RedisChange{Action: "create", Key: "new", Value: "stale"}),
	} {
		if !errors.Is(err, errRedisNode) {
			t.Errorf("%s after failover: %v", name, err)
		}
	}
	cfg.Node = "127.0.0.1:" + r.ports[1]
	next := r.connect(cfg)
	if err := next.Apply(r.ctx, old, RedisChange{Action: "update", Key: "key", Value: "stale"}); !errors.Is(err, errRedisNode) {
		t.Errorf("old snapshot on the new primary: %v", err)
	}
	for node := range 2 {
		if v, n := r.cli(node, "GET", "key"), r.cli(node, "EXISTS", "new"); v != "before" || n != "0" {
			t.Errorf("node %d changed: %q, new=%s", node, v, n)
		}
	}
	if err := next.Apply(r.ctx, r.snapshot(next, "key"), RedisChange{Action: "update", Key: "key", Value: "after"}); err != nil {
		t.Fatal(err)
	}
	if v := r.cli(1, "GET", "key"); v != "after" {
		t.Fatal(v)
	}
}

// The slot of the edited key moves to the other primary between the read,
// the confirmation and the write.
func TestRedisClusterSlotMoveE2E(t *testing.T) {
	r := startRedisNodes(t, 2)
	for i, p := range r.ports {
		r.server(append([]string{"--port", p, "--cluster-enabled", "yes", "--cluster-config-file", "/tmp/n" + strconv.Itoa(i), "--cluster-port", strconv.Itoa(16380 + i), "--cluster-announce-ip", "127.0.0.1"}, redisTestCluster()...)...)
	}
	r.until("servers", func() bool { return r.cli(0, "PING") == "PONG" && r.cli(1, "PING") == "PONG" })
	r.ok(0, "CLUSTER", "ADDSLOTSRANGE", "8192", "16383")
	r.ok(1, "CLUSTER", "ADDSLOTSRANGE", "0", "8191")
	r.ok(0, "CLUSTER", "MEET", "127.0.0.1", r.ports[1], "16381")
	r.until("cluster", func() bool {
		return strings.Contains(r.cli(0, "CLUSTER", "INFO"), "cluster_state:ok") && strings.Contains(r.cli(1, "CLUSTER", "INFO"), "cluster_state:ok")
	})
	ids := []string{r.cli(0, "CLUSTER", "MYID"), r.cli(1, "CLUSTER", "MYID")}
	slot := r.cli(0, "CLUSTER", "KEYSLOT", "key")
	r.ok(0, "SET", "key", "before")

	cfg := RedisEndpoint{Mode: "cluster", Address: "127.0.0.1:" + r.ports[0]}
	nodes, err := cfg.Nodes(r.ctx)
	if err != nil || len(nodes) != 2 {
		t.Fatal(nodes, err)
	}
	cfg.Node = "127.0.0.1:" + r.ports[0]
	source := r.connect(cfg)
	cfg.Node = "127.0.0.1:" + r.ports[1]
	dest := r.connect(cfg)

	change := RedisChange{Action: "update", Key: "key", Value: "stale"}
	// {key} hashes to the same slot, but does not exist yet.
	create := RedisChange{Action: "create", Key: "{key}new", Value: "stale"}
	refused := func(stage string) {
		t.Helper()
		for _, c := range []RedisChange{change, create} {
			s := r.snapshot(source, "")
			if !s.Create {
				t.Fatal("not a create grant")
			}
			if c.Action != "create" {
				s = RedisSnapshot{RunID: source.run, Key: "key", Original: "before", Expiry: "-1"}
			}
			if err := source.Apply(r.ctx, s, c); !errors.Is(err, errRedisNode) {
				t.Errorf("%s, %s: %v", stage, c.Action, err)
			}
		}
	}
	r.ok(1, "CLUSTER", "SETSLOT", slot, "IMPORTING", ids[0])
	r.ok(0, "CLUSTER", "SETSLOT", slot, "MIGRATING", ids[1])

	// Still served by the source: the write is applied once and moves along.
	if err := source.Apply(r.ctx, r.snapshot(source, "key"), RedisChange{Action: "update", Key: "key", Value: "before"}); err != nil {
		t.Fatal("key not moved yet:", err)
	}
	q := base64.StdEncoding.EncodeToString([]byte("key"))
	if _, err := dest.Read(r.ctx, RedisQuery{Cursor: "0", Key: &q}); !errors.Is(err, errRedisNode) {
		t.Error("read from importing node:", err)
	}
	r.ok(0, "MIGRATE", "127.0.0.1", r.ports[1], "key", "0", "5000")
	refused("key moved, slot open")
	for _, node := range []int{1, 0} {
		r.ok(node, "CLUSTER", "SETSLOT", slot, "NODE", ids[1])
	}
	refused("slot moved")

	if v, n := r.cli(1, "GET", "key"), r.cli(1, "EXISTS", "{key}new"); v != "before" || n != "0" {
		t.Errorf("destination changed: %q, new=%s", v, n)
	}
	if n := r.cli(0, "DBSIZE"); n != "0" {
		t.Error("source kept or gained keys:", n)
	}
	if err := dest.Apply(r.ctx, r.snapshot(dest, "key"), RedisChange{Action: "update", Key: "key", Value: "after"}); err != nil {
		t.Fatal(err)
	}
	if v := r.cli(1, "GET", "key"); v != "after" {
		t.Fatal(v)
	}
}
