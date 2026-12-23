//go:build e2e

package explorer_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// loginLab starts services of one compose project, whose settings hold each other's logins.
type loginLab struct {
	cl  *docker.Client
	m   *explorer.Manager
	ids map[string]string
}

const loginProject = "rihtim-logins-e2e"

func newLoginLab(t *testing.T) *loginLab {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return apart{cl}, nil })
	if err != nil {
		t.Fatal(err)
	}
	sh(t, "network", "create", loginProject)
	t.Cleanup(func() {
		// The engine may still be removing the last tool from it.
		for range 20 {
			if exec.Command("docker", "network", "rm", loginProject).Run() == nil {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Error("the network was left")
	})
	t.Cleanup(m.Shutdown)
	return &loginLab{cl: cl, m: m, ids: map[string]string{}}
}

func (l *loginLab) run(t *testing.T, name string, args ...string) {
	t.Helper()
	full := loginProject + "-" + name
	t.Cleanup(func() { exec.Command("docker", "rm", "-fv", full).Run() })
	l.ids[name] = sh(t, append([]string{"run", "-d", "--name", full, "--network", loginProject, "--network-alias", name,
		"--label", "com.docker.compose.project=" + loginProject, "--label", "com.docker.compose.service=" + name}, args...)...)
}

// open opens a service, and returns its last status and how long it took.
func (l *loginLab) open(t *testing.T, name string) (explorer.SessionInfo, time.Duration) {
	t.Helper()
	done := make(chan explorer.SessionInfo, 16)
	l.m.OnStatus = func(s explorer.SessionInfo) {
		if s.Phase == explorer.PhaseReady || s.Phase == explorer.PhaseLogin || s.Phase == explorer.PhaseError {
			done <- s
		}
	}
	start := time.Now()
	if _, err := l.m.Open(context.Background(), l.ids[name], nil); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-done:
		return s, time.Since(start)
	case <-time.After(90 * time.Second):
		t.Fatal("timeout")
	}
	return explorer.SessionInfo{}, 0
}

// A real broker with SCRAM users, whose settings hold no login: a client's is used, and wrong ones are
// few, quick, and each sent once.
func TestE2EKafkaLoginOfAClient(t *testing.T) {
	l := newLoginLab(t)
	const jaas = "org.apache.kafka.common.security.scram.ScramLoginModule required"
	l.run(t, "kafka", "-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=APP://0.0.0.0:29092,LOCAL://localhost:9092,CONTROLLER://localhost:9093",
		"-e", "KAFKA_ADVERTISED_LISTENERS=APP://kafka:29092,LOCAL://localhost:9092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=APP:SASL_PLAINTEXT,LOCAL:PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=LOCAL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_SASL_ENABLED_MECHANISMS=SCRAM-SHA-512",
		"-e", "KAFKA_LISTENER_NAME_APP_SCRAM___SHA___512_SASL_JAAS_CONFIG="+jaas+";",
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1", "apache/kafka:3.9.1")
	client := func(name, user, password string) {
		l.run(t, name, "-e", "KAFKA_BOOTSTRAP_SERVERS=kafka:29092", "-e", "KAFKA_SASL_MECHANISM=SCRAM-SHA-512",
			"-e", "KAFKA_SASL_JAAS_CONFIG="+jaas+` username="`+user+`" password="`+password+`";`, "redis:7-alpine", "sleep", "600")
	}
	refused := func() int {
		out, _ := exec.Command("docker", "logs", l.ids["kafka"]).CombinedOutput()
		return strings.Count(string(out), "Failed authentication")
	}
	sh(t, "exec", l.ids["kafka"], "/opt/kafka/bin/kafka-configs.sh", "--bootstrap-server", "localhost:9092", "--alter",
		"--add-config", "SCRAM-SHA-512=[password=right]", "--entity-type", "users", "--entity-name", "app")
	client("a", "app", "old")
	client("b", "gone", "x")

	s, took := l.open(t, "kafka")
	if s.Phase != explorer.PhaseLogin || refused() != 2 {
		t.Fatalf("none works: %+v, %d refused", s, refused())
	}
	t.Logf("two wrong logins: %s", took)
	if s, took = l.open(t, "kafka"); s.Phase != explorer.PhaseLogin || refused() != 2 {
		t.Fatalf("again: %+v, %d refused", s, refused())
	}
	t.Logf("opened again, none tried: %s", took)

	client("c", "app", "right")
	if s, took = l.open(t, "kafka"); s.Phase != explorer.PhaseReady {
		t.Fatalf("a client's: %+v", s)
	}
	t.Logf("a client's login: %s", took)
	if left := sh(t, "ps", "-q", "--filter", "label=com.rihtim.explorer.target="+l.ids["kafka"]); len(strings.Fields(left)) != 1 {
		t.Errorf("the tools of the logins refused were left: %q", left)
	}
}

// Real Redis, PostgreSQL and NATS whose logins are in files or with a client.
func TestE2ELoginsInFiles(t *testing.T) {
	l := newLoginLab(t)
	l.run(t, "redis", "redis:7-alpine", "sh", "-c", `echo "requirepass r3dis" > /etc/r.conf; exec redis-server /etc/r.conf`)
	l.run(t, "open", "redis:7-alpine")
	l.run(t, "db", "-e", "POSTGRES_USER=shop", "-e", "POSTGRES_PASSWORD_FILE=/run/pg", "--entrypoint", "sh", "postgres:16-alpine", "-c", "echo p0stgres > /run/pg; exec docker-entrypoint.sh postgres")
	l.run(t, "nats", "-e", "NPW=n4ts", "--entrypoint", "sh", "nats:2.12-alpine", "-c", `echo 'authorization { users = [ {user: app, password: $NPW} ] }' > /etc/n.conf; exec nats-server -c /etc/n.conf`)
	l.run(t, "app", "-e", "OPEN_URL=redis://:old@open:6379", "redis:7-alpine", "sleep", "600")
	time.Sleep(3 * time.Second)

	for name, want := range map[string][]string{
		"redis": {"REDIS_PASSWORD=r3dis"},
		"open":  nil,
		"db":    {"PG_USER=shop", "PG_PASSWORD=p0stgres"},
	} {
		s, took := l.open(t, name)
		if s.Phase != explorer.PhaseReady {
			t.Fatalf("%s: %+v", name, s)
		}
		t.Logf("%s: %s", name, took)
		tool := sh(t, "ps", "-q", "--filter", "label=com.rihtim.explorer.target="+l.ids[name])
		env := sh(t, "inspect", "-f", "{{join .Config.Env \"\\n\"}}", tool)
		for _, w := range want {
			if !strings.Contains(env, w) {
				t.Errorf("%s: no %s", name, w)
			}
		}
		if name == "open" && strings.Contains(env, "REDIS_PASSWORD") {
			t.Error("an open Redis was given a client's old password")
		}
		l.m.Close(s.ID)
	}
	d, err := l.cl.ContainerDetailsAPI(t.Context(), l.ids["nats"])
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	logins := explorer.LoadWorkspace(t.Context(), l.cl, d).NATSLogins()
	if len(logins) != 1 || logins[0].User != "app" || logins[0].Password != "n4ts" {
		t.Errorf("nats: %d logins", len(logins))
	}
	t.Logf("nats: looked for in %s", time.Since(start))
}
