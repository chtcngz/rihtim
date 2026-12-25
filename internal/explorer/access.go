package explorer

import (
	"context"
	"fmt"
)

// Access is how a database is reached from inside its own container.
type Access struct {
	Kind, Port     string
	User, Password string
	Database       string // PostgreSQL: the one its settings name
}

// String keeps the login out of logs and messages.
func (a Access) String() string { return a.Kind + " [login]" }

// GoString does the same for %#v.
func (a Access) GoString() string { return a.String() }

// Access finds a running container's database and the login for it, as opening its explorer does.
func (m *Manager) Access(ctx context.Context, eng Engine, containerID string) (Target, Access, error) {
	t, err := eng.ContainerDetailsAPI(ctx, containerID)
	if err != nil {
		return t, Access{}, err
	}
	if !t.Running {
		return t, Access{}, fmt.Errorf("%s is not running", t.Name)
	}
	kind := DetectType(m.providers, t)
	if kind == "postgres" {
		// Not a client's login: it may see less than the server's own user, whom the server lets in from
		// inside its container without a password.
		t = withPostgresFiles(ctx, eng, t)
	} else {
		t = m.withLogin(ctx, eng, kind, t)
	}
	switch kind {
	case "postgres":
		c := postgresConn(t, "")
		return t, Access{Kind: kind, Port: c.Port, User: c.User, Password: c.Password, Database: c.Database}, nil
	case "redis":
		a := Access{Kind: kind, Port: redisPort(t), Password: redisPassword(t)}
		if t.Auth != nil {
			a.User = t.Auth.User
		}
		return t, a, nil
	}
	return t, Access{}, fmt.Errorf("%s runs neither PostgreSQL nor Redis", t.Name)
}
