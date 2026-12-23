package explorer

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	redis "github.com/redis/go-redis/v9"
)

// Credentials are session-only and are never returned to the frontend.
type RedisEndpoint struct {
	Mode             string `json:"mode"`
	Address          string `json:"address"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	TLS              bool   `json:"tls"`
	CA               string `json:"ca"`
	Cert             string `json:"cert"`
	Key              string `json:"key"`
	Master           string `json:"master"`
	SentinelUser     string `json:"sentinelUser"`
	SentinelPassword string `json:"sentinelPassword"`
	Node             string `json:"node"`
}

var errRedisConnect = errors.New("Redis connection failed. Check address, mode, TLS and credentials.")
var errRedisNode = errors.New("Redis node changed or key belongs to another primary. Reconnect to the correct node.")

func (cfg RedisEndpoint) client(addr string, sentinel bool) (*redis.Client, error) {
	host, port, e := net.SplitHostPort(addr)
	n, err := strconv.ParseUint(port, 10, 16)
	if e != nil || err != nil || n == 0 || host == "" || strings.ContainsAny(host, "@/\\ \t\r\n") {
		return nil, errRedisConnect
	}
	o := &redis.Options{Network: "tcp", Addr: addr, Username: cfg.Username, Password: cfg.Password, Protocol: 2, MaxRetries: -1, DialerRetries: 1, PoolSize: 3, DisableIdentity: true, ContextTimeoutEnabled: true, DialTimeout: 4 * time.Second, ReadTimeout: 6 * time.Second, WriteTimeout: 5 * time.Second}
	if sentinel {
		o.Username, o.Password = cfg.SentinelUser, cfg.SentinelPassword
	}
	if cfg.TLS {
		c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
		if cfg.CA != "" {
			c.RootCAs = x509.NewCertPool()
			if !c.RootCAs.AppendCertsFromPEM([]byte(cfg.CA)) {
				return nil, errRedisConnect
			}
		}
		if cfg.Cert != "" || cfg.Key != "" {
			pair, e := tls.X509KeyPair([]byte(cfg.Cert), []byte(cfg.Key))
			if e != nil {
				return nil, errRedisConnect
			}
			c.Certificates = []tls.Certificate{pair}
		}
		o.TLSConfig = c
	} else if cfg.CA != "" || cfg.Cert != "" || cfg.Key != "" {
		return nil, errRedisConnect
	}
	return redis.NewClient(o), nil
}

// Resolve first, then have the user select an advertised address before
// sending data-node credentials there. A failover invalidates the selection.
func (cfg RedisEndpoint) Nodes(ctx context.Context) ([]string, error) {
	if cfg.Mode == "standalone" {
		return []string{cfg.Address}, nil
	}
	cl, err := cfg.client(cfg.Address, cfg.Mode == "sentinel")
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if cfg.Mode == "sentinel" && cfg.Master != "" {
		a, e := cl.Do(ctx, "SENTINEL", "get-master-addr-by-name", cfg.Master).StringSlice()
		if e != nil || len(a) != 2 {
			return nil, errRedisConnect
		}
		return []string{net.JoinHostPort(a[0], a[1])}, nil
	}
	if cfg.Mode != "cluster" {
		return nil, errRedisConnect
	}
	slots, e := cl.ClusterSlots(ctx).Result()
	if e != nil {
		return nil, errRedisConnect
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range slots {
		if len(s.Nodes) > 0 && !seen[s.Nodes[0].Addr] {
			seen[s.Nodes[0].Addr] = true
			out = append(out, s.Nodes[0].Addr)
		}
	}
	if len(out) == 0 {
		return nil, errRedisConnect
	}
	return out, nil
}

type RedisDirect struct {
	cfg     RedisEndpoint
	client  *redis.Client
	Address string
	run     string
}

func (cfg RedisEndpoint) Connect(ctx context.Context) (*RedisDirect, error) {
	nodes, err := cfg.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	addr := cfg.Node
	if cfg.Mode == "standalone" {
		addr = cfg.Address
	}
	for _, node := range nodes {
		if addr != node {
			continue
		}
		cl, e := cfg.client(addr, false)
		if e != nil {
			return nil, e
		}
		info, e := cl.Info(ctx, "server").Result()
		run := infoField(info, "run_id")
		if e != nil || len(run) != 40 || (redisMode(info) == "cluster") != (cfg.Mode == "cluster") {
			cl.Close()
			return nil, errRedisConnect
		}
		return &RedisDirect{cfg: cfg, client: cl, Address: addr, run: run}, nil
	}
	return nil, errRedisNode
}

// redisMode: Valkey 8 and later renamed the field.
func redisMode(info string) string {
	return cmp.Or(infoField(info, "redis_mode"), infoField(info, "server_mode"))
}

func infoField(info, key string) string {
	for _, line := range strings.Split(info, "\n") {
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (d *RedisDirect) Close() { d.client.Close() }
func (d *RedisDirect) check(ctx context.Context) error {
	if d.cfg.Mode == "sentinel" {
		nodes, e := d.cfg.Nodes(ctx)
		if e != nil || len(nodes) != 1 || nodes[0] != d.Address {
			return errRedisNode
		}
	}
	return nil
}

func (d *RedisDirect) Read(ctx context.Context, q RedisQuery) (RedisPage, error) {
	var zero RedisPage
	if err := d.check(ctx); err != nil {
		return zero, err
	}
	if d.cfg.Mode == "cluster" && q.DB != 0 {
		return zero, ErrRedisInvalid
	}
	cmd, err := q.command(Target{})
	if err != nil {
		return zero, err
	}
	var keys []string
	arg := cmd[len(cmd)-1]
	if q.Key != nil {
		keys = []string{arg}
	}
	raw, e := d.client.EvalRO(ctx, redisReadScript, keys, strconv.Itoa(q.DB), cmd[len(cmd)-3], q.Cursor, len(arg), arg).Text()
	if e != nil {
		return zero, directError(e, errRedisRead)
	}
	p, err := decodeRedisPage([]byte(raw + "\n"))
	if err == nil && p.RunID != d.run {
		return zero, errRedisNode
	}
	return p, err
}

func directError(err, fallback error) error {
	if strings.HasPrefix(err.Error(), "MOVED ") || strings.HasPrefix(err.Error(), "ASK ") {
		return errRedisNode
	}
	// Refused before the script ran, so the outcome of a write is known.
	if err.Error() == "CLUSTERDOWN The cluster is down" || strings.HasPrefix(err.Error(), "CLUSTERDOWN Hash slot not served") {
		return ErrRedisDown
	}
	return fallback
}

func (d *RedisDirect) Apply(ctx context.Context, s RedisSnapshot, c RedisChange) error {
	if err := s.Validate(c); err != nil {
		return err
	}
	if s.RunID != d.run || d.cfg.Mode == "cluster" && s.DB != 0 {
		return errRedisNode
	}
	if err := d.check(ctx); err != nil {
		return err
	}
	args, payload := s.wire(c)
	a := make([]any, 0, 9)
	for _, str := range args {
		a = append(a, str)
	}
	a = append(a, len(payload), payload)
	out, e := d.client.Eval(ctx, redisChangeScript, []string{c.Key}, a...).Text()
	if e != nil {
		return directError(e, ErrRedisUnknown)
	}
	if err := changeResult([]byte(out + "\n")); err != nil {
		return err
	}
	// A primary demoted during the write acknowledges it, then discards it
	// when it resyncs. Only report success if it is still the leader.
	if d.check(ctx) != nil {
		return ErrRedisUnknown
	}
	return nil
}
