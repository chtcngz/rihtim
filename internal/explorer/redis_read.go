package explorer

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
	"strconv"

	"github.com/chtcngz/rihtim/internal/docker"
)

//go:embed redis_read.lua
var redisReadScript string

type RedisQuery struct {
	DB     int    `json:"db"`
	Cursor string `json:"cursor"`
	// nil scans keys. A pointer to "" addresses the empty key.
	Key     *string `json:"key"`
	Pattern string  `json:"pattern"`
}

type RedisPage struct {
	Kind   string   `json:"kind"`
	TTL    string   `json:"ttl"`
	Size   int      `json:"size"`
	Next   string   `json:"next"`
	Items  []string `json:"items"`
	RunID  string   `json:"-"`
	Expiry string   `json:"-"`
	Ticket string   `json:"ticket,omitempty"`
}

var errRedisRead = errors.New("Redis read failed. Check Redis 7, redis-cli, database, credentials and EVAL_RO access.")
var errRedisLimit = errors.New("Redis page exceeds the preview limit.")
var containerIDPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var streamCursor = regexp.MustCompile(`^[0-9]{1,20}-[0-9]{1,20}$`)

func (q RedisQuery) command(t Target) ([]string, error) {
	if q.DB < 0 || q.DB > 65535 || len(q.Pattern) > 512 {
		return nil, errRedisRead
	}
	if _, err := strconv.ParseUint(q.Cursor, 10, 64); err != nil && (q.Key == nil || !streamCursor.MatchString(q.Cursor)) {
		return nil, errRedisRead
	}
	mode, arg := "scan", []byte(q.Pattern)
	if q.Key != nil {
		if len(*q.Key) > 88000 {
			return nil, errRedisLimit
		}
		raw, err := base64.StdEncoding.DecodeString(*q.Key)
		if err != nil {
			return nil, errRedisRead
		}
		mode, arg = "detail", raw
	}
	if len(arg) > 65535 {
		return nil, errRedisLimit
	}
	port, err := strconv.ParseUint(redisPort(t), 10, 16)
	if err != nil || port == 0 {
		return nil, errRedisRead
	}
	return []string{"redis-cli", "-h", "127.0.0.1", "-p", strconv.Itoa(int(port)), "--raw", "-x", "EVAL_RO", redisReadScript, "0", strconv.Itoa(q.DB), mode, q.Cursor, string(arg)}, nil
}

// ReadRedis runs only the embedded read-only script, on the inspected container.
// No published port, persistent helper or credentials in command arguments.
func ReadRedis(ctx context.Context, cl *docker.Client, t Target, q RedisQuery) (RedisPage, error) {
	var zero RedisPage
	cmd, err := q.command(t)
	if err != nil {
		return zero, err
	}
	var page RedisPage
	err = redisExec(ctx, cl, t, cmd[:len(cmd)-1], cmd[len(cmd)-1], func(r io.Reader) error {
		var e error
		page, e = readRedisFrames(r)
		return e
	})
	return page, err
}

func redisOutput(r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	var h [8]byte
	for {
		_, err := io.ReadFull(r, h[:])
		if err == io.EOF {
			break
		}
		if err != nil || h[0] != 1 {
			return nil, errRedisRead
		}
		n := int64(binary.BigEndian.Uint32(h[4:]))
		if n > 320*1024-int64(buf.Len()) {
			return nil, errRedisLimit
		}
		if _, err := io.CopyN(&buf, r, n); err != nil {
			return nil, errRedisRead
		}
	}
	return buf.Bytes(), nil
}

func readRedisFrames(r io.Reader) (RedisPage, error) {
	data, err := redisOutput(r)
	if err != nil {
		return RedisPage{}, err
	}
	return decodeRedisPage(data)
}

func decodeRedisPage(data []byte) (RedisPage, error) {
	if string(data) == "LIMIT\n" {
		return RedisPage{}, errRedisLimit
	}
	if !bytes.HasPrefix(data, []byte("R2")) || data[len(data)-1] != '\n' {
		return RedisPage{}, errRedisRead
	}
	data = data[2 : len(data)-1]
	var fields []string
	for len(data) > 0 {
		count, rest, ok := bytes.Cut(data, []byte(":"))
		n, err := strconv.Atoi(string(count))
		if !ok || err != nil || n < 0 || n > len(rest) || len(fields) >= 2054 {
			return RedisPage{}, errRedisRead
		}
		if len(fields) < 6 {
			fields = append(fields, string(rest[:n]))
		} else {
			fields = append(fields, base64.StdEncoding.EncodeToString(rest[:n]))
		}
		data = rest[n:]
	}
	if len(fields) < 6 {
		return RedisPage{}, errRedisRead
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil || size < 0 {
		return RedisPage{}, errRedisRead
	}
	if _, err := strconv.ParseInt(fields[1], 10, 64); err != nil {
		return RedisPage{}, errRedisRead
	}
	if _, err := strconv.ParseUint(fields[3], 10, 64); err != nil && !(fields[0] == "stream" && streamCursor.MatchString(fields[3])) {
		return RedisPage{}, errRedisRead
	}
	return RedisPage{Kind: fields[0], TTL: fields[1], Size: size, Next: fields[3], RunID: fields[4], Expiry: fields[5], Items: fields[6:]}, nil
}
