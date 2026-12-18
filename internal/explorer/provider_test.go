package explorer

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func target(image string, env map[string]string, cmd ...string) Target {
	if env == nil {
		env = map[string]string{}
	}
	return Target{
		ID: "abc123", Name: "shop-db-1", Image: image, Running: true, Env: env, Cmd: cmd,
		Labels:      map[string]string{"com.docker.compose.service": "db"},
		NetworkMode: "shop_default",
		Networks:    map[string]docker.NetworkEndpoint{"shop_default": {IP: "172.20.0.5"}},
	}
}

func envMap(t *testing.T, cfg *ContainerConfig) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, kv := range cfg.Env {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

func profile(t *testing.T, raw string) whodbProfile {
	t.Helper()
	var ps []whodbProfile
	if err := json.Unmarshal([]byte(raw), &ps); err != nil || len(ps) != 1 {
		t.Fatalf("profile %q: %v", raw, err)
	}
	return ps[0]
}

func TestDetect(t *testing.T) {
	ps := Providers()
	cases := []struct {
		image string
		env   map[string]string
		ports []int
		want  string
	}{
		{"postgres:16-alpine", nil, nil, "postgres"},
		{"docker.io/bitnami/postgresql:16", nil, nil, "postgres"},
		{"myorg/db:1", map[string]string{"PG_MAJOR": "16"}, nil, "postgres"},
		{"redis:7", nil, nil, "redis"},
		{"valkey/valkey:8", nil, nil, "redis"},
		{"apache/kafka:3.9.0", nil, nil, "kafka"},
		{"confluentinc/cp-kafka:7.6.0", nil, nil, "kafka"},
		{"custom/broker", map[string]string{"KAFKA_ADVERTISED_LISTENERS": "PLAINTEXT://broker:9092"}, nil, "kafka"},
		{"something/else", nil, []int{6379}, "redis"},
		{"redis/redisinsight:latest", nil, []int{5540}, ""},
		{"nginx:alpine", map[string]string{"POSTGRES_PASSWORD": "app-connects-to-db"}, []int{80}, ""},
	}
	for _, c := range cases {
		tg := target(c.image, c.env)
		tg.ExposedPort = c.ports
		if got := DetectType(ps, tg); got != c.want {
			t.Errorf("%s: got %q, want %q", c.image, got, c.want)
		}
	}
}

func TestPostgresConfig(t *testing.T) {
	cfg, err := postgresProvider{}.BuildContainerConfig(target("postgres:16", map[string]string{
		"POSTGRES_USER": "shop", "POSTGRES_PASSWORD": "s3cret",
	}), "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	p := profile(t, envMap(t, cfg)["WHODB_POSTGRES"])
	want := whodbProfile{Alias: "db", Host: "shop-db-1", User: "shop", Password: "s3cret", Database: "shop", Port: "5432"}
	if p != want {
		t.Fatalf("got %+v, want %+v", p, want)
	}
	// Defaults: postgres / postgres.
	cfg, _ = postgresProvider{}.BuildContainerConfig(target("postgres:16", map[string]string{"POSTGRES_PASSWORD": "x"}), "shop_default")
	if p := profile(t, envMap(t, cfg)["WHODB_POSTGRES"]); p.User != "postgres" || p.Database != "postgres" {
		t.Fatalf("defaults: %+v", p)
	}
}

func TestRedisPassword(t *testing.T) {
	cases := []struct {
		env  map[string]string
		cmd  []string
		want string
	}{
		{nil, []string{"redis-server", "--requirepass", "hunter2"}, "hunter2"},
		{nil, []string{"redis-server --appendonly yes --requirepass 'quoted pw'"}, "quoted pw"},
		{map[string]string{"REDIS_PASSWORD": "fromenv"}, []string{"sh", "-c", "redis-server --requirepass $REDIS_PASSWORD"}, "fromenv"},
		{map[string]string{"REDIS_PASSWORD": "bitnami"}, nil, "bitnami"},
		{nil, []string{"redis-server"}, ""},
	}
	for _, c := range cases {
		cfg, err := redisProvider{}.BuildContainerConfig(target("redis:7", c.env, c.cmd...), "shop_default")
		if err != nil {
			t.Fatal(err)
		}
		if p := profile(t, envMap(t, cfg)["WHODB_REDIS"]); p.Password != c.want || p.Port != "6379" {
			t.Errorf("%v %v: got %+v, want password %q", c.env, c.cmd, p, c.want)
		}
	}
}

func TestKafkaBrokers(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		cmd  []string
		want string
	}{
		{"no listeners", nil, nil, "shop-db-1:9092"},
		{"internal + external", map[string]string{
			"KAFKA_LISTENERS":                      "INTERNAL://0.0.0.0:29092,EXTERNAL://0.0.0.0:9092,CONTROLLER://0.0.0.0:9093",
			"KAFKA_ADVERTISED_LISTENERS":           "INTERNAL://kafka:29092,EXTERNAL://localhost:9092",
			"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "INTERNAL:PLAINTEXT,EXTERNAL:PLAINTEXT,CONTROLLER:PLAINTEXT",
			"KAFKA_CONTROLLER_LISTENER_NAMES":      "CONTROLLER",
		}, nil, "shop-db-1:29092"},
		{"bitnami", map[string]string{
			"KAFKA_CFG_LISTENERS":            "PLAINTEXT://:9092,CONTROLLER://:9093,DOCKER://:19092",
			"KAFKA_CFG_ADVERTISED_LISTENERS": "PLAINTEXT://127.0.0.1:9092,DOCKER://kafka:19092",
		}, nil, "shop-db-1:19092"},
		{"redpanda", nil, []string{"redpanda", "start", "--kafka-addr", "internal://0.0.0.0:9092,external://0.0.0.0:19092", "--advertise-kafka-addr", "internal://redpanda:9092,external://localhost:19092"}, "shop-db-1:9092"},
	}
	for _, c := range cases {
		image := "apache/kafka:3.9.0"
		if c.name == "redpanda" {
			image = "redpandadata/redpanda:v24.1.1"
		}
		cfg, err := kafkaProvider{}.BuildContainerConfig(target(image, c.env, c.cmd...), "shop_default")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := envMap(t, cfg)["KAFKA_BROKERS"]; got != c.want {
			t.Errorf("%s: KAFKA_BROKERS=%q, want %q", c.name, got, c.want)
		}
	}
	// Only a SASL listener for containers: said so, not a console that cannot connect.
	_, err := kafkaProvider{}.BuildContainerConfig(target("apache/kafka", map[string]string{
		"KAFKA_ADVERTISED_LISTENERS":           "SASL_PLAINTEXT://kafka:9092",
		"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "SASL_PLAINTEXT:SASL_PLAINTEXT",
	}), "shop_default")
	if err == nil {
		t.Fatal("a SASL-only broker was accepted")
	}
}

func TestNetworkChoice(t *testing.T) {
	tg := target("redis", nil)
	tg.NetworkMode = "bridge"
	tg.Networks = map[string]docker.NetworkEndpoint{"bridge": {IP: "172.17.0.3"}}
	n, err := pickNetwork(tg)
	if err != nil || n != "bridge" {
		t.Fatalf("got %q %v", n, err)
	}
	// The default bridge resolves no names: the address is used.
	if h, _ := hostOn(tg, n); h != "172.17.0.3" {
		t.Fatalf("host on bridge: %q", h)
	}
	tg.NetworkMode = "host"
	if _, err := pickNetwork(tg); err == nil {
		t.Fatal("host network accepted")
	}
}
