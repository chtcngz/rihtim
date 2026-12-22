//go:build e2e

package explorer

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func testRedisPubSub(t *testing.T, cl *docker.Client, target Target, d *RedisDirect) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	events := make(chan string, 4)
	go func() {
		e := RedisSubscribe(ctx, cl, target, d, "fixture", func(kind, value string) { events <- kind + value })
		if e != nil {
			events <- e.Error()
		}
	}()
	check := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatal("subscription timeout")
		}
	}
	check("subscribe")
	n, err := RedisPublish(ctx, cl, target, d, "fixture", "test\nç")
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	check("messagetest\nç")
	cancel()
	for i := 0; i < 10; i++ {
		time.Sleep(100 * time.Millisecond)
		n, err = RedisPublish(context.Background(), cl, target, d, "fixture", "after-close")
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
	t.Fatal("subscriber still connected after cancellation")
}

func TestRedisDirectE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(args ...string) string {
		out, e := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, out)
		}
		return strings.TrimSpace(string(out))
	}
	id := run("run", "--pull=never", "-d", "-p", "127.0.0.1::6379", redisTestImage(), "redis-server", "--requirepass", "fixture-only")
	if !containerIDPattern.MatchString(id) {
		t.Fatal(id)
	}
	defer run("rm", "-fv", id)
	addr := run("port", id, "6379/tcp")
	cfg := RedisEndpoint{Mode: "standalone", Address: addr, Username: "default", Password: "fixture-only"}
	d, e := cfg.Connect(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	testRedisPubSub(t, nil, Target{}, d)
	q := RedisQuery{Cursor: "0", Pattern: "*", DB: 1}
	p, e := d.Read(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	s, ok := Snapshot(q, p)
	if !ok {
		t.Fatal(p)
	}
	if e := d.Apply(ctx, s, RedisChange{Key: "key", Action: "create", Value: "hello"}); e != nil {
		t.Fatal(e)
	}
	p, e = d.Read(ctx, q)
	if e != nil || len(p.Items) != 1 {
		t.Fatal(p, e)
	}
	q.Key = &p.Items[0]
	p, e = d.Read(ctx, q)
	if e != nil || p.Items[0] != "aGVsbG8=" {
		t.Fatal(p, e)
	}
	q.Key = nil
	q.DB = 0
	if p, e = d.Read(ctx, q); e != nil || len(p.Items) != 0 {
		t.Fatal("DB leaked", p, e)
	}
	cfg.Password = "wrong"
	if bad, e := cfg.Connect(ctx); e == nil {
		bad.Close()
		t.Fatal("invalid password accepted")
	}
}
