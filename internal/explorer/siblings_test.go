package explorer

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestRoleOf(t *testing.T) {
	cases := []struct {
		kind, command string
		want          role
	}{
		{"postgres", "docker-entrypoint.sh postgres -c max_connections=300", roleServer},
		{"postgres", "docker-entrypoint.sh -c fsync=off", roleServer},
		{"postgres", "/opt/bitnami/scripts/postgresql/entrypoint.sh /opt/bitnami/scripts/postgresql/run.sh", roleServer},
		{"postgres", "docker-entrypoint.sh psql -U postgres -h db", roleClient},
		{"postgres", "sh -c while true; do pg_dump -h db; sleep 60; done", roleClient},
		{"postgres", "/bin/sh /scripts/live-orders.sh", roleUnknown},
		{"redis", "docker-entrypoint.sh redis-server --requirepass x", roleServer},
		{"redis", "docker-entrypoint.sh valkey-server", roleServer},
		{"redis", "docker-entrypoint.sh redis-cli -h cache monitor", roleClient},
		{"kafka", "/__cacert_entrypoint.sh /etc/kafka/docker/run", roleServer},
		{"kafka", "/etc/confluent/docker/run", roleServer},
		{"kafka", "/opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server kafka:9092", roleClient},
		{"kafka", "/bin/sh /scripts/consume.sh", roleUnknown},
		{"nats", "docker-entrypoint.sh nats-server -js", roleServer},
		{"nats", "", roleUnknown},
	}
	for _, c := range cases {
		if got := roleOf(c.kind, c.command); got != c.want {
			t.Errorf("roleOf(%s, %q) = %v, want %v", c.kind, c.command, got, c.want)
		}
	}
}

// A worker that runs a script in Kafka's or Redis' image comes before the server by name, and is not
// taken for it.
func TestCompanionIsTheServerNotAWorkerOfItsImage(t *testing.T) {
	m, eng := newTestManager(t)
	eng.target.Labels["com.docker.compose.project"] = "shop"
	eng.others = map[string]docker.ContainerDetails{}
	add := func(id, name, image string, cmd ...string) {
		c, d := sibling(id, name, image, nil, cmd...)
		eng.listed = append(eng.listed, c)
		eng.others[id] = d
	}
	add("w1", "analytics", "apache/kafka:3.9.0", "/bin/sh", "/scripts/consume.sh")
	add("w2", "feeder", "redis:7", "docker-entrypoint.sh", "redis-cli", "monitor")
	add("k1", "kafka", "apache/kafka:3.9.0", "/__cacert_entrypoint.sh", "/etc/kafka/docker/run")
	add("r1", "redis", "redis:7", "docker-entrypoint.sh", "redis-server")
	add("r0", "cache", "redis:7", "docker-entrypoint.sh", "redis-server")

	s := openReady(t, m)
	e := envOf2(eng.specs[0])
	if e["KAFKA_BROKERS"] != "shop-kafka-1:9092" || e["REDIS_HOST"] != "shop-cache-1" {
		t.Fatalf("companions %v, env %v", s.Companions, e)
	}

	ctx := context.Background()
	cases := []struct{ kind, host, want string }{
		{"kafka", "shop-kafka-1", "k1,w1"},
		{"kafka", "", "k1,w1"},
		{"redis", "shop-cache-1", "r0,r1"},
		{"redis", "shop-redis-1", "r1,r0"}, // the one datacc is connected to first
		{"redis", "elsewhere.example.org", ""},
		{"nats", "", ""},
		{"postgres", "", ""}, // its own kind
		{"", "", ""},
	}
	for _, c := range cases {
		if got := strings.Join(m.Siblings(ctx, s.ID, c.kind, c.host), ","); got != c.want {
			t.Errorf("Siblings(%q, %q) = %q, want %q", c.kind, c.host, got, c.want)
		}
	}
	if got := m.Siblings(ctx, "closed", "redis", ""); got != nil {
		t.Errorf("a closed session's: %v", got)
	}
}

// Where the server's login is not known, a worker of its image does not stand in for it.
func TestWorkerDoesNotReplaceAServerLeftOut(t *testing.T) {
	m, eng := newTestManager(t)
	k, kd := sibling("k1", "kafka", "apache/kafka:3.9.0", map[string]string{"KAFKA_ADVERTISED_LISTENERS": "CLIENT://kafka:9092",
		"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "CLIENT:SASL_PLAINTEXT"}, "/etc/kafka/docker/run")
	w, wd := sibling("w1", "analytics", "apache/kafka:3.9.0", nil, "/bin/sh", "/scripts/consume.sh")
	eng.listed = []docker.Container{w, k}
	eng.others = map[string]docker.ContainerDetails{"k1": kd, "w1": wd}
	s := openReady(t, m)
	if b, ok := envOf2(eng.specs[0])["KAFKA_BROKERS"]; ok {
		t.Fatalf("connected to %s", b)
	}
	// A click on Kafka in datacc still leads to it, where its login is asked for.
	if got := m.Siblings(context.Background(), s.ID, "kafka", ""); !slices.Equal(got, []string{"k1", "w1"}) {
		t.Fatalf("siblings %v", got)
	}
}
