package explorer

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

//go:embed redis_tools.lua
var redisToolsScript string

type RedisToolQuery struct {
	Op      string   `json:"op"`
	DB      int      `json:"db"`
	Args    []string `json:"args"`
	Cursor  string   `json:"cursor"`
	Pattern string   `json:"pattern"`
}

var errConsole = errors.New("Unsupported console command. Use the key editor for changes.")

func (q RedisToolQuery) request() (string, []string, error) {
	if q.DB < 0 || q.DB > 65535 {
		return "", nil, ErrRedisInvalid
	}
	switch q.Op {
	case "stats", "slow":
		return "", nil, nil
	case "memory":
		if _, err := strconv.ParseUint(q.Cursor, 10, 64); err != nil || len(q.Pattern) > 512 {
			return "", nil, ErrRedisInvalid
		}
		return q.Pattern, nil, nil
	case "console":
	default:
		return "", nil, ErrRedisInvalid
	}
	a := append([]string(nil), q.Args...)
	if len(a) < 1 || len(a) > 4 {
		return "", nil, errConsole
	}
	a[0] = strings.ToUpper(a[0])
	var keys []string
	if len(a) > 1 {
		keys = a[1:2]
	}
	valid := false
	switch a[0] {
	case "PING", "DBSIZE", "TIME", "LASTSAVE":
		valid = len(a) == 1
	case "TYPE", "TTL", "PTTL", "EXISTS", "STRLEN", "HLEN", "LLEN", "XLEN", "SCARD", "ZCARD", "GET":
		valid = len(a) == 2
	case "HGET", "HEXISTS", "SISMEMBER", "ZSCORE", "ZRANK", "LINDEX":
		valid = len(a) == 3
	case "LRANGE", "ZRANGE", "GETRANGE":
		if len(a) == 4 {
			l, e := strconv.ParseUint(a[2], 10, 32)
			r, f := strconv.ParseUint(a[3], 10, 32)
			valid = e == nil && f == nil && l <= r && (r-l < 100 || a[0] == "GETRANGE" && r-l < 65536)
		}
	case "MEMORY":
		valid = len(a) == 3 && strings.EqualFold(a[1], "usage")
		if valid {
			keys = a[2:3]
		}
	}
	data, err := json.Marshal(a)
	if !valid || err != nil || len(data) > 8192 {
		return "", nil, errConsole
	}
	return string(data), keys, nil
}

func RedisTools(ctx context.Context, cl *docker.Client, t Target, d *RedisDirect, q RedisToolQuery) (RedisPage, error) {
	var p RedisPage
	data, keys, err := q.request()
	if err != nil {
		return p, err
	}
	if d != nil {
		if err = d.check(ctx); err != nil {
			return p, err
		}
		if d.cfg.Mode == "cluster" && q.DB != 0 {
			return p, ErrRedisInvalid
		}
		s, e := d.client.EvalRO(ctx, redisToolsScript, keys, q.DB, q.Op, q.Cursor, len(data), data).Text()
		if e != nil {
			return p, directError(e, errRedisRead)
		}
		return decodeRedisPage([]byte(s + "\n"))
	}
	cmd := []string{"redis-cli", "-h", "127.0.0.1", "-p", redisPort(t), "--raw", "-x", "EVAL_RO", redisToolsScript, "0", strconv.Itoa(q.DB), q.Op, q.Cursor}
	err = redisExec(ctx, cl, t, cmd, data, func(r io.Reader) error { var e error; p, e = readRedisFrames(r); return e })
	return p, err
}
