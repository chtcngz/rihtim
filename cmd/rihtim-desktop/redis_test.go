package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/stack"
)

func TestRedisViewStaleSession(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := &redisView{RedisSession: RedisSession{Token: "current"}, stack: &stack.Stack{Root: "A"}, ctx: ctx, cancel: cancel}
	a := &App{redis: v, stack: &stack.Stack{Root: "B"}}
	for _, token := range []string{"current", "stale"} {
		if _, err := a.RedisRead(token, explorer.RedisQuery{}); err != errRedisTarget {
			t.Fatal("wrong workspace", err)
		}
	}
	a.CloseRedisView("stale")
	if a.redis != v || ctx.Err() != nil {
		t.Fatal("stale request closed current view")
	}
	a.CloseRedisView("current")
	if a.redis != nil || ctx.Err() == nil {
		t.Fatal("request still active after closing")
	}
}

func TestRedisConfirmationAndInvalidation(t *testing.T) {
	m := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	s := &stack.Stack{Root: "A"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := &redisView{RedisSession: RedisSession{Token: "current", Container: strings.Repeat("a", 64)}, stack: s, client: m.ActiveClient(), ctx: ctx, cancel: cancel, db: 2}
	a := &App{contexts: m, redis: v, stack: s}
	c := explorer.RedisChange{Action: "delete", Key: "item"}
	deny := func(string) bool { t.Fatal("no grant"); return false }
	if ok, err := a.changeRedis("current", "invalid", c, deny); ok || err == nil {
		t.Fatal("no read")
	}
	v.edit = redisGrant{"allowed", explorer.RedisSnapshot{DB: 1, Key: "item"}}
	if ok, err := a.changeRedis("current", "allowed", c, deny); ok || err == nil {
		t.Fatal("wrong DB")
	}
	v.edit.snapshot.DB = 2
	if ok, err := a.changeRedis("current", "allowed", c, func(msg string) bool {
		if !strings.Contains(msg, "DB 2") || !strings.Contains(msg, `"item"`) {
			t.Fatal(msg)
		}
		if _, err := a.changeRedis("current", "allowed", c, deny); err == nil {
			t.Fatal("duplicate submission")
		}
		return false
	}); ok || err != nil {
		t.Fatal("cancel")
	}
	if ok, err := a.changeRedis("current", "allowed", c, func(string) bool {
		a.CloseRedisView("current")
		return true
	}); ok || err != errRedisTarget {
		t.Fatal("closed while confirming")
	}
}

// The native confirmation is the last look at what a change will hit.
func TestRedisQuoteTellsLookAlikesApart(t *testing.T) {
	seen := map[string]string{}
	for _, k := range []string{"\u015f", "s\u0327", "user:1", "user:1 ", "user:1\u200b", "user:1\u00a0", "user:1\u3164", "user:1\u2800", "user:1\u115f", `user:1\u200b`, "\x00", "\xff"} {
		q := redisQuote(k)
		if strings.ContainsAny(q, "\u0327\u200b\u00a0\u3164\u2800\u115f") {
			t.Errorf("%+q shown with a character that cannot be seen: %+q", k, q)
		}
		if other, ok := seen[q]; ok {
			t.Errorf("%+q and %+q both shown as %s", k, other, q)
		}
		seen[q] = k
	}
	if q := redisQuote("kullanıcı:şöför"); q != `"kullanıcı:şöför"` {
		t.Error(q)
	}
}
