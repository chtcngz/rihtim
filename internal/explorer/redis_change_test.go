package explorer

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestRedisGrantRequiresCompleteText(t *testing.T) {
	key := "aw=="
	q := RedisQuery{Key: &key, DB: 1}
	p := RedisPage{RunID: strings.Repeat("a", 40), Expiry: "-1", Kind: "string", Size: 1, Items: []string{"YQ=="}}
	s, ok := Snapshot(q, p)
	if !ok || s.Key != "k" || s.Original != "a" || s.DB != 1 {
		t.Fatal(s)
	}
	for _, input := range []string{"\xff", "\x00", "\x01", "\x7f", "\r\n", strings.Repeat("x", 65537)} {
		p.Items[0] = base64.StdEncoding.EncodeToString([]byte(input))
		p.Size = len(input)
		if _, ok := Snapshot(q, p); ok {
			t.Fatal("unsafe editor")
		}
	}
	p.Items[0] = "YQ=="
	if _, ok := Snapshot(q, p); ok {
		t.Fatal("truncated value")
	}
	p.Size = 1
	p.Kind = "list"
	if _, ok := Snapshot(q, p); ok {
		t.Fatal("wrong type")
	}
}

func TestRedisChangeBounds(t *testing.T) {
	s := RedisSnapshot{Key: "test", Expiry: "-1"}
	for _, ttl := range []string{"", "0", "-1", "1.5", "01", "1h", "9223372036854775808"} {
		if s.Validate(RedisChange{Key: "test", Action: "expire", Millis: ttl}) == nil {
			t.Fatal(ttl)
		}
	}
	for _, c := range []RedisChange{
		{Key: "other", Action: "delete"}, {Key: "test", Action: "create"}, {Key: "test", Action: "persist"},
		{Key: "test", Action: "update", Value: "\x00"}, {Key: "test", Action: "FLUSHDB"}, {Key: "test", Action: "delete", Millis: "10"},
	} {
		if s.Validate(c) == nil {
			t.Fatal(c)
		}
	}
	if s.Validate(RedisChange{Key: "test", Action: "update", Value: ""}) != nil {
		t.Fatal("empty string")
	}
}

func TestRedisNoSuccessOnIncompleteReply(t *testing.T) {
	for _, frame := range []string{"", "APPLIED\n", "\x01\x00\x00\x00\x00\x00\x00\x08APPLIED", "\x02\x00\x00\x00\x00\x00\x00\x08APPLIED\n"} {
		if redisChangeReply(bytes.NewBufferString(frame)) != ErrRedisUnknown {
			t.Fatal("ambiguous reply")
		}
	}
}

// Only a refusal that is certain to precede the write may say so.
func TestRedisDirectErrorKeepsDoubt(t *testing.T) {
	for msg, want := range map[string]error{
		"CLUSTERDOWN The cluster is down":                 ErrRedisDown,
		"CLUSTERDOWN Hash slot not served":                ErrRedisDown,
		"MOVED 1 127.0.0.1:7001":                          errRedisNode,
		"CLUSTERDOWN The cluster is down script: abc, on": ErrRedisUnknown,
		"ERR something script: abc":                       ErrRedisUnknown,
		"read tcp: i/o timeout":                           ErrRedisUnknown,
		"EOF":                                             ErrRedisUnknown,
	} {
		if got := directError(errors.New(msg), ErrRedisUnknown); got != want {
			t.Errorf("%s: %v, want %v", msg, got, want)
		}
	}
}

func TestRedisMode(t *testing.T) {
	for info, want := range map[string]string{
		"redis_version:7.4.1\r\nredis_mode:cluster\r\n":                           "cluster",
		"redis_version:7.2.4\r\nserver_name:valkey\r\nserver_mode:cluster\r\n":    "cluster",
		"redis_version:7.2.4\r\nserver_name:valkey\r\nserver_mode:standalone\r\n": "standalone",
		"": "",
	} {
		if got := redisMode(info); got != want {
			t.Errorf("%q: %q, want %q", info, got, want)
		}
	}
}
