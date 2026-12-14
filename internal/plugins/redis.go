package plugins

import (
	"encoding/json"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
)

// Images of Redis servers (and the ones that speak its protocol), by the last part of their
// repository, without the tag.
var redisImages = map[string]bool{
	"redis":              true, // redis, bitnami/redis
	"redis-stack":        true, // redis/redis-stack
	"redis-stack-server": true,
	"valkey":             true, // valkey/valkey, bitnami/valkey
	"keydb":              true, // eqalpha/keydb
	"dragonfly":          true, // docker.dragonflydb.io/dragonflydb/dragonfly
}

func isRedis(s *config.Service) bool { return redisImages[imageName(s.Image)] }

var (
	redisPortArg = regexp.MustCompile(`--port[= ]+["']?(\d+)`)
	redisPassArg = regexp.MustCompile(`--requirepass[= ]+("[^"]*"|'[^']*'|\S+)`)
)

// redisArgs: the server's command line, and the arguments the images take from the environment
// (REDIS_ARGS of redis-stack, VALKEY_EXTRA_FLAGS / REDIS_EXTRA_FLAGS of bitnami).
func redisArgs(s *config.Service) string {
	parts := []string{commandLine(s)}
	for _, k := range []string{"REDIS_ARGS", "REDIS_EXTRA_FLAGS", "VALKEY_EXTRA_FLAGS", "KEYDB_ARGS"} {
		if v, ok := s.Env.Get(k); ok {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}

// redisPort is the port the server listens on in its container.
func redisPort(s *config.Service) string {
	if m := redisPortArg.FindStringSubmatch(redisArgs(s)); m != nil {
		return m[1]
	}
	for _, k := range []string{"REDIS_PORT_NUMBER", "VALKEY_PORT_NUMBER"} { // bitnami
		if v, ok := s.Env.Get(k); ok {
			if _, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return strings.TrimSpace(v)
			}
		}
	}
	return "6379"
}

// redisPassword is the server's password: --requirepass, or the one the image takes from its
// environment (REDIS_PASSWORD of bitnami and most compose files).
func redisPassword(s *config.Service) string {
	if m := redisPassArg.FindStringSubmatch(redisArgs(s)); m != nil {
		return strings.Trim(m[1], `"'`)
	}
	for _, k := range []string{"REDIS_PASSWORD", "VALKEY_PASSWORD", "KEYDB_PASSWORD"} {
		if v, ok := s.Env.Get(k); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// DiscoverRedis finds the workspace's Redis servers: each one is a database of its own, reached by
// its service's name on its first network, never by the port published to the machine.
func DiscoverRedis(c *config.Config) []Cluster {
	if c == nil {
		return nil
	}
	var out []Cluster
	for _, s := range c.Services {
		if !s.IsEnabled() || !isRedis(s) {
			continue
		}
		nets := serviceNetworks(c, s)
		if len(nets) == 0 {
			continue
		}
		out = append(out, Cluster{
			Services:  []string{s.Name},
			Bootstrap: net.JoinHostPort(s.Name, redisPort(s)),
			Network:   nets[0],
			Password:  redisPassword(s),
		})
	}
	return out
}

// riDatabase is a connection as RedisInsight reads it from RI_PRE_SETUP_DATABASES_PATH (the format
// of its export). It adds the ones there each time it starts and removes the ones no longer there;
// the databases added in its own window are kept.
type riDatabase struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	DB       int    `json:"db"`
	TLS      bool   `json:"tls"`
}

// riID is the id RedisInsight keeps a connection under: its address is in the URL that opens it.
func riID(c Conn) string { return "rihtim-" + c.Name }

// RedisInsightConfig is RedisInsight's databases.json for the connections. A connection with
// several addresses is the first one's (RedisInsight takes one host).
func RedisInsightConfig(conns []Conn) ([]byte, error) {
	dbs := []riDatabase{}
	for _, c := range conns {
		addr, _, _ := strings.Cut(c.Bootstrap, ",")
		addr = strings.TrimSpace(addr)
		host, portText, err := net.SplitHostPort(addr)
		if err != nil {
			host, portText = addr, "6379"
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			port = 6379
		}
		name := c.Name
		if c.Kind == KindAuto && c.Service != "" {
			name = c.Name + " (" + c.Service + ")"
		}
		dbs = append(dbs, riDatabase{
			ID: riID(c), Name: name, Host: host, Port: port,
			Username: c.Username, Password: c.Password, DB: c.DB, TLS: c.TLS,
		})
	}
	data, err := json.MarshalIndent(dbs, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
