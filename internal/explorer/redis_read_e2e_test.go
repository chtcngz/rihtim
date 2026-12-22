//go:build e2e

package explorer

import (
	"context"
	"encoding/base64"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestRedisReadE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	run := func(args ...string) string {
		b, e := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, b)
		}
		return strings.TrimSpace(string(b))
	}
	id := run("run", "--pull=never", "-d", "--network", "none", redisTestImage(), "redis-server", "--requirepass", "test-password")
	t.Cleanup(func() {
		if containerIDPattern.MatchString(id) {
			if e := exec.Command("docker", "rm", "-fv", id).Run(); e != nil {
				t.Error(e)
			}
		}
	})
	cl := docker.DefaultManager().ActiveClient()
	target, err := cl.ContainerDetailsAPI(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(script string) string {
		return run("exec", "-e", "REDISCLI_AUTH=test-password", id, "redis-cli", "--raw", "EVAL", script, "0")
	}
	if s := seed(`redis.call('SET','same','zero')
 redis.call('SELECT',1)
 redis.call('SET','same','one','PX',60000)
 redis.call('SET','',string.char(0,255,10))
 redis.call('SET',string.char(0,255),'')
 redis.call('RPUSH','list','a','a','b')
 redis.call('HSET','hash','x','9007199254740993')
 redis.call('SADD','set','member')
 redis.call('ZADD','zset',1,'a',1,'b')
 redis.call('SET','long',string.rep('z',100000))
 return 'ready'`); s != "ready" {
		t.Fatal(s)
	}
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	read := func(q RedisQuery) RedisPage {
		p, e := ReadRedis(ctx, cl, target, q)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	q := RedisQuery{DB: 1, Cursor: "0", Pattern: "*"}
	p := read(q)
	if p.Size != 8 || len(p.Items) != 8 {
		t.Fatal(p)
	}
	for _, tc := range []struct {
		key, kind string
		values    []string
	}{
		{"same", "string", []string{"one"}}, {"", "string", []string{"\x00\xff\n"}}, {"\x00\xff", "string", []string{""}},
		{"list", "list", []string{"a", "a", "b"}}, {"hash", "hash", []string{"x", "9007199254740993"}},
		{"set", "set", []string{"member"}}, {"zset", "zset", []string{"a", "1", "b", "1"}}, {"gone", "none", nil},
	} {
		key := enc(tc.key)
		q.Key = &key
		p := read(q)
		if p.Kind != tc.kind || len(p.Items) != len(tc.values) {
			t.Fatal(p)
		}
		for i, v := range tc.values {
			if p.Items[i] != enc(v) {
				t.Fatal(p)
			}
		}
		if tc.key == "same" && strings.HasPrefix(p.TTL, "-") || tc.key == "gone" && p.TTL != "-2" {
			t.Fatal(p)
		}
	}
	key := enc("long")
	q.Key = &key
	p = read(q)
	if p.Size != 100000 || p.Items[0] != enc(strings.Repeat("z", 65536)) {
		t.Fatal("invalid preview")
	}
	key = enc("same")
	q.DB = 0
	if p = read(q); p.Items[0] != enc("zero") || p.TTL != "-1" {
		t.Fatal(p)
	}
	q.DB = 1234
	if _, err = ReadRedis(ctx, cl, target, q); err == nil {
		t.Fatal("invalid DB fell back")
	}
	q = RedisQuery{DB: 1, Cursor: "0", Pattern: "s*"}
	start := time.Now()
	for i := 0; i < 20; i++ {
		if p = read(q); len(p.Items) != 2 {
			t.Fatal(p)
		}
	}
	t.Log("mean scan latency", time.Since(start)/20)
	t.Run("diagnostics", func(t *testing.T) {
		for _, op := range []string{"stats", "slow", "memory", "console"} {
			page, err := RedisTools(ctx, cl, target, nil, RedisToolQuery{Op: op, DB: 1, Cursor: "0", Pattern: "*", Args: []string{"GET", "same"}})
			if err != nil || page.Kind != op {
				t.Errorf("%s: %v", op, err)
			}
			if op == "console" && (len(page.Items) != 1 || page.Items[0] != enc("one")) {
				t.Error(page)
			}
		}
		testRedisPubSub(t, cl, target, nil)
	})
	t.Run("collections", func(t *testing.T) {
		for _, tc := range []struct{ kind, field, value, other string }{
			{"list", "", "one", "two"}, {"set", "one", "", ""}, {"hash", "name", "one", "two"}, {"zset", "one", "1", "2"}, {"stream", "event", "one", "two"},
		} {
			q := RedisQuery{Cursor: "0", Pattern: "*", DB: 3}
			key := "fixture:" + tc.kind
			ticket := func() RedisSnapshot {
				p := read(q)
				s, ok := Snapshot(q, p)
				if !ok {
					t.Fatalf("%s grant unavailable: %#v", tc.kind, p)
				}
				return s
			}
			c := RedisChange{Key: key, Action: "create", Kind: tc.kind, Field: tc.field, Value: tc.value}
			apply := func(s RedisSnapshot, want error) {
				t.Helper()
				if err := ApplyRedis(ctx, cl, target, s, c); err != want {
					t.Fatalf("%s %s: %v want %v", tc.kind, c.Action, err, want)
				}
			}
			apply(ticket(), nil)
			k := enc(key)
			q.Key = &k
			s := ticket()
			c.Action = "put"
			c.Value = tc.other
			if tc.kind == "set" {
				c.Field = "two"
			}
			apply(s, nil)
			apply(s, ErrRedisConflict)
			p := read(q)
			if p.Kind != tc.kind || len(p.Items) == 0 {
				t.Fatal(p)
			}
			c.Action = "remove"
			c.Value = ""
			if tc.kind == "list" {
				c.Field = "0"
			}
			if tc.kind == "stream" {
				id, _ := base64.StdEncoding.DecodeString(p.Items[0])
				c.Field = string(id)
			}
			apply(ticket(), nil)
			if read(q).Size != p.Size-1 {
				t.Fatal("remove failed", tc.kind)
			}
		}
	})
	t.Run("atomic changes", func(t *testing.T) {
		rq := RedisQuery{DB: 1, Cursor: "0", Pattern: "*"}
		snap := func() RedisSnapshot {
			s, ok := Snapshot(rq, read(rq))
			if !ok {
				t.Fatal("snapshot unavailable")
			}
			return s
		}
		apply := func(s RedisSnapshot, c RedisChange, want error) {
			t.Helper()
			if err := ApplyRedis(ctx, cl, target, s, c); err != want {
				t.Fatalf("%s: got %v want %v", c.Action, err, want)
			}
		}
		cli := func(args ...string) string {
			return run(append([]string{"exec", "-e", "REDISCLI_AUTH=test-password", id, "redis-cli", "-n", "1", "--raw"}, args...)...)
		}
		create := RedisChange{Action: "create", Key: "edit", Value: "original"}
		first := snap()
		apply(first, create, nil)
		apply(first, create, ErrRedisConflict)
		k := enc("edit")
		rq.Key = &k
		before := snap()
		exp := RedisChange{Action: "expire", Key: "edit", Millis: "120000"}
		apply(before, exp, nil)
		update := RedisChange{Action: "update", Key: "edit", Value: "Türkçe\n9007199254740993"}
		apply(before, update, ErrRedisConflict)
		deadline := cli("PEXPIRETIME", "edit")
		timed := snap()
		apply(timed, update, nil)
		if cli("GET", "edit") != update.Value || cli("PEXPIRETIME", "edit") != deadline || strings.HasPrefix(deadline, "-") {
			t.Fatal("lost data or TTL")
		}
		remove := RedisChange{Action: "delete", Key: "edit"}
		apply(timed, remove, ErrRedisConflict)
		apply(snap(), RedisChange{Action: "persist", Key: "edit"}, nil)
		if cli("PTTL", "edit") != "-1" {
			t.Fatal("still expiring")
		}
		stale := snap()
		cli("SET", "edit", "other")
		apply(stale, update, ErrRedisConflict)
		if cli("GET", "edit") != "other" {
			t.Fatal("lost concurrent update")
		}
		wrong := snap()
		wrong.RunID = strings.Repeat("0", 40)
		apply(wrong, remove, ErrRedisConflict)
		apply(snap(), remove, nil)
		if cli("EXISTS", "edit") != "0" {
			t.Fatal("delete failed")
		}
		apply(stale, update, ErrRedisConflict)
		apply(first, create, nil)
		stale = snap()
		cli("DEL", "edit")
		cli("RPUSH", "edit", "other")
		apply(stale, remove, ErrRedisConflict)
		if cli("LINDEX", "edit", "0") != "other" {
			t.Fatal("type changed")
		}
		cli("DEL", "edit")
		apply(first, create, nil)
		cli("PEXPIRE", "edit", "700")
		stale = snap()
		time.Sleep(750 * time.Millisecond)
		apply(stale, update, ErrRedisConflict)
		if cli("EXISTS", "edit") != "0" {
			t.Fatal("expired key resurrected")
		}
		apply(first, create, nil)
		stale = snap()
		if cli("ACL", "SETUSER", "default", "-set") != "OK" {
			t.Fatal("ACL")
		}
		if err := ApplyRedis(ctx, cl, target, stale, update); err == nil {
			t.Fatal("ACL failure shown as success")
		}
		if cli("GET", "edit") != "original" {
			t.Fatal("ACL bypass")
		}
		if cli("ACL", "SETUSER", "default", "+set") != "OK" {
			t.Fatal("ACL restore")
		}
		if cli("GET", "same") != "one" || seed(`return redis.call('GET','same')`) != "zero" {
			t.Fatal("cross DB change")
		}
		// Two independent Docker execs reach the same server with one
		// previously observed DB. Only one create can win.
		results := make(chan error, 2)
		for _, value := range []string{"left", "right"} {
			go func() {
				results <- ApplyRedis(ctx, cl, target, first, RedisChange{Action: "create", Key: "race", Value: value})
			}()
		}
		x, y := <-results, <-results
		if !(x == nil && y == ErrRedisConflict || x == ErrRedisConflict && y == nil) {
			t.Fatal(x, y)
		}
		got := cli("GET", "race")
		if got != "left" && got != "right" {
			t.Fatal(got)
		}
		k = enc("race")
		apply(snap(), RedisChange{Action: "update", Key: "race", Value: got}, nil)
		if cli("PTTL", "race") != "-1" || cli("GET", "race") != got {
			t.Fatal("persistent value changed")
		}
		if cli("SET", "race2", "untouched") != "OK" {
			t.Fatal("seed")
		}
		apply(snap(), RedisChange{Action: "delete", Key: "race"}, nil)
		if cli("GET", "race2") != "untouched" {
			t.Fatal("deleted adjacent key")
		}
		// A complete command reached Redis, but the consumer lost the
		// final output byte. Do not replay or show success.
		cmd := []string{"redis-cli", "-h", "127.0.0.1", "-p", "6379", "--raw", "-x", "EVAL", redisChangeScript, "0", "1", "create", first.RunID, "", "", "4", "0"}
		err := redisExec(ctx, cl, target, cmd, "lostwritten", func(r io.Reader) error {
			return redisChangeReply(io.LimitReader(r, 15))
		})
		if err != ErrRedisUnknown || cli("GET", "lost") != "written" {
			t.Fatal("lost reply", err)
		}
		if seed(`redis.call('SELECT',1)
redis.call('RPUSH','oversize',string.rep('a',100000))
return 'ready'`) != "ready" {
			t.Fatal("large collection")
		}
		k = enc("oversize")
		if _, err := ReadRedis(ctx, cl, target, rq); err != errRedisLimit {
			t.Fatal("oversize preview", err)
		}
	})
	if testing.Short() {
		return
	}
	if seed(`redis.call('SELECT',2)
for i=1,100000 do redis.call('SET','key:'..i,'value') end
return 'ready'`) != "ready" {
		t.Fatal("seed failed")
	}
	q = RedisQuery{DB: 2, Cursor: "0", Pattern: "*"}
	keys := map[string]bool{}
	start = time.Now()
	pages := 0
	for {
		p = read(q)
		pages++
		for _, key := range p.Items {
			keys[key] = true
		}
		if p.Next == "0" {
			break
		}
		q.Cursor = p.Next
	}
	if len(keys) != 100000 {
		t.Fatal(len(keys))
	}
	for i := 1; i <= 100000; i++ {
		if !keys[enc("key:"+strconv.Itoa(i))] {
			t.Fatal("missing key", i)
		}
	}
	t.Log("100k keys", pages, "pages", time.Since(start))
}
