package explorer

import (
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

// fakeRedis answers redis-cli as a Redis with the logins given ("user:password") does.
func fakeRedis(asked *[]string, logins ...string) func(string, []string, []string) string {
	return func(_ string, cmd, env []string) string {
		user, password := "", ""
		if i := slices.Index(cmd, "--user"); i >= 0 {
			user = cmd[i+1]
		}
		if len(env) > 0 {
			password = strings.TrimPrefix(env[0], "REDISCLI_AUTH=")
		}
		*asked = append(*asked, user+":"+password)
		if strings.Contains(strings.Join(cmd, " "), "secret") {
			return "the password is on the command line"
		}
		switch {
		case len(logins) == 0 || slices.Contains(logins, user+":"+password):
			return "PONG\n"
		case password == "":
			return "(error) NOAUTH Authentication required.\n"
		}
		return "Warning: AUTH failed\n(error) NOAUTH Authentication required.\n"
	}
}

func TestDataccRedisLogin(t *testing.T) {
	app := func(name, url string) (docker.Container, docker.ContainerDetails) {
		return sibling(name, name, "app", map[string]string{"REDIS_URL": url})
	}
	cases := map[string]struct {
		cmd      []string
		files    map[string]string
		server   []string // its logins; none: open
		peers    []string // their Redis addresses
		asked    []string
		user, pw string
	}{
		"open, a client's setting is old": {peers: []string{"redis://:secret-old@redis"}, asked: []string{":"}},
		"on the command line":             {cmd: []string{"redis-server", "--requirepass", "secret1"}, server: []string{":secret1"}, pw: "secret1"},
		"in a file": {cmd: []string{"sh", "-c", `redis-server --requirepass "$(cat /run/pw)"`}, files: map[string]string{"abc123:/run/pw": "secret2\n"},
			server: []string{":secret2"}, pw: "secret2"},
		"in its configuration": {cmd: []string{"redis-server", "/etc/r.conf"}, files: map[string]string{"abc123:/etc/r.conf": "requirepass secret3"},
			server: []string{":secret3"}, asked: []string{":", ":secret3"}, pw: "secret3"},
		"its clients'": {server: []string{"app:secret5"}, peers: []string{"redis://:secret4@redis", "redis://app:secret5@redis"},
			asked: []string{":", ":secret4", "app:secret5"}, user: "app", pw: "secret5"},
		"none works, and three are enough": {server: []string{":secret9"}, peers: []string{"redis://a:secret1@redis", "redis://b:secret2@redis", "redis://c:secret3@redis", "redis://:secret9@redis"},
			asked: []string{":", "a:secret1", "b:secret2", "c:secret3"}},
	}
	for name, c := range cases {
		m, eng := newTestManager(t)
		eng.target = service("redis", "redis:7", nil, c.cmd...)
		eng.target.ID, eng.target.NetworkMode = "abc123", "shop_default"
		eng.files, eng.others = c.files, map[string]docker.ContainerDetails{}
		var asked []string
		eng.exec = fakeRedis(&asked, c.server...)
		for i, u := range c.peers {
			ct, d := app(string(rune('a'+i)), u)
			eng.listed = append(eng.listed, ct)
			eng.others[ct.ID] = d
		}
		openReady(t, m)
		e := envOf2(eng.specs[0])
		if e["REDIS_USERNAME"] != c.user || e["REDIS_PASSWORD"] != c.pw || !slices.Equal(asked, c.asked) {
			t.Errorf("%s: %q %q, asked %q", name, e["REDIS_USERNAME"], e["REDIS_PASSWORD"], asked)
		}
	}
}

// A Redis with no redis-cli in its image tells nothing: datacc opens it as before, and asks.
func TestDataccRedisWithoutCLI(t *testing.T) {
	m, eng := newTestManager(t)
	eng.target = target("redis:7", nil)
	openReady(t, m)
	if e := envOf2(eng.specs[0]); e["REDIS_HOST"] == "" || e["REDIS_PASSWORD"] != "" {
		t.Fatalf("%v", e)
	}
}

func TestDataccPostgresFiles(t *testing.T) {
	m, eng := newTestManager(t)
	env := map[string]string{"POSTGRES_USER": "shop", "POSTGRES_PASSWORD_FILE": "/run/secrets/pg", "POSTGRES_DB_FILE": "/gone"}
	eng.target = target("postgres:16", env)
	eng.files = map[string]string{"abc123:/run/secrets/pg": "s3cret\n"}
	openReady(t, m)
	if e := envOf2(eng.specs[0]); e["PG_USER"] != "shop" || e["PG_PASSWORD"] != "s3cret" || e["PG_DATABASE"] != "shop" {
		t.Fatalf("%v", e)
	}
	if len(env) != 3 {
		t.Fatal("the container's own settings were changed")
	}
}
