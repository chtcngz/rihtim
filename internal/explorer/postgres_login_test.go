package explorer

import (
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestPostgresLogins(t *testing.T) {
	login := func(user, password, database string) Credential {
		return Credential{User: user, Password: password, Database: database}
	}
	one := func(user, password, database string) []Credential {
		return []Credential{login(user, password, database)}
	}
	cases := map[string]struct {
		env   map[string]string
		cmd   []string
		files map[string]string
		want  []Credential
	}{
		"url":                   {env: map[string]string{"DATABASE_URL": "postgres://app:p%40ss@db:5432/shop?sslmode=disable"}, want: one("app", "p@ss", "shop")},
		"a driver's url":        {env: map[string]string{"U": "postgresql+asyncpg://app:x@db/shop"}, want: one("app", "x", "shop")},
		"several servers":       {env: map[string]string{"U": "postgresql://app:x@db0:5432,db:5432/shop"}, want: one("app", "x", "shop")},
		"jdbc, in the query":    {env: map[string]string{"U": "jdbc:postgresql://db:5432/shop?user=app&password=a%26b"}, want: one("app", "a&b", "shop")},
		"jdbc, beside":          {env: map[string]string{"SPRING_DATASOURCE_URL": "jdbc:postgresql://db:5432/shop", "SPRING_DATASOURCE_USERNAME": "app", "SPRING_DATASOURCE_PASSWORD": "x"}, want: one("app", "x", "")},
		"on the command line":   {cmd: []string{"web", "--db=postgres://app:x@db/shop"}, want: one("app", "x", "shop")},
		"a variable in a shell": {env: map[string]string{"Z": "postgres://app:x@db/shop"}, cmd: []string{"sh", "-c", "web $Z"}, want: one("app", "x", "shop")},
		"beside the host":       {env: map[string]string{"DB_HOST": "db", "DB_USER": "app", "DB_PASSWORD": "x", "DB_NAME": "shop"}, want: one("app", "x", "shop")},
		"libpq's variables":     {env: map[string]string{"PGHOST": "db", "PGUSER": "app", "PGPASSWORD": "x", "PGDATABASE": "shop"}, want: one("app", "x", "shop")},
		"in a file":             {env: map[string]string{"DB_HOST": "db", "DB_USER": "app", "DB_PASSWORD_FILE": "/run/s"}, files: map[string]string{"app-id:/run/s": "x\n"}, want: one("app", "x", "")},
		"no user":               {env: map[string]string{"DB_HOST": "db:5432", "DB_PASSWORD": "x"}, want: one("postgres", "x", "")},
		".NET's":                {env: map[string]string{"ConnectionStrings__Shop": `Host=db;Port=5432;Database=shop;User Id=app;Password="x=1"`}, want: one("app", "x=1", "shop")},
		"libpq's":               {env: map[string]string{"DSN": "host=db user=app password='x y' dbname=shop"}, want: one("app", "x y", "shop")},
		"pgpass": {env: map[string]string{"PGPASSFILE": "/p"}, files: map[string]string{"app-id:/p": "*:*:*:any:no\nother:5432:*:app:no\ndb:5432:*:app:a\\:b\n"},
			want: one("app", "a:b", "")},
		"its own user first, once each": {env: map[string]string{"A": "postgres://app:x@db/shop", "B": "postgres://postgres:y@db/", "C": "postgres://app:x@db/other"},
			want: []Credential{login("postgres", "y", ""), login("app", "x", "shop")}},
		"three at most": {env: map[string]string{"A": "postgres://a:x@db/", "B": "postgres://b:x@db/", "C": "postgres://c:x@db/", "D": "postgres://d:x@db/"},
			want: []Credential{login("a", "x", ""), login("b", "x", ""), login("c", "x", "")}},
		"another server's": {env: map[string]string{"DATABASE_URL": "postgres://app:no@prod.example.com/shop?host=db", "DB_HOST": "db2", "DB_PASSWORD": "no",
			"C": "Host=db2;Username=app;Password=no", "D": "host=db2 user=app password=no", "POSTGRES_PASSWORD": "no"}},
		"no server named": {env: map[string]string{"POSTGRES_PASSWORD": "no", "POSTGRES_USER": "app"}},
		"no password":     {env: map[string]string{"DATABASE_URL": "postgres://app@db/shop"}},
	}
	for name, c := range cases {
		w := workspaceOf(c.files, service("db", "postgres:17", nil), service("app", "app", c.env, c.cmd...))
		if got := w.PostgresLogins("postgres"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q", name, plainLogins(got))
			for _, g := range got {
				t.Logf("%s %s %s", g.User, g.Password, g.Database)
			}
		}
	}
	far := service("app", "app", map[string]string{"DATABASE_URL": "postgres://app:no@db/shop"})
	far.Networks = map[string]docker.NetworkEndpoint{"other": {}}
	if got := workspaceOf(nil, service("db", "postgres:17", nil), far).PostgresLogins("postgres"); got != nil {
		t.Error("a service of another network")
	}
}

// fakePostgres answers psql as a PostgreSQL with the logins given ("user:password", ":" for one that
// asks for none) and the database shop.
func fakePostgres(t *testing.T, asked *[]string, logins ...string) func(string, []string, []string) string {
	return func(_ string, cmd, env []string) string {
		v := map[string]string{}
		for _, kv := range env {
			k, val, _ := strings.Cut(kv, "=")
			v[k] = val
		}
		if v["PGHOST"] != "172.20.0.9" {
			t.Errorf("asked at %q, where anyone may be let in", v["PGHOST"])
		}
		if strings.Contains(strings.Join(cmd, " "), "secret") {
			t.Error("the password is on the command line")
		}
		*asked = append(*asked, v["PGUSER"]+":"+v["PGPASSWORD"])
		const at = `psql: error: connection to server at "172.20.0.9", port 5432 failed: `
		switch {
		case slices.Contains(logins, ":"), slices.Contains(logins, v["PGUSER"]+":"+v["PGPASSWORD"]):
			if v["PGDATABASE"] == "gone" {
				return at + `FATAL:  database "gone" does not exist`
			}
			return "rihtim-in\n"
		case v["PGPASSWORD"] == "":
			return at + "fe_sendauth: no password supplied"
		}
		return at + `FATAL:  password authentication failed for user "` + v["PGUSER"] + `"`
	}
}

func TestDataccPostgresLogin(t *testing.T) {
	cases := map[string]struct {
		env          map[string]string
		server       []string
		peers        []string
		asked        []string
		again        []string // on the next opening
		user, pw, db string
	}{
		"its own settings hold it": {env: map[string]string{"POSTGRES_PASSWORD": "secret1"}, server: []string{"postgres:secret2"}, peers: []string{"postgres://postgres:secret2@db/shop"},
			user: "postgres", pw: "secret1", db: "postgres"},
		"it asks for none": {server: []string{":"}, peers: []string{"postgres://app:secret1@db/shop"}, asked: []string{"postgres:"}, again: []string{"postgres:"}, user: "postgres", db: "postgres"},
		"a client's": {env: map[string]string{"POSTGRES_USER": "root", "POSTGRES_DB": "main"}, server: []string{"app:secret2"}, peers: []string{"postgres://app:secret1@db/shop", "postgres://app:secret2@db/shop"},
			asked: []string{"root:", "app:secret1", "app:secret2"}, again: []string{"root:", "app:secret2"}, user: "app", pw: "secret2", db: "shop"},
		"a client's, its database is not there": {server: []string{"app:secret2"}, peers: []string{"postgres://app:secret2@db/gone"},
			asked: []string{"postgres:", "app:secret2"}, again: []string{"postgres:", "app:secret2"}, user: "app", pw: "secret2", db: "postgres"},
		"none works": {server: []string{"app:secret9"}, peers: []string{"postgres://app:secret1@db/shop"},
			asked: []string{"postgres:", "app:secret1"}, again: []string{"postgres:"}, user: "postgres", db: "postgres"},
	}
	for name, c := range cases {
		m, eng := newTestManager(t)
		eng.target, eng.others = service("db", "postgres:17", c.env), map[string]docker.ContainerDetails{}
		var asked []string
		eng.exec = fakePostgres(t, &asked, c.server...)
		for i, u := range c.peers {
			ct, d := sibling(string(rune('a'+i)), string(rune('a'+i)), "app", map[string]string{"DATABASE_URL": u})
			eng.listed = append(eng.listed, ct)
			eng.others[ct.ID] = d
		}
		for i, want := range [][]string{c.asked, c.again} {
			asked = nil
			got := postgresConn(m.withLogin(t.Context(), eng, "postgres", eng.target), "")
			if got.User != c.user || got.Password != c.pw || got.Database != c.db || !slices.Equal(asked, want) {
				t.Errorf("%s, opening %d: %s %s %s, asked %q", name, i+1, got.User, got.Password, got.Database, asked)
			}
		}
		if len(eng.target.Env) != len(c.env) {
			t.Error(name, "the container's settings were changed")
		}
		// A backup is made as the server's own user, who may see more than a client's.
		asked = nil
		if _, a, err := m.Access(t.Context(), eng, eng.target.ID); err != nil || len(asked) != 0 || a.User != postgresConn(eng.target, "").User {
			t.Errorf("%s: a backup's login is %s, asked %q, %v", name, a.User, asked, err)
		}
	}
}

// What a real PostgreSQL answers, whose settings hold no password.
func TestPostgresLoginReal(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil || exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	const project = "rihtim-pglogin-test"
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).Output()
		if err != nil {
			t.Fatalf("docker %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("docker", "pull", "-q", "postgres:16-alpine").CombinedOutput(); err != nil && exec.Command("docker", "image", "inspect", "postgres:16-alpine").Run() != nil {
		t.Skipf("no image: %s", out)
	}
	docker("network", "create", project)
	t.Cleanup(func() { exec.Command("docker", "network", "rm", project).Run() })
	run := func(name string, args ...string) string {
		id := docker(append([]string{"run", "-d", "--network", project, "--network-alias", name, "--label", "com.docker.compose.project=" + project,
			"--label", "com.docker.compose.service=" + name}, args...)...)
		t.Cleanup(func() { exec.Command("docker", "rm", "-fv", id).Run() })
		return id
	}
	// The password is given to the first start only, by a script: the settings do not tell it.
	db := run("db", "--entrypoint", "sh", "postgres:16-alpine", "-c", "POSTGRES_PASSWORD=own-pw exec docker-entrypoint.sh postgres")
	sql := func(q string) error {
		return exec.Command("docker", "exec", db, "psql", "-h", "127.0.0.1", "-U", "postgres", "-c", q).Run()
	}
	for start := time.Now(); sql("select 1") != nil; time.Sleep(200 * time.Millisecond) {
		if time.Since(start) > time.Minute {
			t.Fatal("PostgreSQL did not start")
		}
	}
	for _, q := range []string{"create role app login password 'app-pw'", "create database shop owner app"} {
		if err := sql(q); err != nil {
			t.Fatal(err)
		}
	}
	m, err := NewManager(func() (Engine, error) { return cl, nil })
	if err != nil {
		t.Fatal(err)
	}
	found := func() pgConn {
		t.Helper()
		target, err := cl.ContainerDetailsAPI(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		return postgresConn(m.withLogin(t.Context(), cl, "postgres", target), "")
	}
	run("old", "-e", "DATABASE_URL=postgres://app:old@db:5432/shop", "postgres:16-alpine", "sleep", "600")
	if c := found(); c.Password != "" || c.User != "postgres" {
		t.Fatalf("a wrong password was taken: %s", c.User)
	}
	run("web", "-e", "DB_HOST=db", "-e", "DB_USER=app", "-e", "DB_PASSWORD=app-pw", "-e", "DB_NAME=shop", "postgres:16-alpine", "sleep", "600")
	if c := found(); c.User != "app" || c.Password != "app-pw" || c.Database != "shop" {
		t.Fatalf("a client's login: %s %s", c.User, c.Database)
	}
	run("admin", "-e", "PG_URL=postgres://postgres:own-pw@db/gone", "postgres:16-alpine", "sleep", "600")
	if c := found(); c.User != "postgres" || c.Password != "own-pw" || c.Database != "postgres" {
		t.Fatalf("its own user's login: %s %s", c.User, c.Database)
	}
}
