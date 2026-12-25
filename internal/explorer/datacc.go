package explorer

import (
	"regexp"
	"strconv"
	"strings"
)

// datacc (getccapps/datacc) opens a PostgreSQL, a Redis, a Kafka or a NATS, connected at start from its
// environment (PG_*, REDIS_*, KAFKA_*, NATS_*): no login of its own to sign in to. It serves its UI with relative paths, so it
// is given its requests with the proxy's base path taken off (it is no BasePather), and it wants
// its AUTH_TOKEN in a header on its API, which the proxy adds (TokenAuther): the tool's port, on
// the engine's loopback, answers no one else.

const (
	dataccImage   = "getccapps/datacc:latest"
	dataccArchive = "tools/datacc.tar.gz"
	dataccPort    = "8080"
)

type dataccBase struct{}

func (dataccBase) ImageSpec() (string, string) { return dataccImage, dataccArchive }
func (dataccBase) InternalPort() string        { return dataccPort }
func (dataccBase) AuthToken(token string) ([]string, string) {
	return []string{"AUTH_TOKEN=" + token}, "X-Auth-Token"
}

// startWith tells datacc which engine's screen to open with: the opened service's, where its
// companion (CompanionEnv) is connected too. A datacc that does not know it opens PostgreSQL's.
func startWith(engine string) string { return "DEFAULT_ENGINE=" + engine }

// --- PostgreSQL -------------------------------------------------------------------------------------

type postgresProvider struct{ dataccBase }

var postgresImages = map[string]bool{
	"postgres":          true, // the official image
	"postgresql":        true, // bitnami
	"postgis":           true, // postgis/postgis
	"timescaledb":       true,
	"timescaledb-ha":    true,
	"pgvector":          true, // pgvector/pgvector
	"postgresql-repmgr": true, // bitnami
	"supabase-postgres": true,
}

func (postgresProvider) Type() string { return "postgres" }

func (postgresProvider) Detect(t Target) bool {
	if postgresImages[imageBase(t.Image)] {
		return true
	}
	// The official image (and those built on it) says its version in its environment.
	if envOf(t, "PG_MAJOR", "PG_VERSION") != "" {
		return true
	}
	return exposes(t, 5432)
}

// pgConn is the connection datacc is given.
type pgConn struct{ Host, Port, User, Password, Database string }

func (postgresProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: dataccImage, Env: append(postgresEnv(t, host), startWith("postgres"))}, nil
}

func postgresEnv(t Target, host string) []string {
	c := postgresConn(t, host)
	return []string{
		"PG_HOST=" + c.Host,
		"PG_PORT=" + c.Port,
		"PG_USER=" + c.User,
		"PG_PASSWORD=" + c.Password,
		"PG_DATABASE=" + c.Database,
	}
}

// postgresConn is the connection, from the official image's settings, then bitnami's. Where the
// password is not in them, nor in a file they name, nor with its clients (withLogin), datacc's own Connect dialog asks for it.
func postgresConn(t Target, host string) pgConn {
	user := envOf(t, "POSTGRES_USER", "POSTGRESQL_USERNAME")
	password := envOf(t, "POSTGRES_PASSWORD", "POSTGRESQL_PASSWORD")
	if user == "" {
		user = "postgres"
		if password == "" {
			password = envOf(t, "POSTGRESQL_POSTGRES_PASSWORD")
		}
	}
	// The official image names the database as its user where POSTGRES_DB is not set.
	db := envOf(t, "POSTGRES_DB", "POSTGRESQL_DATABASE")
	if db == "" {
		db = user
	}
	port := envOf(t, "PGPORT", "POSTGRESQL_PORT_NUMBER")
	if _, err := strconv.Atoi(port); err != nil {
		port = "5432"
	}
	return pgConn{Host: host, Port: port, User: user, Password: password, Database: db}
}

// --- Redis ------------------------------------------------------------------------------------------

type redisProvider struct{ dataccBase }

var redisImages = map[string]bool{
	"redis":              true,
	"redis-stack":        true,
	"redis-stack-server": true,
	"valkey":             true, // valkey/valkey, bitnami/valkey
	"keydb":              true,
	"dragonfly":          true,
}

func (redisProvider) Type() string { return "redis" }

func (redisProvider) Detect(t Target) bool {
	if redisImages[imageBase(t.Image)] {
		return true
	}
	if envOf(t, "REDIS_VERSION", "VALKEY_VERSION") != "" {
		return true
	}
	return exposes(t, 6379)
}

var (
	redisPortArg = regexp.MustCompile(`--port[= ]+["']?(\d+)`)
	redisPassArg = regexp.MustCompile(`--requirepass[= ]+("[^"]*"|'[^']*'|\S+)`)
)

// redisArgs: the server's command line, and the flags the images take from their environment
// (REDIS_ARGS of redis-stack, REDIS_EXTRA_FLAGS / VALKEY_EXTRA_FLAGS of bitnami).
func redisArgs(t Target) string {
	parts := []string{commandLine(t)}
	for _, k := range []string{"REDIS_ARGS", "REDIS_EXTRA_FLAGS", "VALKEY_EXTRA_FLAGS", "KEYDB_ARGS"} {
		if v := t.Env[k]; v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}

// redisPassword is --requirepass of its command line (a $VARIABLE read from its environment), or
// REDIS_PASSWORD; "" where it has none. A login found for it (withLogin) comes first.
func redisPassword(t Target) string {
	if t.Auth != nil {
		return t.Auth.Password
	}
	if m := redisPassArg.FindStringSubmatch(redisArgs(t)); m != nil {
		return expand(t, strings.Trim(m[1], `"'`))
	}
	return envOf(t, "REDIS_PASSWORD", "VALKEY_PASSWORD", "KEYDB_PASSWORD")
}

func redisPort(t Target) string {
	if m := redisPortArg.FindStringSubmatch(redisArgs(t)); m != nil {
		return m[1]
	}
	if v := envOf(t, "REDIS_PORT_NUMBER", "VALKEY_PORT_NUMBER"); v != "" {
		if _, err := strconv.Atoi(v); err == nil {
			return v
		}
	}
	return "6379"
}

func (redisProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: dataccImage, Env: append(redisEnv(t, host), startWith("redis"))}, nil
}

func redisEnv(t Target, host string) []string {
	env := []string{"REDIS_HOST=" + host, "REDIS_PORT=" + redisPort(t)}
	if pw := redisPassword(t); pw != "" {
		env = append(env, "REDIS_PASSWORD="+pw)
	}
	if t.Auth != nil && t.Auth.User != "" {
		env = append(env, "REDIS_USERNAME="+t.Auth.User)
	}
	return env
}

// CompanionEnv connects datacc to the workspace's other services too, one of each kind, so that its
// engine switch has them at hand. A Kafka that asks for a login its settings do not hold is left out.
// (A NATS is the Manager's: companions.)
func (dataccBase) CompanionEnv(kind string, t Target, network string) ([]string, bool) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, false
	}
	switch kind {
	case "postgres":
		return postgresEnv(t, host), true
	case "redis":
		return redisEnv(t, host), true
	case "kafka":
		env, err := kafkaEnv(t, network, nil)
		return env, err == nil
	}
	return nil, false
}

// DataccImage is the image of the services' UI (datacc): where a pull of it goes is where
// the tools' pulls go.
func DataccImage() string { return dataccImage }
