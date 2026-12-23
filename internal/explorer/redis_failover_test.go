package explorer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// respServer answers each RESP command with a raw reply. It lets a test change
// the topology at an exact point which a live failover cannot reproduce.
func respServer(t *testing.T, reply func(args []string) string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return respServe(t, l, reply)
}

func respServe(t *testing.T, l net.Listener, reply func(args []string) string) string {
	t.Helper()
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				number := func() (int, error) {
					line, err := r.ReadString('\n')
					if err != nil || len(line) < 3 {
						return 0, io.ErrUnexpectedEOF
					}
					return strconv.Atoi(strings.TrimSpace(line[1:]))
				}
				for {
					n, err := number()
					if err != nil {
						return
					}
					args := make([]string, n)
					for i := range args {
						size, err := number()
						if err != nil {
							return
						}
						b := make([]byte, size+2)
						if _, err := io.ReadFull(r, b); err != nil {
							return
						}
						args[i] = string(b[:size])
					}
					if _, err := io.WriteString(c, reply(args)); err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}

func bulk(s string) string { return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s) }

// A demoted primary discards writes the new primary never received. A write
// accepted while the leader changes must not be reported as saved.
func TestRedisSentinelLeaderChangesDuringWrite(t *testing.T) {
	run := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name string
		// Sentinel state from the moment the write reaches the old primary.
		moved, down bool
		want        error
	}{
		{"same leader", false, false, nil},
		{"new leader", true, false, ErrRedisUnknown},
		{"sentinel unavailable", false, true, ErrRedisUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var written atomic.Bool
			var writes atomic.Int32
			primary := respServer(t, func(a []string) string {
				switch strings.ToUpper(a[0]) {
				case "INFO":
					return bulk("run_id:" + run + "\r\nredis_mode:standalone\r\n")
				case "EVAL":
					writes.Add(1)
					written.Store(true)
					return bulk("APPLIED")
				}
				return "-ERR unknown command\r\n"
			})
			host, port, _ := net.SplitHostPort(primary)
			sentinel := respServer(t, func(a []string) string {
				if strings.ToUpper(a[0]) != "SENTINEL" {
					return "-ERR unknown command\r\n"
				}
				if written.Load() && tc.down {
					return "-ERR unavailable\r\n"
				}
				p := port
				if written.Load() && tc.moved {
					p = "1"
				}
				return "*2\r\n" + bulk(host) + bulk(p)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			d, err := RedisEndpoint{Mode: "sentinel", Address: sentinel, Master: "m", Node: primary}.Connect(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			err = d.Apply(ctx, RedisSnapshot{RunID: run, Key: "k", Expiry: "-1", Original: "a"}, RedisChange{Action: "update", Key: "k", Value: "b"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if writes.Load() != 1 {
				t.Fatalf("%d writes, a write must never be repeated", writes.Load())
			}
		})
	}
}
