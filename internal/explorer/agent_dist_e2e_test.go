//go:build e2e

package explorer_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// Exercise an operator-style TLS bootstrap and the broker address returned
// in metadata without relying on a Kubernetes DNS server or a host port.
func TestE2EKafkaAgentStrimzi(t *testing.T) {
	ip, ca := startTLSBroker(t, "IP:$ip")
	verifyDistribution(t, "", &explorer.Login{Bootstrap: ip + ":19094", CA: ca})
}

func startTLSBroker(t *testing.T, san string) (string, string) {
	t.Helper()
	image := "quay.io/strimzi/kafka:0.45.0-kafka-3.9.0"
	if other := os.Getenv("RIHTIM_KAFKA_TLS_IMAGE"); other != "" { // where quay.io is out of reach: apache/kafka:3.9.1
		image = other
	}
	name := fmt.Sprintf("rihtim-strimzi-%d", time.Now().UnixNano())
	script := `export LOG_DIR=/tmp/kafka-logs
 cd /opt/kafka
 ip=$(awk -v host="$HOSTNAME" '$2==host {print $1;exit}' /etc/hosts)
 test -n "$ip"
 keytool -genkeypair -alias kafka -keyalg RSA -storetype PKCS12 -keystore /tmp/server.p12 -storepass changeit -dname CN=broker -ext SAN=` + san + `
 keytool -exportcert -rfc -alias kafka -keystore /tmp/server.p12 -storepass changeit -file /tmp/ca.pem
 cat >/tmp/broker.properties <<EOF
process.roles=broker,controller
node.id=1
controller.quorum.voters=1@localhost:9093
controller.listener.names=CONTROLLER
listeners=CLIENT://0.0.0.0:19094,INTERNAL://0.0.0.0:9092,CONTROLLER://localhost:9093
advertised.listeners=CLIENT://$ip:19094,INTERNAL://localhost:9092
listener.security.protocol.map=CLIENT:SSL,INTERNAL:PLAINTEXT,CONTROLLER:PLAINTEXT
inter.broker.listener.name=INTERNAL
ssl.keystore.location=/tmp/server.p12
ssl.keystore.type=PKCS12
ssl.keystore.password=changeit
ssl.key.password=changeit
log.dirs=/tmp/logdata
EOF
 bin/kafka-storage.sh format -t MkU3OEVBNTcwNTJENDM2Qk -c /tmp/broker.properties
 exec bin/kafka-server-start.sh /tmp/broker.properties`
	id := sh(t, "run", "-d", "--network", "bridge", "--name", name, "--hostname", name, "-e", "KAFKA_HEAP_OPTS=-Xms128m -Xmx512m", "--entrypoint", "/bin/bash", image, "-ec", script)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(sh(t, "logs", "--tail", "32", id))
		}
		sh(t, "rm", "-fv", id)
	})
	ip := sh(t, "inspect", "--format", "{{.NetworkSettings.Networks.bridge.IPAddress}}", id)
	sh(t, "exec", id, "bash", "-ec", `cd /opt/kafka/bin
 ./kafka-topics.sh --bootstrap-server localhost:9092 --create --topic sample --partitions 1 --replication-factor 1
 echo ok | ./kafka-console-producer.sh --bootstrap-server localhost:9092 --topic sample`)
	return ip, sh(t, "exec", id, "cat", "/tmp/ca.pem")
}

func TestE2EKafkaAgentBitnami(t *testing.T) {
	name := fmt.Sprintf("rihtim-bitnami-%d", time.Now().UnixNano())
	sh(t, "network", "create", name)
	t.Cleanup(func() { sh(t, "network", "rm", name) })
	id := sh(t, "run", "-d", "--network", name, "--name", name,
		"-e", "KAFKA_CFG_NODE_ID=0", "-e", "KAFKA_CFG_PROCESS_ROLES=controller,broker",
		"-e", "KAFKA_CFG_CONTROLLER_QUORUM_VOTERS=0@"+name+":9093",
		"-e", "KAFKA_CFG_LISTENERS=CLIENT://:9092,CONTROLLER://:9093",
		"-e", "KAFKA_CFG_ADVERTISED_LISTENERS=CLIENT://"+name+":9092",
		"-e", "KAFKA_CFG_LISTENER_SECURITY_PROTOCOL_MAP=CLIENT:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_CFG_CONTROLLER_LISTENER_NAMES=CONTROLLER", "-e", "KAFKA_CFG_INTER_BROKER_LISTENER_NAME=CLIENT",
		"-e", "KAFKA_CFG_SASL_ENABLED_MECHANISMS=SCRAM-SHA-512", "-e", "KAFKA_CFG_SASL_MECHANISM_INTER_BROKER_PROTOCOL=SCRAM-SHA-512",
		"-e", "KAFKA_CLIENT_USERS=app", "-e", "KAFKA_CLIENT_PASSWORDS=app-pw",
		"-e", "KAFKA_INTER_BROKER_USER=broker", "-e", "KAFKA_INTER_BROKER_PASSWORD=b-pw", "bitnamilegacy/kafka:3.9")
	t.Cleanup(func() { sh(t, "rm", "-fv", id) })
	sh(t, "exec", id, "bash", "-ec", `cd /opt/bitnami/kafka/bin
 printf '%s\n' 'security.protocol=SASL_PLAINTEXT' 'sasl.mechanism=SCRAM-SHA-512' 'sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username="app" password="app-pw";' >/tmp/client.properties
 ./kafka-topics.sh --bootstrap-server localhost:9092 --command-config /tmp/client.properties --create --topic sample --partitions 1 --replication-factor 1
 echo ok | ./kafka-console-producer.sh --bootstrap-server localhost:9092 --producer.config /tmp/client.properties --topic sample`)
	verifyDistribution(t, id, nil)
}

func verifyDistribution(t *testing.T, id string, login *explorer.Login) {
	t.Helper()
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Fatal("Docker required")
	}
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return apart{cl}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	events := make(chan explorer.SessionInfo, 32)
	m.OnStatus = func(s explorer.SessionInfo) { events <- s }
	s, err := m.OpenKafka(t.Context(), id, login)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(time.Minute)
	for s.Phase != explorer.PhaseReady {
		select {
		case s = <-events:
			if s.Phase == explorer.PhaseError || s.Phase == explorer.PhaseLogin {
				t.Fatal(s.Error, s.Text)
			}
		case <-deadline:
			t.Fatal("agent timeout")
		}
	}
	root, _ := url.Parse(s.URL)
	client := http.Client{Timeout: 18 * time.Second}
	get := func(path string) string {
		u, _ := root.Parse(path)
		res, err := client.Get(u.String())
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%d: %s %v", res.StatusCode, b, err)
		}
		return string(b)
	}
	var meta struct {
		Cluster string
		Topics  []struct{ Name, ID string }
	}
	if err := json.Unmarshal([]byte(get("cluster")), &meta); err != nil {
		t.Fatal(err)
	}
	for _, topic := range meta.Topics {
		if topic.Name != "sample" {
			continue
		}
		b := get("records?topic=sample&partition=0&offset=first&id=" + url.QueryEscape(topic.ID) + "&cluster=" + url.QueryEscape(meta.Cluster))
		if !strings.Contains(b, `"Value":"b2s="`) {
			t.Fatal(b)
		}
		return
	}
	t.Fatal("sample not visible")
}
