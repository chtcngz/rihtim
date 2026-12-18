package explorer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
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
	pr, err := postgresProfile(t, host)
	if err != nil {
		return nil, err
	}
	env, err := whodbEnv("POSTGRES", pr)
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: whodbImage, Env: env}, nil
}

// postgresProfile is the connection, from the official image's settings, then bitnami's.
func postgresProfile(t Target, host string) (whodbProfile, error) {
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
	return whodbProfile{Alias: displayName(t), Host: host, User: user, Password: password, Database: db, Port: port}, nil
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

// AutoLogin signs the session in with the connection's profile, so the tool opens connected: no
// login page. The session's cookies land in the proxy's jar (client's), which the panel's
// requests then carry.
//
// Where it cannot (a password the settings do not hold, as POSTGRES_PASSWORD_FILE), it returns its
// login page with the connection filled in but the password, which the developer types there.
func whodbAutoLogin(ctx context.Context, client *http.Client, base string, t Target, fallback url.Values) (string, error) {
	var start string
	var err error
	// The tool answers before it has read its profiles: a few tries, unless it refused.
	for i := 0; i < 10; i++ {
		if start, err = whodbSignIn(ctx, client, base, t); err == nil || ctx.Err() != nil {
			break
		}
		var refused errRefused
		if errors.As(err, &refused) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		return "/login?" + fallback.Encode(), err
	}
	return start, nil
}

func (p postgresProvider) AutoLogin(ctx context.Context, client *http.Client, base string, t Target) (string, error) {
	pr, err := postgresProfile(t, "")
	if err != nil {
		return "", err
	}
	return whodbAutoLogin(ctx, client, base, t, url.Values{"type": {"Postgres"}, "host": {fallbackHost(t)}, "username": {pr.User}, "database": {pr.Database}, "port": {pr.Port}})
}

func (p redisProvider) AutoLogin(ctx context.Context, client *http.Client, base string, t Target) (string, error) {
	return whodbAutoLogin(ctx, client, base, t, url.Values{"type": {"Redis"}, "host": {fallbackHost(t)}, "port": {redisPort(t)}})
}

// fallbackHost is how the tool reaches the target, for its login page.
func fallbackHost(t Target) string {
	if n, err := pickNetwork(t); err == nil {
		if h, err := hostOn(t, n); err == nil {
			return h
		}
	}
	return t.Name
}

// errRefused: the tool answered and refused the login (no use trying again).
type errRefused struct{ msg string }

func (e errRefused) Error() string { return e.msg }

func whodbSignIn(ctx context.Context, client *http.Client, base string, t Target) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"operationName": "LoginWithSourceProfile",
		"variables":     map[string]any{"profile": map[string]string{"Id": displayName(t)}},
		"query":         "mutation LoginWithSourceProfile($profile: SourceProfileLoginInput!) { LoginWithSourceProfile(profile: $profile) { Status } }",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/query", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Data struct {
			LoginWithSourceProfile *struct{ Status bool }
		}
		Errors []struct{ Message string }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("login: %s: %w", resp.Status, err)
	}
	if len(out.Errors) > 0 {
		return "", errRefused{"login: " + out.Errors[0].Message}
	}
	if out.Data.LoginWithSourceProfile == nil || !out.Data.LoginWithSourceProfile.Status {
		return "", errRefused{"login: refused"}
	}
	// Its tables (or keys): where its own login page goes once signed in.
	return "/storage-unit", nil
}
