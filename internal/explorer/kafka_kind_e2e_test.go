//go:build e2e

package explorer_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/explorer"
)

// Requires the disposable lab in scripts/perf/kafka-lab.yaml. Never use
// the caller's current kubectl context or print private key material.
func TestKindKafkaAgent(t *testing.T) {
	if os.Getenv("RIHTIM_KIND_LAB") != "1" {
		t.Skip("requires disposable kind lab")
	}
	kube := func(args ...string) []byte {
		cmd := exec.Command("kubectl", append([]string{"--context", "kind-rihtim-kafka-p0", "-n", "kafka"}, args...)...)
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("lab command %s: %v", args[0], err)
		}
		return b
	}
	var secret struct{ Data map[string]string }
	if err := json.Unmarshal(kube("get", "secret", "reader", "-o", "json"), &secret); err != nil {
		t.Fatal(err)
	}
	field := func(k string) string {
		b, err := base64.StdEncoding.DecodeString(secret.Data[k])
		if err != nil || len(b) == 0 {
			t.Fatal("missing", k)
		}
		return string(b)
	}
	host := strings.TrimSpace(string(kube("get", "kafka", "lab", "-o", `jsonpath={.status.listeners[?(@.name=="secure")].bootstrapServers}`)))
	if host == "" {
		t.Fatal("no external bootstrap address")
	}
	kube("exec", "lab-pool-0", "--", "bash", "-ec", `cd /opt/kafka/bin
 ./kafka-topics.sh --bootstrap-server lab-kafka-bootstrap:9092 --create --if-not-exists --topic sample --partitions 1 --replication-factor 1
 echo ok | ./kafka-console-producer.sh --bootstrap-server lab-kafka-bootstrap:9092 --topic sample`)
	clientCert, clientKey := field("user.crt"), field("user.key")
	if err := json.Unmarshal(kube("get", "secret", "lab-cluster-ca-cert", "-o", "json"), &secret); err != nil {
		t.Fatal(err)
	}
	verifyDistribution(t, "", &explorer.Login{Network: "kind", Bootstrap: "rihtim-kafka-p0-control-plane:32094", CA: field("ca.crt"), Cert: clientCert, Key: clientKey})
}
