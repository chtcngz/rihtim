package explorer

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestRedisQuery(t *testing.T) {
	empty := ""
	arg := "AAo="
	bad := "invalid!"
	for _, q := range []RedisQuery{{DB: -1, Cursor: "0"}, {Cursor: "-1"}, {Cursor: "18446744073709551616"}, {Cursor: "0", Key: &bad}, {Cursor: "0", Pattern: strings.Repeat("?", 513)}} {
		if _, err := q.command(Target{}); err == nil {
			t.Fatal(q)
		}
	}
	for _, tc := range []struct {
		q         RedisQuery
		mode, arg string
	}{
		{RedisQuery{DB: 1, Cursor: "0", Key: &empty}, "detail", ""},
		{RedisQuery{Cursor: "0", Key: &arg}, "detail", "\x00\n"},
		{RedisQuery{Cursor: "18446744073709551615", Pattern: "*"}, "scan", "*"},
	} {
		cmd, err := tc.q.command(Target{Env: map[string]string{"REDIS_PASSWORD": "fake_secret"}})
		if err != nil || cmd[len(cmd)-3] != tc.mode || cmd[len(cmd)-1] != tc.arg || cmd[7] != "EVAL_RO" || strings.Contains(strings.Join(cmd, " "), "fake_secret") {
			t.Fatal(err)
		}
	}
}
func TestRedisReadFrames(t *testing.T) {
	frame := func(s string) []byte {
		h := []byte{1, 0, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
		return append(h, []byte(s)...)
	}
	data := append(frame("R26:string2:-11:31:00:0:3:"), frame("\x00\xff\n\n")...)
	p, err := readRedisFrames(bytes.NewReader(data))
	if err != nil || len(p.Items) != 1 || p.Items[0] != "AP8K" {
		t.Fatal(p, err)
	}
	for _, v := range [][]byte{nil, data[:len(data)-1], frame("ERR secret\n"), frame("LIMIT\n"), frame("R199:a\n"), frame("R1-1:a\n"), frame(strings.Repeat("x", 321*1024))} {
		if _, e := readRedisFrames(bytes.NewReader(v)); e == nil || strings.Contains(e.Error(), "secret") {
			t.Fatal(e)
		}
	}
}
