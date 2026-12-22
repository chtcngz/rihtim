//go:build e2e

package explorer

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	redis "github.com/redis/go-redis/v9"

	"github.com/chtcngz/rihtim/internal/docker"
)

// redisTestImage: RIHTIM_TEST_REDIS_IMAGE=valkey/valkey:8-alpine tries another
// server version.
func redisTestImage() string {
	return cmp.Or(os.Getenv("RIHTIM_TEST_REDIS_IMAGE"), "redis:7-alpine")
}

// redisTestCluster: Redis 8.12 refuses to start a cluster whose bus has no TLS.
// The bus port of these throwaway containers is never published.
func redisTestCluster() []string {
	if strings.HasPrefix(redisTestImage(), "redis:8") {
		return []string{"--cluster-bus-port-protected-mode", "no"}
	}
	return nil
}

// TestRedisFidelityE2E compares what the view shows with what was stored, over
// both transports, and with what an independent client finds after a change.
func TestRedisFidelityE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	out, err := exec.CommandContext(ctx, "docker", "run", "--pull=never", "-d", "-p", "127.0.0.1::6379", redisTestImage()).Output()
	id := strings.TrimSpace(string(out))
	if err != nil || !containerIDPattern.MatchString(id) {
		t.Fatal(id, err)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-fv", id).Run() })
	b, err := exec.CommandContext(ctx, "docker", "port", id, "6379/tcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimSpace(string(b))
	ref := redis.NewClient(&redis.Options{Addr: addr, Protocol: 2})
	t.Cleanup(func() { ref.Close() })
	for ref.Ping(ctx).Err() != nil {
		if ctx.Err() != nil {
			t.Fatal("Redis did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Redis 7.4, Valkey 9 and later.
	fieldExpiry := ref.Do(ctx, "HPEXPIRETIME", "none", "FIELDS", 1, "f").Err() == nil
	d, err := RedisEndpoint{Mode: "standalone", Address: addr}.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := docker.DefaultManager().ActiveClient()
	target, err := cl.ContainerDetailsAPI(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	type transport struct {
		read  func(RedisQuery) (RedisPage, error)
		apply func(RedisSnapshot, RedisChange) error
	}
	transports := map[string]transport{
		"direct": {func(q RedisQuery) (RedisPage, error) { return d.Read(ctx, q) }, func(s RedisSnapshot, c RedisChange) error { return d.Apply(ctx, s, c) }},
		"docker": {func(q RedisQuery) (RedisPage, error) { return ReadRedis(ctx, cl, target, q) }, func(s RedisSnapshot, c RedisChange) error { return ApplyRedis(ctx, cl, target, s, c) }},
	}
	grant := func(t *testing.T, tr transport, key string) (RedisSnapshot, RedisPage) {
		t.Helper()
		k := base64.StdEncoding.EncodeToString([]byte(key))
		q := RedisQuery{Cursor: "0", Key: &k}
		p, err := tr.read(q)
		if err != nil {
			t.Fatal(err)
		}
		s, ok := Snapshot(q, p)
		if !ok {
			t.Fatalf("no grant for %q: %+v", key, p)
		}
		return s, p
	}

	// Seeded, so a failure can be repeated.
	rnd := rand.New(rand.NewSource(20261222))
	blob := func(limit int) string {
		switch rnd.Intn(8) {
		case 0:
			return ""
		case 1:
			return []string{"\x00", "\r\n", "\n", " ", "\xff\xfe", "9007199254740993", "s\u0327", "ş", "\ufeffx", "3:abc", "LIMIT\n", "R2"}[rnd.Intn(12)]
		}
		b := make([]byte, rnd.Intn(limit))
		rnd.Read(b)
		return string(b)
	}
	const n = 300
	keys := map[string]bool{}
	hash, set, zset := map[string]string{}, map[string]bool{}, map[string]float64{}
	var list, stream []string
	pipe := ref.Pipeline()
	for i := range n {
		k := blob(60)
		keys[k] = true
		pipe.Do(ctx, "SELECT", 2)
		pipe.Set(ctx, k, "", 0)
		pipe.Do(ctx, "SELECT", 0)
		f, v := blob(200), blob(900)
		hash[f] = v
		pipe.HSet(ctx, "hash", f, v)
		m := blob(300)
		set[m] = true
		pipe.SAdd(ctx, "set", m)
		score := []float64{rnd.NormFloat64() * 1e10, float64(i / 7), 0.1 + 0.2, 9007199254740993, -1e-300}[i%5]
		zset[m] = score
		pipe.ZAdd(ctx, "zset", redis.Z{Score: score, Member: m})
		pipe.RPush(ctx, "list", v)
		list = append(list, v)
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: "stream", ID: strconv.Itoa(i+1) + "-0", Values: []string{f, v}})
		stream = append(stream, strconv.Itoa(i+1)+"-0", f, v)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}

	t.Run("bytes", func(t *testing.T) {
		for name, tr := range transports {
			all := func(t *testing.T, q RedisQuery) []string {
				t.Helper()
				var items []string
				for range 200 {
					p, err := tr.read(q)
					if err != nil {
						t.Fatal(err)
					}
					for _, s := range p.Items {
						b, err := base64.StdEncoding.DecodeString(s)
						if err != nil {
							t.Fatal(err)
						}
						items = append(items, string(b))
					}
					if p.Next == "0" {
						return items
					}
					q.Cursor = p.Next
				}
				t.Fatal("scan never ended")
				return nil
			}
			key := func(s string) RedisQuery {
				k := base64.StdEncoding.EncodeToString([]byte(s))
				return RedisQuery{Cursor: "0", Key: &k}
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				got := map[string]bool{}
				for _, k := range all(t, RedisQuery{Cursor: "0", Pattern: "*", DB: 2}) {
					got[k] = true
				}
				if len(got) != len(keys) {
					t.Errorf("%d keys, want %d", len(got), len(keys))
				}
				for k := range keys {
					if !got[k] {
						t.Errorf("key %q missing", k)
					}
				}
				if got := all(t, key("list")); !slices.Equal(got, list) {
					t.Error("list order or bytes differ")
				}
				if got := all(t, key("stream")); !slices.Equal(got, stream) {
					t.Error("stream differs")
				}
				h := map[string]string{}
				for p := range slices.Chunk(all(t, key("hash")), 2) {
					h[p[0]] = p[1]
				}
				if len(h) != len(hash) {
					t.Errorf("%d fields, want %d", len(h), len(hash))
				}
				for f, v := range hash {
					if h[f] != v {
						t.Errorf("hash field %q differs", f)
					}
				}
				members := map[string]bool{}
				for _, m := range all(t, key("set")) {
					members[m] = true
					if !set[m] {
						t.Errorf("unknown member %q", m)
					}
				}
				if len(members) != len(set) {
					t.Errorf("%d members, want %d", len(members), len(set))
				}
				z := all(t, key("zset"))
				want, err := ref.ZRange(ctx, "zset", 0, -1).Result()
				if err != nil || len(z) != 2*len(want) {
					t.Fatal("zset length", len(z), len(want), err)
				}
				for i, m := range want {
					score, err := strconv.ParseFloat(z[2*i+1], 64)
					if z[2*i] != m || err != nil || score != zset[m] {
						t.Fatalf("zset row %d: %q %q, want %q %v", i, z[2*i], z[2*i+1], m, zset[m])
					}
				}
			})
		}
	})

	t.Run("text survives an edit", func(t *testing.T) {
		texts := []string{"", " ", "\n", "a\n", "\t x \n\n", "ş", "s\u0327", "\u200b", "\ufeffbom", "👩‍👩‍👧", "9007199254740993", `{"a":1.00e3,"a":2}`, "3:abc", "CONFLICT\n", strings.Repeat("ğ", 32768)}
		for name, tr := range transports {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				key := "text:" + name
				ref.Set(ctx, key, "start", time.Hour)
				deadline := ref.Do(ctx, "PEXPIRETIME", key).Val()
				ref.HSet(ctx, key+":h", "keep", "\x00\xff", "f", "start")
				for _, want := range texts {
					s, _ := grant(t, tr, key)
					if err := tr.apply(s, RedisChange{Action: "update", Key: key, Value: want}); err != nil {
						t.Fatalf("%.20q: %v", want, err)
					}
					if got := ref.Get(ctx, key).Val(); got != want {
						t.Errorf("stored %.30q, want %.30q", got, want)
					}
					s, _ = grant(t, tr, key+":h")
					if err := tr.apply(s, RedisChange{Action: "put", Kind: "hash", Key: key + ":h", Field: "f", Value: want}); err != nil {
						t.Fatalf("hash %.20q: %v", want, err)
					}
					if got := ref.HGetAll(ctx, key+":h").Val(); len(got) != 2 || got["f"] != want || got["keep"] != "\x00\xff" {
						t.Errorf("hash now %.60q", got)
					}
				}
				if now := ref.Do(ctx, "PEXPIRETIME", key).Val(); now != deadline {
					t.Errorf("expiry moved from %v to %v", deadline, now)
				}
			})
		}
	})

	// "Write entry" with a name that exists must not replace it unnoticed.
	t.Run("adding never overwrites", func(t *testing.T) {
		for name, tr := range transports {
			ref.HSet(ctx, name+"h", "a", "old")
			ref.ZAdd(ctx, name+"z", redis.Z{Score: 1, Member: "a"})
			ref.SAdd(ctx, name+"s", "a")
			for _, c := range []RedisChange{{Kind: "hash", Key: name + "h", Value: "new"}, {Kind: "zset", Key: name + "z", Value: "2"}, {Kind: "set", Key: name + "s"}} {
				c.Action, c.Field = "add", "a"
				s, _ := grant(t, tr, c.Key)
				if err := tr.apply(s, c); !errors.Is(err, ErrRedisExists) {
					t.Errorf("%s %s: %v", name, c.Kind, err)
				}
				c.Field = "b"
				if err := tr.apply(s, c); err != nil {
					t.Errorf("%s %s new entry: %v", name, c.Kind, err)
				}
			}
			if a, z := ref.HGet(ctx, name+"h", "a").Val(), ref.ZScore(ctx, name+"z", "a").Val(); a != "old" || z != 1 {
				t.Errorf("overwritten: %q %v", a, z)
			}
			if ref.HGet(ctx, name+"h", "b").Val() != "new" || ref.ZScore(ctx, name+"z", "b").Val() != 2 || !ref.SIsMember(ctx, name+"s", "b").Val() {
				t.Error("new entry not stored")
			}
		}
	})

	// HSET drops a field's own expiry (Redis 7.4), so an edit would make a
	// temporary value permanent.
	t.Run("field expiry survives an edit", func(t *testing.T) {
		if !fieldExpiry {
			t.Skip("no field expiry on this server")
		}
		expiry := func(key, f string) string {
			return fmt.Sprint(ref.Do(ctx, "HPEXPIRETIME", key, "FIELDS", 1, f).Val())
		}
		for name, tr := range transports {
			key := name + "ttl"
			ref.HSet(ctx, key, "a", "1", "b", "1")
			ref.Do(ctx, "HPEXPIRE", key, 600000, "FIELDS", 1, "a")
			before := expiry(key, "a")
			for _, f := range []string{"a", "b"} {
				s, _ := grant(t, tr, key)
				if err := tr.apply(s, RedisChange{Action: "put", Kind: "hash", Key: key, Field: f, Value: "2"}); err != nil {
					t.Fatal(err)
				}
			}
			if a, b := expiry(key, "a"), expiry(key, "b"); a != before || b != "[-1]" {
				t.Errorf("%s: field expiry %s -> %s, other field %s", name, before, a, b)
			}
			if v := ref.HMGet(ctx, key, "a", "b").Val(); fmt.Sprint(v) != "[2 2]" {
				t.Error(v)
			}
		}
	})

	// Without permission to read or set the field's expiry the edit must fail
	// whole, not store the value and lose the expiry.
	t.Run("field expiry without permission", func(t *testing.T) {
		if !fieldExpiry {
			t.Skip("no field expiry on this server")
		}
		for _, denied := range []string{"hpexpiretime", "hpexpireat"} {
			if err := ref.Do(ctx, "ACL", "SETUSER", denied, "on", ">pw", "~*", "+@all", "-"+denied).Err(); err != nil {
				t.Fatal(err)
			}
			u, err := RedisEndpoint{Mode: "standalone", Address: addr, Username: denied, Password: "pw"}.Connect(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer u.Close()
			tr := transport{func(q RedisQuery) (RedisPage, error) { return u.Read(ctx, q) }, func(s RedisSnapshot, c RedisChange) error { return u.Apply(ctx, s, c) }}
			key := "acl:" + denied
			ref.HSet(ctx, key, "a", "1")
			ref.Do(ctx, "HPEXPIRE", key, 600000, "FIELDS", 1, "a")
			before := fmt.Sprint(ref.Do(ctx, "HPEXPIRETIME", key, "FIELDS", 1, "a").Val())
			s, _ := grant(t, tr, key)
			if err := tr.apply(s, RedisChange{Action: "put", Kind: "hash", Key: key, Field: "a", Value: "2"}); err == nil {
				t.Errorf("without %s: reported as saved", denied)
			}
			after := fmt.Sprint(ref.Do(ctx, "HPEXPIRETIME", key, "FIELDS", 1, "a").Val())
			if v := ref.HGet(ctx, key, "a").Val(); v != "1" || after != before {
				t.Errorf("without %s: value %q, expiry %s -> %s", denied, v, before, after)
			}
		}
	})

	// Every change reported as applied must be there: read, add one, write.
	t.Run("no lost updates", func(t *testing.T) {
		ref.Set(ctx, "counter", "0", 0)
		var wg sync.WaitGroup
		var mu sync.Mutex
		applied, conflicts := 0, 0
		work := func(tr transport, times int) {
			defer wg.Done()
			k := base64.StdEncoding.EncodeToString([]byte("counter"))
			q := RedisQuery{Cursor: "0", Key: &k}
			for done := 0; done < times && ctx.Err() == nil; {
				p, err := tr.read(q)
				if err != nil {
					t.Error(err)
					return
				}
				s, _ := Snapshot(q, p)
				v, _ := strconv.Atoi(s.Original)
				err = tr.apply(s, RedisChange{Action: "update", Key: "counter", Value: strconv.Itoa(v + 1)})
				mu.Lock()
				if err == nil {
					applied++
					done++
				} else if errors.Is(err, ErrRedisConflict) {
					if conflicts++; conflicts > 20000 {
						mu.Unlock()
						t.Error("every change is refused")
						return
					}
				} else {
					t.Error(err)
				}
				mu.Unlock()
			}
		}
		for range 6 {
			wg.Add(1)
			go work(transports["direct"], 60)
		}
		for range 2 {
			wg.Add(1)
			go work(transports["docker"], 4)
		}
		wg.Wait()
		if got := ref.Get(ctx, "counter").Val(); got != strconv.Itoa(applied) || conflicts == 0 {
			t.Fatalf("counter %s after %d applied changes, %d conflicts", got, applied, conflicts)
		}
		t.Logf("%d applied, %d conflicts refused", applied, conflicts)
	})
}
