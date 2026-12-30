package explorer

import (
	"context"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestPostgresPlace(t *testing.T) {
	type place struct {
		host     string
		port     int
		database string
	}
	cases := map[string]place{
		"jdbc:postgresql://db:5433/shop?ssl=false":       {"db", 5433, "shop"},
		"url jdbc:p6spy:postgresql://db/shop%20two":      {"db", 5432, "shop two"},
		"postgres://u:p@ss@db.example.com:6000,b:1/x":    {"db.example.com", 6000, "x"},
		"jdbc:postgresql://[fe80::1]:5432/a":             {"fe80::1", 5432, "a"},
		"jdbc:postgresql://127.0.0.1:18432/shop":         {"localhost", 18432, "shop"},
		"jdbc:postgresql://db":                           {"db", 5432, ""},
		"jdbc:h2:mem:x":                                  {},
		"took 3ms | connection 1| url jdbc:mysql://db/x": {},
	}
	for in, want := range cases {
		h, p, d := postgresPlace(in)
		if (place{h, p, d}) != want {
			t.Errorf("%s: %s %d %s, want %+v", in, h, p, d, want)
		}
	}
}

func TestSQLTargets(t *testing.T) {
	m, eng := newTestManager(t)
	eng.others = map[string]docker.ContainerDetails{}
	add := func(id, name, image, ip string, public int, cmd ...string) docker.ContainerDetails {
		c, d := sibling(id, name, image, map[string]string{}, cmd...)
		d.Networks = map[string]docker.NetworkEndpoint{"shop_default": {IP: ip, Aliases: []string{name}}}
		if public > 0 {
			c.Ports = []docker.Port{{Public: public, Private: 5432, Protocol: "tcp"}}
		}
		eng.listed = append(eng.listed, c)
		eng.others[id] = d
		return d
	}
	add("d1", "db", "postgres:16", "172.20.0.2", 18432, "docker-entrypoint.sh", "postgres")
	add("d2", "reports", "postgres:16", "172.20.0.3", 0, "docker-entrypoint.sh", "postgres")
	add("j1", "backup", "postgres:16", "172.20.0.4", 0, "pg_dump", "-h", "db")
	add("b1", "pooler", "edoburu/pgbouncer", "172.20.0.5", 0)
	from := add("s1", "orders", "orders:1", "172.20.0.6", 0, "java")

	cases := []struct{ address, env, want string }{
		{"jdbc:postgresql://db:5432/shop", "", "d1/shop"},
		{"jdbc:postgresql://reports/r", "jdbc:postgresql://db/shop", "d2/r"}, // the log's own word counts
		{"jdbc:postgresql://172.20.0.3/r", "", "d2/r"},
		{"jdbc:postgresql://host.docker.internal:18432/shop", "", "d1/shop"},
		{"", "jdbc:postgresql://db/shop", "d1/shop"},
		{"", "", "d1/ d2/"},
		{"jdbc:postgresql://pooler:6432/shop", "", "d1/shop d2/shop"},
		{"jdbc:postgresql://db.example.com/shop", "", "error"},
		{"jdbc:postgresql://localhost:9999/shop", "", "d1/shop d2/shop"},
		{"jdbc:mysql://db/shop", "", "error"},
	}
	for _, c := range cases {
		from.Env = map[string]string{"SPRING_DATASOURCE_URL": c.env}
		list, err := m.SQLTargets(context.Background(), from, c.address)
		var got []string
		for _, x := range list {
			got = append(got, x.ID+"/"+x.Database)
		}
		if err != nil {
			got = []string{"error"}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%q, %q: %v %v, want %s", c.address, c.env, got, err, c.want)
		}
	}
	eng.listed = nil
	from.Env = nil
	if _, err := m.SQLTargets(context.Background(), from, ""); err == nil {
		t.Error("no PostgreSQL, no error")
	}
}
