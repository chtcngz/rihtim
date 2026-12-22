package explorer

import "testing"

func TestRedisConsoleReadOnly(t *testing.T) {
	for _, args := range [][]string{{"eval", "script", "0"}, {"DEL", "key"}, {"CONFIG", "GET", "*"}, {"select", "3"}, {"GET", "a", "b"}, {"LRANGE", "key", "0", "-1"}, {"GETRANGE", "key", "0", "65536"}, {"memory", "purge", "x"}} {
		if _, _, e := (RedisToolQuery{Op: "console", Args: args}).request(); e == nil {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"PING"}, {"GET", ""}, {"HGET", "key", "field"}, {"ZRANGE", "key", "0", "99"}, {"MEMORY", "USAGE", "key"}} {
		if _, _, e := (RedisToolQuery{Op: "console", Args: args}).request(); e != nil {
			t.Fatal(args, e)
		}
	}
}

func TestRedisCollectionChangeValidation(t *testing.T) {
	for _, c := range []RedisChange{
		{Kind: "list", Field: "-1", Action: "remove"},
		{Kind: "hash", Field: "x", Action: "put"},
		{Kind: "stream", Field: "*", Action: "remove"},
		{Kind: "zset", Value: "NaN", Action: "put"},
		{Kind: "set", Value: "x", Action: "put"},
	} {
		snap := RedisSnapshot{Kind: c.Kind}
		if c.Kind == "hash" {
			snap.Kind = "set"
		}
		if snap.Validate(c) == nil {
			t.Fatal(c)
		}
	}
}
