package explorer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chtcngz/rihtim/internal/docker"
)

func ValidChannel(name string) bool { return name != "" && validRedisKey(name) }

func RedisSubscribe(ctx context.Context, cl *docker.Client, t Target, d *RedisDirect, name string, emit func(string, string)) error {
	if !ValidChannel(name) {
		return ErrRedisInvalid
	}
	if d != nil {
		if e := d.check(ctx); e != nil {
			return e
		}
		sub := d.client.Subscribe(ctx, name)
		defer sub.Close()
		stop := context.AfterFunc(ctx, func() { sub.Close() })
		defer stop()
		if _, err := sub.Receive(ctx); err != nil {
			return errRedisRead
		}
		emit("subscribe", "")
		for {
			msg, e := sub.ReceiveMessage(ctx)
			if e != nil {
				return errRedisRead
			}
			if len(msg.Payload) > 65536 {
				return errRedisLimit
			}
			emit("message", msg.Payload)
		}
	}
	cmd := []string{"redis-cli", "-h", "127.0.0.1", "-p", redisPort(t), "--json", "-x", "SUBSCRIBE"}
	// End the UI session even if the shell is still waiting for stdin
	// after the redis-cli watchdog has fired.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return redisExec(ctx, cl, t, cmd, name, func(r io.Reader) error {
		var line bytes.Buffer
		for {
			var h [8]byte
			if _, err := io.ReadFull(r, h[:]); err != nil || h[0] != 1 {
				return errRedisRead
			}
			size := binary.BigEndian.Uint32(h[4:])
			if size > 320*1024 {
				return errRedisLimit
			}
			if _, err := io.CopyN(&line, r, int64(size)); err != nil {
				return errRedisRead
			}
			for bytes.Contains(line.Bytes(), []byte{'\n'}) {
				var event []json.RawMessage
				if json.Unmarshal(line.Next(bytes.IndexByte(line.Bytes(), '\n')+1), &event) != nil || len(event) != 3 {
					return errRedisRead
				}
				var typ, value string
				if json.Unmarshal(event[0], &typ) != nil {
					return errRedisRead
				}
				if typ == "message" && (!utf8.Valid(event[2]) || json.Unmarshal(event[2], &value) != nil) {
					return errRedisRead
				}
				if len(value) > 65536 {
					return errRedisLimit
				}
				emit(typ, value)
			}
			if line.Len() > 320*1024 {
				return errRedisLimit
			}
		}
	})
}

const publishLua = `local k,n,v=unpack(ARGV)
if #v~=tonumber(n) then return 'INVALID' end
return redis.call('PUBLISH',v:sub(1,tonumber(k)),v:sub(tonumber(k)+1))`

func RedisPublish(ctx context.Context, cl *docker.Client, t Target, d *RedisDirect, name, value string) (int64, error) {
	if !ValidChannel(name) || !editable(value) {
		return 0, ErrRedisInvalid
	}
	if d != nil {
		if err := d.check(ctx); err != nil {
			return 0, err
		}
		n, e := d.client.Publish(ctx, name, value).Result()
		if e != nil {
			return 0, ErrRedisUnknown
		}
		return n, nil
	}
	cmd := []string{"redis-cli", "-h", "127.0.0.1", "-p", redisPort(t), "--raw", "-x", "EVAL", publishLua, "0", strconv.Itoa(len(name))}
	var n int64
	err := redisExec(ctx, cl, t, cmd, name+value, func(r io.Reader) error {
		data, e := redisOutput(r)
		if e != nil || !bytes.HasSuffix(data, []byte("\n")) {
			return ErrRedisUnknown
		}
		n, e = strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		return e
	})
	if err != nil {
		return 0, ErrRedisUnknown
	}
	return n, nil
}
