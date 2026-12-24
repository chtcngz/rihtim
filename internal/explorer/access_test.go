package explorer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestAccess(t *testing.T) {
	cases := map[string]struct {
		target docker.ContainerDetails
		want   Access
	}{
		"official PostgreSQL": {service("db", "postgres:17", map[string]string{"POSTGRES_USER": "own", "POSTGRES_PASSWORD_FILE": "/run/pw"}),
			Access{Kind: "postgres", Port: "5432", User: "own", Password: "secret1", Database: "own"}},
		"bitnami's": {service("db", "bitnami/postgresql:16", map[string]string{"POSTGRESQL_PASSWORD": "secret2", "POSTGRESQL_DATABASE": "shop", "POSTGRESQL_PORT_NUMBER": "5500"}),
			Access{Kind: "postgres", Port: "5500", User: "postgres", Password: "secret2", Database: "shop"}},
		"Redis": {service("cache", "redis:7", nil, "redis-server", "--requirepass", "secret3", "--port", "7000"),
			Access{Kind: "redis", Port: "7000", Password: "secret3"}},
	}
	for name, c := range cases {
		m, eng := newTestManager(t)
		eng.target, eng.files = c.target, map[string]string{"abc123:/run/pw": "secret1\n"}
		eng.target.ID, eng.target.Running = "abc123", true
		_, got, err := m.Access(t.Context(), eng, "abc123")
		if err != nil || got != c.want {
			t.Errorf("%s: %#v %v", name, got, err)
		}
		if s := fmt.Sprintf("%v %+v %#v", got, got, got); strings.Contains(s, "secret") {
			t.Error("the password is printed:", s)
		}
	}
	m, eng := newTestManager(t)
	eng.target = service("web", "nginx", nil)
	eng.target.Running = true
	if _, _, err := m.Access(t.Context(), eng, "x"); err == nil {
		t.Error("a container with no database")
	}
	eng.target = service("db", "postgres:17", nil)
	eng.target.Running = false
	if _, _, err := m.Access(t.Context(), eng, "x"); err == nil {
		t.Error("a stopped database")
	}
}
