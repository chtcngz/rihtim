package explorer

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

// ErrRedisLogin: the Redis asks for a login and the workspace holds none that works.
var ErrRedisLogin = errors.New("Redis asks for a login.")

type redisAnswer int

const (
	redisUnknown redisAnswer = iota // no answer to go by
	redisRefused
	redisLimited // signed in, but it may not run what the browser runs
	redisOpen
)

// readRedisProbe reads redis-cli's words, its errors included. A password given to a server that
// has none is refused too: every later answer would carry its warning.
func readRedisProbe(r io.Reader) redisAnswer {
	var out strings.Builder
	var h [8]byte
	for out.Len() < 64<<10 {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			break
		}
		if _, err := io.CopyN(&out, r, min(int64(binary.BigEndian.Uint32(h[4:])), 64<<10)); err != nil {
			break
		}
	}
	text := out.String()
	for _, no := range []string{"NOAUTH", "WRONGPASS", "AUTH failed", "invalid password", "Unrecognized option"} {
		if strings.Contains(text, no) {
			return redisRefused
		}
	}
	switch {
	case strings.Contains(text, "RIHTIM-OK"):
		return redisOpen
	case strings.Contains(text, "NOPERM"), strings.Contains(text, "unknown command"):
		return redisLimited
	}
	return redisUnknown
}

func probeRedis(ctx context.Context, cl *docker.Client, t Target, auth docker.ServiceLogin) redisAnswer {
	t.Auth = &auth
	answer := redisUnknown
	cmd := []string{"redis-cli", "-h", "127.0.0.1", "-p", redisPort(t), "--raw", "EVAL_RO", "return 'RIHTIM-OK'", "0"}
	if err := redisExec(ctx, cl, t, cmd, "", func(r io.Reader) error { answer = readRedisProbe(r); return nil }); err != nil {
		return redisUnknown
	}
	return answer
}

// CheckRedisLogin tries a login the developer typed.
func CheckRedisLogin(ctx context.Context, cl *docker.Client, t Target, auth docker.ServiceLogin) error {
	if strings.ContainsAny(auth.User+auth.Password, "\x00\r\n") || strings.HasPrefix(auth.User, "-") || probeRedis(ctx, cl, t, auth) == redisRefused {
		return ErrRedisLogin
	}
	return nil
}

// FindRedisLogin is the login of the Redis, found in the workspace and tried on it: the first that
// can use the browser, else one that signs in; an empty one where the Redis asks for none.
// ErrRedisLogin: only the developer knows it. A Redis that tells nothing is left as it was (nil),
// for the read to say what is wrong.
func FindRedisLogin(ctx context.Context, cl *docker.Client, t Target) (*docker.ServiceLogin, error) {
	return chooseRedisLogin(func() []Credential { return LoadWorkspace(ctx, cl, t).RedisLogins() },
		func(auth docker.ServiceLogin) redisAnswer { return probeRedis(ctx, cl, t, auth) })
}

func chooseRedisLogin(logins func() []Credential, probe func(docker.ServiceLogin) redisAnswer) (*docker.ServiceLogin, error) {
	// Most have no password at all: one question, and no other container is looked at.
	var limited *docker.ServiceLogin
	switch probe(docker.ServiceLogin{}) {
	case redisUnknown:
		return nil, nil
	case redisOpen:
		return &docker.ServiceLogin{}, nil
	case redisLimited:
		limited = &docker.ServiceLogin{}
	}
	for _, c := range logins() {
		auth := docker.ServiceLogin{User: c.User, Password: c.Password}
		if strings.HasPrefix(auth.User, "-") {
			continue
		}
		switch probe(auth) {
		case redisOpen:
			return &auth, nil
		case redisLimited:
			if limited == nil || *limited == (docker.ServiceLogin{}) {
				limited = &auth
			}
		}
	}
	if limited != nil {
		return limited, nil
	}
	return nil, ErrRedisLogin
}
