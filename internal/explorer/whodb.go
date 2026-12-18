package explorer

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// WhoDB (clidey/whodb) opens a PostgreSQL or a Redis, with its connection given as a profile in
// its environment (WHODB_POSTGRES, WHODB_REDIS).

const (
	whodbImage   = "clidey/whodb:latest"
	whodbArchive = "tools/whodb.tar.gz"
	whodbPort    = "8080"
)

// whodbProfile is one connection of WHODB_<TYPE>'s JSON list.
type whodbProfile struct {
	Alias    string `json:"alias"`
	Host     string `json:"host"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	Database string `json:"database,omitempty"`
	Port     string `json:"port"`
}

func whodbEnv(kind string, p whodbProfile) ([]string, error) {
	data, err := json.Marshal([]whodbProfile{p})
	if err != nil {
		return nil, err
	}
	return []string{
		"WHODB_" + kind + "=" + string(data),
		// Offline: no update check, no usage reports.
		"WHODB_DISABLE_UPDATE_CHECK=true",
		"WHODB_HEARTBEAT_DISABLED=true",
	}, nil
}

type whodbBase struct{}

func (whodbBase) ImageSpec() (string, string) { return whodbImage, whodbArchive }
func (whodbBase) InternalPort() string        { return whodbPort }
func (whodbBase) BasePathEnv(basePath string) []string {
	return []string{"WHODB_BASE_PATH=" + basePath}
}

// WhoDB keeps its session in a SameSite=Strict cookie and wants its CSRF cookie back in a header.
func (whodbBase) CSRFEcho() (string, string) { return "whodb_csrf", "X-Csrf-Token" }

// --- PostgreSQL -------------------------------------------------------------------------------------

type postgresProvider struct{ whodbBase }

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

func (postgresProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	// The official image's names, then bitnami's.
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
	env, err := whodbEnv("POSTGRES", whodbProfile{Alias: displayName(t), Host: host, User: user, Password: password, Database: db, Port: port})
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: whodbImage, Env: env}, nil
}

// --- Redis ------------------------------------------------------------------------------------------

type redisProvider struct{ whodbBase }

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
// REDIS_PASSWORD; "" where it has none.
func redisPassword(t Target) string {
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
	env, err := whodbEnv("REDIS", whodbProfile{Alias: displayName(t), Host: host, Password: redisPassword(t), Port: redisPort(t)})
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: whodbImage, Env: env}, nil
}
