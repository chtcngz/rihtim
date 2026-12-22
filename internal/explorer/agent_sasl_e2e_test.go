//go:build e2e

package explorer_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

func TestE2EKafkaAgentSASL(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Fatal("Docker required")
	}
	path, err := filepath.Abs("../../tools")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIHTIM_TOOLS_DIR", path)
	name := fmt.Sprintf("rihtim-sasl-test-%d", time.Now().UnixNano())
	sh(t, "network", "create", name)
	t.Cleanup(func() { sh(t, "network", "rm", name) })
	id := sh(t, "run", "-d", "--network", name, "--name", name,
		"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=SASL://0.0.0.0:29092,CONTROLLER://localhost:9093",
		"-e", "KAFKA_ADVERTISED_LISTENERS=SASL://"+name+":29092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=SASL:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=SASL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_SASL_ENABLED_MECHANISMS=PLAIN", "-e", "KAFKA_SASL_MECHANISM_INTER_BROKER_PROTOCOL=PLAIN",
		"-e", `KAFKA_LISTENER_NAME_SASL_PLAIN_SASL_JAAS_CONFIG=org.apache.kafka.common.security.plain.PlainLoginModule required username="client" password="sample" user_client="sample";`,
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1", "apache/kafka:3.9.1")
	t.Cleanup(func() { sh(t, "rm", "-fv", id) })
	sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 printf '%s\n' 'security.protocol=SASL_PLAINTEXT' 'sasl.mechanism=PLAIN' 'sasl.jaas.config=org.apache.kafka.common.security.plain.PlainLoginModule required username="client" password="sample";' > /tmp/agent.properties
 ./kafka-topics.sh --bootstrap-server localhost:29092 --command-config /tmp/agent.properties --create --topic sample --partitions 1 --replication-factor 1`)
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return apart{cl}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	events := make(chan explorer.SessionInfo, 64)
	m.OnStatus = func(s explorer.SessionInfo) { events <- s }
	for _, tc := range []struct {
		login *explorer.Login
		want  string
	}{
		{&explorer.Login{Username: "client", Password: "wrong", Mechanism: "PLAIN"}, explorer.PhaseLogin},
		{nil, explorer.PhaseReady},
	} {
		s, err := m.OpenKafka(context.Background(), id, tc.login)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.After(40 * time.Second)
	wait:
		for {
			select {
			case ev := <-events:
				if ev.ID != s.ID {
					continue
				}
				switch ev.Phase {
				case explorer.PhaseError, explorer.PhaseReady, explorer.PhaseLogin:
					if ev.Phase != tc.want {
						t.Fatalf("expected %s, got %s %s", tc.want, ev.Phase, ev.Error)
					}
					break wait
				}
			case <-deadline:
				t.Fatal("agent timeout")
			}
		}
		m.Close(s.ID)
	}
}
