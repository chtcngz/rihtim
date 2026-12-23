package explorer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// sibling is a running container of the shop project, on its network.
func sibling(id, name, image string, env map[string]string, cmd ...string) (docker.Container, docker.ContainerDetails) {
	labels := map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": name}
	c := docker.Container{ID: id, Name: "shop-" + name + "-1", Image: image, State: "running", Labels: labels}
	d := docker.ContainerDetails{
		ID: id, Name: c.Name, Image: image, Running: true, Env: env, Cmd: cmd, Labels: labels,
		NetworkMode: "shop_default", Networks: map[string]docker.NetworkEndpoint{"shop_default": {IP: "172.20.0.9"}},
	}
	return c, d
}

func envOf2(spec docker.HelperSpec) map[string]string {
	out := map[string]string{}
	for _, kv := range spec.Env {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

// A PostgreSQL's datacc gets the workspace's Redis too (and only one, its other services left out),
// so its engine switch has both connected.
func TestDataccOpensTheWorkspacesOtherEngine(t *testing.T) {
	m, eng := newTestManager(t)
	eng.target.Labels["com.docker.compose.project"] = "shop"
	r1, r1d := sibling("r1", "cache", "redis:7-alpine", nil, "redis-server", "--requirepass", "hunter2")
	r2, r2d := sibling("r2", "sessions", "valkey/valkey:8", nil)
	k, kd := sibling("k1", "kafka", "apache/kafka:3.9.0", nil)
	pg2, pg2d := sibling("p2", "replica", "postgres:16", map[string]string{"POSTGRES_PASSWORD": "x"})
	off, offd := sibling("r0", "aaa-stopped", "redis:7", nil)
	off.State, offd.Running = "exited", false
	self := docker.Container{ID: eng.target.ID, Name: eng.target.Name, Image: eng.target.Image, State: "running", Labels: eng.target.Labels}
	eng.listed = []docker.Container{self, r2, k, pg2, r1, off}
	eng.others = map[string]docker.ContainerDetails{"r1": r1d, "r2": r2d, "k1": kd, "p2": pg2d, "r0": offd}

	s := openReady(t, m)
	if f := eng.filters[0]["label"]; len(f) != 1 || f[0] != "com.docker.compose.project=shop" {
		t.Fatalf("filters %v", eng.filters)
	}
	e := envOf2(eng.specs[0])
	if e["PG_HOST"] != "shop-db-1" || e["PG_PASSWORD"] != "pw" {
		t.Fatalf("its own PostgreSQL: %v", e)
	}
	// The first Redis by name; the stopped one and the second PostgreSQL left out.
	if e["REDIS_HOST"] != "shop-cache-1" || e["REDIS_PASSWORD"] != "hunter2" || e["REDIS_PORT"] != "6379" {
		t.Fatalf("its Redis: %v", e)
	}
	if strings.Join(s.Companions, ",") != "shop-cache-1" {
		t.Fatalf("companions %v", s.Companions)
	}
}

// A Redis' datacc gets the workspace's PostgreSQL the same way.
func TestRedisDataccGetsThePostgres(t *testing.T) {
	m, eng := newTestManager(t)
	eng.target = target("redis:7", nil)
	eng.target.Labels["com.docker.compose.project"] = "shop"
	pg, pgd := sibling("p1", "db", "postgres:16", map[string]string{"POSTGRES_USER": "shop", "POSTGRES_PASSWORD": "s3cret"})
	eng.listed = []docker.Container{pg}
	eng.others = map[string]docker.ContainerDetails{"p1": pgd}
	s := openReady(t, m)
	e := envOf2(eng.specs[0])
	if e["REDIS_HOST"] != "shop-db-1" || e["PG_HOST"] != "shop-db-1" || e["PG_USER"] != "shop" || e["PG_DATABASE"] != "shop" {
		t.Fatalf("env %v", e)
	}
	if len(s.Companions) != 1 {
		t.Fatalf("companions %v", s.Companions)
	}
}

// A companion the tool cannot reach (another network) is left out; with no compose project, the
// network's containers are the workspace; on the default bridge, none is looked for.
func TestCompanionScope(t *testing.T) {
	m, eng := newTestManager(t)
	r, rd := sibling("r1", "cache", "redis:7", nil)
	rd.Networks = map[string]docker.NetworkEndpoint{"other_net": {}}
	eng.listed = []docker.Container{r}
	eng.others = map[string]docker.ContainerDetails{"r1": rd}
	openReady(t, m)
	if f := eng.filters[0]["network"]; len(f) != 1 || f[0] != "shop_default" {
		t.Fatalf("filters %v", eng.filters)
	}
	if _, ok := envOf2(eng.specs[0])["REDIS_HOST"]; ok {
		t.Fatal("a Redis on another network was given")
	}

	m2, eng2 := newTestManager(t)
	eng2.target.NetworkMode = "bridge"
	eng2.target.Networks = map[string]docker.NetworkEndpoint{"bridge": {IP: "172.17.0.2"}}
	eng2.listed = []docker.Container{r}
	openReady(t, m2)
	if len(eng2.filters) != 0 {
		t.Fatalf("listed on the default bridge: %v", eng2.filters)
	}
}

// Redpanda Console opens one broker: it is no Companioner.
func TestKafkaHasNoCompanions(t *testing.T) {
	if _, ok := any(kafkaProvider{}).(Companioner); ok {
		t.Fatal("kafka takes companions")
	}
	if _, ok := any(postgresProvider{}).(Companioner); !ok {
		t.Fatal("datacc takes none")
	}
}

// A Kafka whose settings hold no login is opened with the one its clients use: each is tried, and
// the developer is asked only where none works.
func TestKafkaTriesTheWorkspacesLogins(t *testing.T) {
	const jaas = `org.apache.kafka.common.security.plain.PlainLoginModule required username="app" password="%s";`
	run := func(right string, login *Login) (SessionInfo, *fakeEngine) {
		m, eng := newTestManager(t)
		_, eng.target = sibling("k", "kafka", "apache/kafka:3.9.0", map[string]string{
			"KAFKA_ADVERTISED_LISTENERS": "CLIENT://kafka:9092", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "CLIENT:SASL_PLAINTEXT",
			"KAFKA_SASL_ENABLED_MECHANISMS": "PLAIN"})
		a, ad := sibling("a", "app", "app", map[string]string{"BROKERS": "kafka:9092", "J": strings.Replace(jaas, "%s", "old", 1)})
		b, bd := sibling("b", "billing", "app", map[string]string{"BROKERS": "kafka:9092", "J": strings.Replace(jaas, "%s", "right", 1)})
		eng.listed, eng.others = []docker.Container{a, b}, map[string]docker.ContainerDetails{"a": ad, "b": bd}
		tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			eng.mu.Lock()
			env := envOf2(eng.specs[len(eng.specs)-1])
			eng.mu.Unlock()
			if strings.HasSuffix(r.URL.Path, "/api/brokers") && env["KAFKA_SASL_PASSWORD"] != right {
				http.Error(w, "SASL authentication failed", http.StatusInternalServerError)
			}
		}))
		t.Cleanup(tool.Close)
		eng.tool = tool
		done := make(chan SessionInfo, 8)
		m.OnStatus = func(s SessionInfo) {
			if s.Phase == PhaseReady || s.Phase == PhaseError || s.Phase == PhaseLogin {
				done <- s
			}
		}
		if _, err := m.Open(context.Background(), "k", login); err != nil {
			t.Fatal(err)
		}
		select {
		case s := <-done:
			return s, eng
		case <-time.After(20 * time.Second):
			t.Fatal("timeout")
		}
		return SessionInfo{}, nil
	}
	s, eng := run("right", nil)
	if s.Phase != PhaseReady || len(eng.specs) != 2 || len(eng.removed) != 1 {
		t.Errorf("found: %+v, %d started, %v removed", s, len(eng.specs), eng.removed)
	}
	s, eng = run("nobody's", nil)
	if s.Phase != PhaseLogin || !strings.Contains(s.Text, "settings hold none") || len(s.Mechanisms) != 1 || len(eng.running) != 0 {
		t.Errorf("none works: %+v, running %v", s, eng.running)
	}
	// A login typed is the only one tried.
	if s, eng = run("right", &Login{Username: "me", Password: "mine"}); s.Phase != PhaseLogin || len(eng.specs) != 1 {
		t.Errorf("typed: %+v, %d started", s, len(eng.specs))
	}
}
