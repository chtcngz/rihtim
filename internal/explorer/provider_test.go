package explorer

import (
	"errors"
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
	if cfg.Image != dataccImage {
		t.Fatalf("image %s", cfg.Image)
	}
	e := envMap(t, cfg)
	want := map[string]string{"PG_HOST": "shop-db-1", "PG_PORT": "5432", "PG_USER": "shop", "PG_PASSWORD": "s3cret", "PG_DATABASE": "shop"}
	for k, v := range want {
		if e[k] != v {
			t.Errorf("%s=%q, want %q", k, e[k], v)
		}
	}
	if _, ok := e["REDIS_HOST"]; ok {
		t.Error("a PostgreSQL's datacc connects to a Redis too")
	}
	// Defaults: postgres / postgres; bitnami's names and port.
	cases := []struct {
		env            map[string]string
		user, db, port string
		password       string
	}{
		{map[string]string{"POSTGRES_PASSWORD": "x"}, "postgres", "postgres", "5432", "x"},
		{map[string]string{"POSTGRESQL_USERNAME": "app", "POSTGRESQL_PASSWORD": "y", "POSTGRESQL_DATABASE": "appdb", "POSTGRESQL_PORT_NUMBER": "6543"}, "app", "appdb", "6543", "y"},
		{map[string]string{"POSTGRESQL_POSTGRES_PASSWORD": "root"}, "postgres", "postgres", "5432", "root"},
		{map[string]string{"PGPORT": "nope"}, "postgres", "postgres", "5432", ""},
	}
	for _, c := range cases {
		cfg, _ := postgresProvider{}.BuildContainerConfig(target("postgres:16", c.env), "shop_default")
		e := envMap(t, cfg)
		if e["PG_USER"] != c.user || e["PG_DATABASE"] != c.db || e["PG_PORT"] != c.port || e["PG_PASSWORD"] != c.password {
			t.Errorf("%v: %v", c.env, e)
		}
	}
}

func TestRedisPassword(t *testing.T) {
	cases := []struct {
		env  map[string]string
		cmd  []string
		want string
		port string
	}{
		{nil, []string{"redis-server", "--requirepass", "hunter2"}, "hunter2", "6379"},
		{nil, []string{"redis-server --appendonly yes --requirepass 'quoted pw' --port 6380"}, "quoted pw", "6380"},
		{map[string]string{"REDIS_PASSWORD": "fromenv"}, []string{"sh", "-c", "redis-server --requirepass $REDIS_PASSWORD"}, "fromenv", "6379"},
		{map[string]string{"REDIS_PASSWORD": "bitnami", "REDIS_PORT_NUMBER": "7000"}, nil, "bitnami", "7000"},
		{nil, []string{"redis-server"}, "", "6379"},
	}
	for _, c := range cases {
		cfg, err := redisProvider{}.BuildContainerConfig(target("redis:7", c.env, c.cmd...), "shop_default")
		if err != nil {
			t.Fatal(err)
		}
		e := envMap(t, cfg)
		if e["REDIS_HOST"] != "shop-db-1" || e["REDIS_PASSWORD"] != c.want || e["REDIS_PORT"] != c.port {
			t.Errorf("%v %v: got %v, want password %q port %s", c.env, c.cmd, e, c.want, c.port)
		}
		if _, ok := e["PG_HOST"]; ok {
			t.Error("a Redis' datacc connects to a PostgreSQL too")
		}
		if _, ok := e["REDIS_PASSWORD"]; ok != (c.want != "") {
			t.Errorf("%v: REDIS_PASSWORD set=%v", c.cmd, ok)
		}
	}
}

// datacc takes its token from AUTH_TOKEN and wants it in X-Auth-Token.
func TestDataccToken(t *testing.T) {
	for _, p := range []ExplorerProvider{postgresProvider{}, redisProvider{}} {
		ta, ok := p.(TokenAuther)
		if !ok {
			t.Fatalf("%s: no token", p.Type())
		}
		env, header := ta.AuthToken("t0k")
		if len(env) != 1 || env[0] != "AUTH_TOKEN=t0k" || header != "X-Auth-Token" {
			t.Errorf("%s: %v %s", p.Type(), env, header)
		}
		if image, archive := p.ImageSpec(); image != "getccapps/datacc:latest" || archive != "tools/datacc.tar.gz" {
			t.Errorf("%s: %s %s", p.Type(), image, archive)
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
	// TLS listeners only: said where its certificate is given.
	_, err := kafkaProvider{}.BuildContainerConfig(target("apache/kafka", map[string]string{
		"KAFKA_ADVERTISED_LISTENERS":           "SSL://kafka:9093",
		"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "SSL:SSL",
	}), "shop_default")
	if err == nil || !strings.Contains(err.Error(), "Connection settings") {
		t.Fatalf("an SSL-only broker: %v", err)
	}
}

// Where the broker names only this computer's address, the agent is told which one is the container.
func TestKafkaOnlyOnLocalhost(t *testing.T) {
	for _, c := range []struct {
		name, image string
		env         map[string]string
		login       *Login
		broker, own string
	}{
		{"the image's default", "apache/kafka", nil, nil, "shop-db-1:9092", "9092=shop-db-1:9092"},
		{"another port in the container", "apache/kafka", map[string]string{
			"KAFKA_LISTENERS": "PLAINTEXT://:19092,CONTROLLER://:9093", "KAFKA_ADVERTISED_LISTENERS": "PLAINTEXT://localhost:9092",
		}, nil, "shop-db-1:19092", "9092=shop-db-1:19092"},
		{"this computer's Docker name", "apache/kafka", map[string]string{
			"KAFKA_ADVERTISED_LISTENERS": "PLAINTEXT://host.docker.internal:9094",
		}, nil, "shop-db-1:9094", "9094=shop-db-1:9094"},
		{"a listener for containers comes first", "apache/kafka", map[string]string{
			"KAFKA_ADVERTISED_LISTENERS": "INTERNAL://kafka:29092,PLAINTEXT://localhost:9092",
		}, nil, "shop-db-1:29092", ""},
		{"the TLS port", "apache/kafka", map[string]string{
			"KAFKA_LISTENERS": "SSL://:19093,PLAINTEXT://:29092", "KAFKA_ADVERTISED_LISTENERS": "SSL://localhost:9093,PLAINTEXT://kafka:29092",
		}, &Login{TLSPort: "19093", CA: "pem"}, "shop-db-1:19093", "9093=shop-db-1:19093"},
		{"typed addresses", "apache/kafka", nil, &Login{Bootstrap: "broker.example.org:9092"}, "broker.example.org:9092", ""},
	} {
		cfg, err := kafkaProvider{login: c.login}.BuildContainerConfig(target(c.image, c.env), "shop_default")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if e := envMap(t, cfg); e["KAFKA_BROKERS"] != c.broker || e["RIHTIM_OWN_BROKER"] != c.own {
			t.Errorf("%s: %q %q", c.name, e["KAFKA_BROKERS"], e["RIHTIM_OWN_BROKER"])
		}
	}
	// Its login and its TLS are asked for as those of any other listener.
	_, err := kafkaProvider{}.BuildContainerConfig(target("apache/kafka", map[string]string{"KAFKA_ADVERTISED_LISTENERS": "SASL_PLAINTEXT://localhost:9092"}), "shop_default")
	var need *LoginNeeded
	if !errors.As(err, &need) {
		t.Errorf("a login on localhost: %v", err)
	}
	if _, err := (kafkaProvider{}).BuildContainerConfig(target("apache/kafka", map[string]string{"KAFKA_ADVERTISED_LISTENERS": "SSL://localhost:9092"}), "shop_default"); err == nil {
		t.Error("TLS on localhost was opened without its CA")
	}
}

func TestKafkaSASL(t *testing.T) {
	cases := []struct {
		name, image string
		env         map[string]string
		mech, user  string
		pass        string
	}{
		{"apache PLAIN jaas", "apache/kafka", map[string]string{
			"KAFKA_LISTENERS":                                 "SASL://0.0.0.0:29092,CONTROLLER://localhost:9093",
			"KAFKA_ADVERTISED_LISTENERS":                      "SASL://kafka:29092",
			"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP":            "SASL:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
			"KAFKA_SASL_ENABLED_MECHANISMS":                   "PLAIN",
			"KAFKA_LISTENER_NAME_SASL_PLAIN_SASL_JAAS_CONFIG": `org.apache.kafka.common.security.plain.PlainLoginModule required username="admin" password="admin-secret" user_admin="admin-secret" user_app="app-pw";`,
		}, "PLAIN", "admin", "admin-secret"},
		{"users only", "confluentinc/cp-kafka", map[string]string{
			"KAFKA_ADVERTISED_LISTENERS":                                "SASL_PLAINTEXT://kafka:9092",
			"KAFKA_SASL_ENABLED_MECHANISMS":                             "PLAIN",
			"KAFKA_LISTENER_NAME_SASL_PLAINTEXT_PLAIN_SASL_JAAS_CONFIG": `org.apache.kafka.common.security.plain.PlainLoginModule required user_app="app-pw";`,
		}, "PLAIN", "app", "app-pw"},
		{"SCRAM", "apache/kafka", map[string]string{
			"KAFKA_ADVERTISED_LISTENERS":                                  "INTERNAL://kafka:9092",
			"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP":                        "INTERNAL:SASL_PLAINTEXT",
			"KAFKA_LISTENER_NAME_INTERNAL_SASL_ENABLED_MECHANISMS":        "SCRAM-SHA-512",
			"KAFKA_LISTENER_NAME_INTERNAL_SCRAM-SHA-512_SASL_JAAS_CONFIG": `org.apache.kafka.common.security.scram.ScramLoginModule required username="broker" password="b-pw";`,
		}, "SCRAM-SHA-512", "broker", "b-pw"},
		{"bitnami client users", "bitnami/kafka", map[string]string{
			"KAFKA_CFG_LISTENERS":                      "CLIENT://:9092,CONTROLLER://:9093",
			"KAFKA_CFG_ADVERTISED_LISTENERS":           "CLIENT://kafka:9092",
			"KAFKA_CFG_LISTENER_SECURITY_PROTOCOL_MAP": "CLIENT:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
			"KAFKA_CFG_SASL_ENABLED_MECHANISMS":        "SCRAM-SHA-256,PLAIN",
			"KAFKA_CLIENT_USERS":                       "user1,user2",
			"KAFKA_CLIENT_PASSWORDS":                   "pw1,pw2",
		}, "PLAIN", "user1", "pw1"},
	}
	for _, c := range cases {
		cfg, err := kafkaProvider{}.BuildContainerConfig(target(c.image, c.env), "shop_default")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		e := envMap(t, cfg)
		if e["KAFKA_SASL_ENABLED"] != "true" || e["KAFKA_SASL_MECHANISM"] != c.mech || e["KAFKA_SASL_USERNAME"] != c.user || e["KAFKA_SASL_PASSWORD"] != c.pass {
			t.Errorf("%s: %v", c.name, e)
		}
	}
	// A plaintext listener is preferred: no SASL then.
	cfg, _ := kafkaProvider{}.BuildContainerConfig(target("apache/kafka", map[string]string{
		"KAFKA_ADVERTISED_LISTENERS":           "SASL_PLAINTEXT://kafka:9092,INTERNAL://kafka:29092",
		"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "SASL_PLAINTEXT:SASL_PLAINTEXT,INTERNAL:PLAINTEXT",
	}), "shop_default")
	if e := envMap(t, cfg); e["KAFKA_SASL_ENABLED"] != "" || e["KAFKA_BROKERS"] != "shop-db-1:29092" {
		t.Errorf("plaintext preferred: %v", e)
	}
	// SASL with no login anywhere: the panel asks for one (LoginNeeded), with the mechanisms.
	noLogin := target("apache/kafka", map[string]string{
		"KAFKA_ADVERTISED_LISTENERS":    "SASL_PLAINTEXT://kafka:9092",
		"KAFKA_SASL_ENABLED_MECHANISMS": "SCRAM-SHA-256",
	})
	_, err := kafkaProvider{}.BuildContainerConfig(noLogin, "shop_default")
	var need *LoginNeeded
	if !errors.As(err, &need) || len(need.Mechanisms) != 1 || need.Mechanisms[0] != "SCRAM-SHA-256" {
		t.Fatalf("no login: %v", err)
	}
	// The login typed then is used.
	cfg, err = kafkaProvider{}.WithLogin(Login{Username: "me", Password: "pw"}).BuildContainerConfig(noLogin, "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	if e := envMap(t, cfg); e["KAFKA_SASL_MECHANISM"] != "SCRAM-SHA-256" || e["KAFKA_SASL_USERNAME"] != "me" || e["KAFKA_SASL_PASSWORD"] != "pw" {
		t.Fatalf("typed login: %v", e)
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
