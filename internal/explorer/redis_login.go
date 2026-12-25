package explorer

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// datacc connects to the PostgreSQL and the Redis it is given at start, and its own Connect dialog
// asks for a login that is missing. What the container's environment and command line say outright
// is read by datacc.go; here is what is kept in files, or by the clients (a PostgreSQL's: postgres_login.go).

type redisAnswer int

const (
	redisUnknown redisAnswer = iota // no redis-cli in it, or no answer to go by
	redisRefused
	redisOpen
)

// probeRedis asks the Redis, from inside its container, whether it lets this login in (none: whether
// it asks for one).
func probeRedis(ctx context.Context, eng Engine, t Target, c Credential) redisAnswer {
	cmd := []string{"redis-cli", "-h", "127.0.0.1", "-p", redisPort(t)}
	if c.User != "" {
		cmd = append(cmd, "--user", c.User)
	}
	var env []string
	if c.Password != "" {
		env = []string{"REDISCLI_AUTH=" + c.Password}
	}
	out, err := eng.ExecOutputAPI(ctx, t.ID, append(cmd, "PING"), env)
	if err != nil {
		return redisUnknown
	}
	for _, no := range []string{"NOAUTH", "WRONGPASS", "AUTH failed", "invalid password", "Unrecognized option"} {
		if strings.Contains(out, no) {
			return redisRefused
		}
	}
	if strings.Contains(out, "PONG") || strings.Contains(out, "NOPERM") {
		return redisOpen
	}
	return redisUnknown
}

// withLogin is the target with the login datacc is to be given, where its settings do not hold it
// outright. One that finds none is left as it is: datacc asks.
func (m *Manager) withLogin(ctx context.Context, eng Engine, kind string, t Target) Target {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	switch kind {
	case "postgres":
		return m.withPostgresLogin(ctx, eng, withPostgresFiles(ctx, eng, t))
	case "redis":
	default:
		return t
	}
	if pw := redisPassword(t); pw != "" && !strings.HasPrefix(pw, "$") && !strings.HasPrefix(pw, "`") {
		return t
	}
	w := aloneWorkspace(ctx, eng, t)
	if pw := w.redisOwnPassword(); pw != "" {
		t.Auth = &docker.ServiceLogin{Password: pw}
		return t
	}
	// Most have no password at all: one question, and no other container is looked at.
	if probeRedis(ctx, eng, t, Credential{}) != redisRefused {
		return t
	}
	for _, c := range m.refusals.Without(t.ID, LoadWorkspace(ctx, eng, t).RedisLogins()) {
		switch probeRedis(ctx, eng, t, c) {
		case redisOpen:
			t.Auth = &docker.ServiceLogin{User: c.User, Password: c.Password}
			return t
		case redisRefused:
			m.refusals.Add(t.ID, c)
		}
	}
	return t
}

// withPostgresFiles reads the official image's settings that are kept in files
// (POSTGRES_PASSWORD_FILE, a compose secret).
func withPostgresFiles(ctx context.Context, eng Engine, t Target) Target {
	w, env := aloneWorkspace(ctx, eng, t), maps.Clone(t.Env)
	for _, k := range []string{"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB", "POSTGRESQL_PASSWORD", "POSTGRESQL_POSTGRES_PASSWORD"} {
		if t.Env[k+"_FILE"] != "" {
			env[k] = w.secret(t, k)
		}
	}
	t.Env = env
	return t
}
