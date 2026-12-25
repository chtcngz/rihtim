package explorer

import (
	"context"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// A PostgreSQL whose own settings hold no password: its clients' settings do, most of the time.

// (jdbc:)postgresql://…, also with a driver's name (postgresql+asyncpg) or a pool's (r2dbc:pool:).
var postgresURL = regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|postgis|pgsql|timescale(?:db)?)(?:\+\w+)?://[^\s"'<>]+`)

// PostgresLogins are the logins the clients of the PostgreSQL connect to it with, the likeliest first:
// those of its own user (owner), who sees every database, then the others.
func (w Workspace) PostgresLogins(owner string) []Credential {
	var out []Credential
	seen := map[Credential]bool{}
	add := func(c Credential) {
		if c.User == "" {
			c.User = owner
		}
		login := Credential{User: c.User, Password: c.Password}
		if c.Password == "" || seen[login] {
			return
		}
		seen[login] = true
		login.Database = c.Database
		out = append(out, login)
	}
	for _, p := range w.Peers {
		hosts := hostNames(w.Target, p)
		for _, k := range envKeys(p) {
			for _, c := range postgresAddresses(p.Env[k], hosts) {
				add(c)
			}
			if c, ok := connectionString(p.Env[k], hosts); ok {
				add(c)
			}
		}
		for _, a := range argWords(p) {
			for _, c := range postgresAddresses(expand(p, a), hosts) {
				add(c)
			}
		}
		for _, c := range w.pairLogins(p, hosts, "POSTGRES", "POSTGRESQL", "PG") {
			add(c)
		}
		if f := p.Env["PGPASSFILE"]; f != "" {
			for _, c := range passFile(w.read(p, f), hosts) {
				add(c)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].User == owner && out[j].User != owner })
	return limitLogins(out)
}

// postgresAddresses are the logins of the addresses in s that name the target:
// scheme://user:password@host:port,host:port/database?user=…&password=….
func postgresAddresses(s string, hosts map[string]bool) []Credential {
	plain := func(v string) string {
		if d, err := url.PathUnescape(v); err == nil {
			return d
		}
		return v
	}
	var out []Credential
	for _, raw := range postgresURL.FindAllString(s, -1) {
		_, rest, _ := strings.Cut(strings.TrimRight(raw, ",;)]}"), "://")
		rest, query, _ := strings.Cut(rest, "?")
		var c Credential
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			user, password, _ := strings.Cut(rest[:at], ":")
			c.User, c.Password, rest = plain(user), plain(password), rest[at+1:]
		}
		servers, database, _ := strings.Cut(rest, "/")
		if !namesHost(hosts, servers) {
			continue
		}
		c.Database = plain(database)
		if q, err := url.ParseQuery(query); err == nil {
			if v := q.Get("user"); v != "" {
				c.User = v
			}
			if v := q.Get("password"); v != "" {
				c.Password = v
			}
		}
		out = append(out, c)
	}
	return out
}

// connectionString reads a driver's list of settings that names the target: .NET's
// (Host=db;Username=app;Password=x) or libpq's (host=db user=app password=x).
func connectionString(s string, hosts map[string]bool) (Credential, bool) {
	var parts []string
	switch {
	case !strings.Contains(s, "=") || strings.Contains(s, "://"):
		return Credential{}, false
	case strings.Contains(s, ";"):
		parts = strings.Split(s, ";")
	default:
		parts = shellWords(s)
	}
	var c Credential
	ours := false
	for _, part := range parts {
		name, v, _ := strings.Cut(part, "=")
		v = strings.TrimSpace(v)
		if len(v) > 1 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		switch strings.ToLower(strings.NewReplacer(" ", "", "_", "").Replace(name)) {
		case "host", "server", "datasource":
			ours = namesHost(hosts, v)
		case "user", "userid", "username", "uid":
			c.User = v
		case "password", "pwd":
			c.Password = v
		case "database", "dbname", "initialcatalog":
			c.Database = v
		}
	}
	return c, ours
}

// passFile reads a .pgpass: host:port:database:user:password. A line for any host (*) names no server.
func passFile(text string, hosts map[string]bool) []Credential {
	var out []Credential
	for _, line := range strings.Split(text, "\n") {
		// A colon or a backslash in a field is written after a backslash.
		var f []string
		var field strings.Builder
		escaped := false
		for _, r := range strings.TrimRight(line, "\r") {
			switch {
			case escaped:
				field.WriteRune(r)
				escaped = false
			case r == '\\':
				escaped = true
			case r == ':' && len(f) < 4:
				f = append(f, field.String())
				field.Reset()
			default:
				field.WriteRune(r)
			}
		}
		if f = append(f, field.String()); len(f) != 5 || !hosts[strings.ToLower(f[0])] {
			continue
		}
		for i := range f[:4] {
			if f[i] == "*" {
				f[i] = ""
			}
		}
		out = append(out, Credential{User: f[3], Password: f[4], Database: f[2]})
	}
	return out
}

type postgresAnswer int

const (
	postgresUnknown postgresAnswer = iota // no psql in it, or no answer to go by
	postgresRefused
	postgresNoDatabase // the login is right, the database is not there
	postgresOpen
)

// probePostgres asks the PostgreSQL, from inside its container, whether it lets this login in (no
// password: whether it asks for one). It asks at the container's own address on a network: the images
// let everyone in at 127.0.0.1, which says nothing of who comes over the network, as datacc does.
func probePostgres(ctx context.Context, eng Engine, t Target, c Credential) postgresAnswer {
	host := ""
	for _, name := range slices.Sorted(maps.Keys(t.Networks)) {
		if host = t.Networks[name].IP; host != "" {
			break
		}
	}
	if host == "" || t.Env["PGSERVICE"] != "" { // a service file has the last word on the server
		return postgresUnknown
	}
	// None of it on the command line, which the engine's events tell. The container's own libpq
	// settings are written over: they could name another server or password.
	env := []string{"PGPASSWORD=" + c.Password, "PGUSER=" + c.User, "PGDATABASE=" + c.Database, "PGHOST=" + host, "PGHOSTADDR=",
		"PGPORT=" + postgresConn(t, "").Port, "PGPASSFILE=/dev/null", "PGOPTIONS=", "PGCONNECT_TIMEOUT=3"}
	out, err := eng.ExecOutputAPI(ctx, t.ID, []string{"psql", "-X", "-w", "-A", "-t", "-c", "select 'rihtim' || '-in'"}, env)
	switch {
	case err != nil:
		return postgresUnknown
	case strings.Contains(out, "rihtim-in"):
		return postgresOpen
	case strings.Contains(out, "database ") && strings.Contains(out, "does not exist"):
		return postgresNoDatabase
	}
	for _, no := range []string{"authentication failed", "no password supplied", "no pg_hba.conf entry", "role "} {
		if strings.Contains(out, no) {
			return postgresRefused
		}
	}
	return postgresUnknown
}

// withPostgresLogin is the target with a login of its clients', where its own settings hold no password
// and it asks for one.
func (m *Manager) withPostgresLogin(ctx context.Context, eng Engine, t Target) Target {
	own := postgresConn(t, "")
	if own.Password != "" || probePostgres(ctx, eng, t, Credential{User: own.User, Database: own.Database}) != postgresRefused {
		return t
	}
	for _, c := range m.refusals.Without(t.ID, LoadWorkspace(ctx, eng, t).PostgresLogins(own.User)) {
		if c.Database == "" {
			c.Database = own.Database
		}
		switch probePostgres(ctx, eng, t, c) {
		case postgresNoDatabase:
			c.Database = "postgres" // every server has it
			fallthrough
		case postgresOpen:
			env := maps.Clone(t.Env)
			if env == nil {
				env = map[string]string{}
			}
			env["POSTGRES_USER"], env["POSTGRES_PASSWORD"], env["POSTGRES_DB"] = c.User, c.Password, c.Database
			t.Env = env
			return t
		case postgresRefused:
			m.refusals.Add(t.ID, c)
		}
	}
	return t
}
