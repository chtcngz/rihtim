package explorer

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/chtcngz/rihtim/internal/docker"
)

//go:embed redis_change.lua
var redisChangeScript string

var (
	ErrRedisConflict = errors.New("Redis changed. Refresh before trying again.")
	ErrRedisUnknown  = errors.New("Write outcome unknown. Check the key before retrying.")
	ErrRedisExists   = errors.New("Entry already exists. Nothing was changed. Edit it from its row.")
	ErrRedisDown     = errors.New("The cluster is not ready. Nothing was changed.")
	ErrRedisInvalid  = errors.New("Unsupported Redis change or invalid input.")
)

// RedisSnapshot lives only in Go. No original value, expiry or server
// identifier supplied by the UI is trusted for a comparison.
type RedisSnapshot struct {
	DB                           int
	RunID, Expiry, Key, Original string
	Create                       bool
	Kind                         string
}

func editable(s string) bool {
	// HTML textarea normalizes CRLF. Never silently rewrite those bytes.
	return len(s) <= 65536 && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return r == 127 || (r < 32 && r != '\n' && r != '\t')
	}) < 0
}

func Snapshot(q RedisQuery, p RedisPage) (RedisSnapshot, bool) {
	s := RedisSnapshot{DB: q.DB, RunID: p.RunID, Expiry: p.Expiry, Create: q.Key == nil}
	if len(p.RunID) != 40 || q.DB < 0 || q.DB > 65535 {
		return s, false
	}
	if s.Create {
		return s, p.Kind == "keys"
	}
	if p.Expiry == "" {
		return s, false
	}
	key, e := base64.StdEncoding.DecodeString(*q.Key)
	s.Key = string(key)
	if e != nil || !validRedisKey(s.Key) {
		return s, false
	}
	if p.Kind != "string" {
		s.Kind = p.Kind
		return s, collectionKind(p.Kind) && strings.Contains(p.Expiry, "|"+p.Kind+"|")
	}
	if len(p.Items) != 1 {
		return s, false
	}
	value, err := base64.StdEncoding.DecodeString(p.Items[0])
	s.Key, s.Original = string(key), string(value)
	return s, e == nil && err == nil && len(value) == p.Size && editable(s.Original) && validRedisKey(s.Key)
}

func validRedisKey(s string) bool {
	return len(s) <= 256 && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

type RedisChange struct {
	Action string `json:"action"`
	Key    string `json:"key"`
	Value  string `json:"value"`
	Millis string `json:"millis"`
	Kind   string `json:"kind"`
	Field  string `json:"field"`
}

func collectionKind(k string) bool {
	switch k {
	case "hash", "set", "zset", "list", "stream":
		return true
	}
	return false
}

func (s RedisSnapshot) Validate(c RedisChange) error {
	if !validRedisKey(c.Key) || !editable(c.Value) || (!s.Create && c.Key != s.Key) || s.Create != (c.Action == "create") {
		return ErrRedisInvalid
	}
	if c.Action != "expire" && c.Millis != "" {
		return ErrRedisInvalid
	}
	if c.Action == "put" || c.Action == "add" || c.Action == "remove" || c.Action == "create" && c.Kind != "" {
		if !collectionKind(c.Kind) || !editable(c.Field) || !s.Create && s.Kind != c.Kind {
			return ErrRedisInvalid
		}
		// "put" replaces. "add" is for a typed name, which may exist unseen.
		if c.Action == "add" && c.Kind != "hash" && c.Kind != "zset" && c.Kind != "set" {
			return ErrRedisInvalid
		}
		if c.Action == "remove" && c.Value != "" {
			return ErrRedisInvalid
		}
		switch c.Kind {
		case "list":
			if c.Field == "" && c.Action != "remove" {
				return nil
			}
			if _, err := strconv.ParseUint(c.Field, 10, 32); err != nil || s.Create {
				return ErrRedisInvalid
			}
		case "zset":
			if c.Action != "remove" {
				n, e := strconv.ParseFloat(c.Value, 64)
				if e != nil || math.IsInf(n, 0) || math.IsNaN(n) || strings.ContainsAny(c.Value, "_xX") {
					return ErrRedisInvalid
				}
			}
		case "set":
			if c.Value != "" {
				return ErrRedisInvalid
			}
		case "stream":
			if c.Action == "remove" && !streamCursor.MatchString(c.Field) {
				return ErrRedisInvalid
			}
		}
		return nil
	}
	if c.Kind != "" || c.Field != "" || s.Kind != "" && c.Action == "update" {
		return ErrRedisInvalid
	}
	if c.Action != "create" && c.Action != "update" && c.Value != "" {
		return ErrRedisInvalid
	}
	switch c.Action {
	case "create", "update", "delete":
	case "persist":
		if s.Expiry == "-1" || strings.HasPrefix(s.Expiry, "-1|") {
			return ErrRedisInvalid
		}
	case "expire":
		n, e := strconv.ParseUint(c.Millis, 10, 53)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != c.Millis {
			return ErrRedisInvalid
		}
	default:
		return ErrRedisInvalid
	}
	return nil
}

// ApplyRedis sends one compare-and-change. Any incomplete reply is ambiguous.
// Never reconnect or retry a write.
func ApplyRedis(ctx context.Context, cl *docker.Client, t Target, s RedisSnapshot, c RedisChange) error {
	if err := s.Validate(c); err != nil {
		return err
	}
	port, e := strconv.ParseUint(redisPort(t), 10, 16)
	if e != nil || port == 0 {
		return ErrRedisInvalid
	}
	args, payload := s.wire(c)
	cmd := append([]string{"redis-cli", "-h", "127.0.0.1", "-p", strconv.Itoa(int(port)), "--raw", "-x", "EVAL", redisChangeScript, "0"}, args...)
	err := redisExec(ctx, cl, t, cmd, payload, redisChangeReply)
	if err != nil && !errors.Is(err, ErrRedisConflict) && !errors.Is(err, ErrRedisExists) && !errors.Is(err, ErrRedisInvalid) {
		return ErrRedisUnknown
	}
	return err
}

func (s RedisSnapshot) wire(c RedisChange) ([]string, string) {
	old := s.Original
	op := c.Action
	if c.Kind != "" {
		old = c.Field
		op += ":" + c.Kind
	}
	return []string{strconv.Itoa(s.DB), op, s.RunID, s.Expiry, c.Millis, strconv.Itoa(len(c.Key)), strconv.Itoa(len(old))}, c.Key + old + c.Value
}

func redisChangeReply(r io.Reader) error {
	data, err := redisOutput(r)
	if err != nil {
		return ErrRedisUnknown
	}
	return changeResult(data)
}
func changeResult(data []byte) error {
	switch string(data) {
	case "APPLIED\n":
		return nil
	case "CONFLICT\n":
		return ErrRedisConflict
	case "EXISTS\n":
		return ErrRedisExists
	case "INVALID\n":
		return ErrRedisInvalid
	}
	return ErrRedisUnknown
}
