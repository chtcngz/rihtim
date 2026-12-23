package explorer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestReadRedisProbe(t *testing.T) {
	frame := func(stream byte, s string) []byte {
		h := []byte{stream, 0, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
		return append(h, s...)
	}
	cases := map[string]redisAnswer{
		"RIHTIM-OK\n":                       redisOpen,
		"NOAUTH Authentication required.\n": redisRefused,
		"NOPERM User app has no permissions to run the 'eval_ro' command\n": redisLimited,
		"ERR unknown command 'EVAL_RO'\n":                                   redisLimited,
		"exec: redis-cli: not found":                                        redisUnknown,
		"":                                                                  redisUnknown,
	}
	for in, want := range cases {
		if got := readRedisProbe(bytes.NewReader(frame(1, in))); got != want {
			t.Errorf("%q = %v, want %v", in, got, want)
		}
	}
	// The warning of a password no one asked for comes on the error stream, the answer after it.
	noisy := append(frame(2, "AUTH failed: ERR AUTH <password> called without any password configured\n"), frame(1, "RIHTIM-OK\n")...)
	if got := readRedisProbe(bytes.NewReader(noisy)); got != redisRefused {
		t.Errorf("noisy = %v", got)
	}
}

func TestChooseRedisLogin(t *testing.T) {
	none := docker.ServiceLogin{}
	pw := docker.ServiceLogin{Password: "good"}
	app := docker.ServiceLogin{User: "app", Password: "good"}
	found := []Credential{{Password: "bad"}, {User: "app", Password: "good"}, {Password: "good"}}
	cases := map[string]struct {
		answers map[docker.ServiceLogin]redisAnswer
		want    *docker.ServiceLogin
		err     error
		looked  bool
	}{
		"no password":            {map[docker.ServiceLogin]redisAnswer{none: redisOpen}, &none, nil, false},
		"silent":                 {nil, nil, nil, false},
		"full before limited":    {map[docker.ServiceLogin]redisAnswer{none: redisRefused, app: redisLimited, pw: redisOpen}, &pw, nil, true},
		"limited":                {map[docker.ServiceLogin]redisAnswer{none: redisRefused, app: redisLimited}, &app, nil, true},
		"limited over anonymous": {map[docker.ServiceLogin]redisAnswer{none: redisLimited, app: redisLimited}, &app, nil, true},
		"none works":             {map[docker.ServiceLogin]redisAnswer{none: redisRefused}, nil, ErrRedisLogin, true},
	}
	for name, c := range cases {
		looked := false
		got, err := chooseRedisLogin(func() []Credential { looked = true; return found },
			func(a docker.ServiceLogin) redisAnswer { return c.answers[a] })
		if !errors.Is(err, c.err) || (got == nil) != (c.want == nil) || got != nil && *got != *c.want || looked != c.looked {
			t.Errorf("%s: %v %v looked=%v", name, got, err, looked)
		}
	}
}
