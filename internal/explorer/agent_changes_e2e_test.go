//go:build e2e

package explorer_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"github.com/chtcngz/rihtim/internal/explorer"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func testKafkaChanges(t *testing.T, m *explorer.Manager, name, id, cluster string) {
	t.Helper()
	registry := sh(t, "run", "-d", "--network", name, "--name", name+"-registry", "-e", "SCHEMA_REGISTRY_HOST_NAME="+name+"-registry", "-e", "SCHEMA_REGISTRY_KAFKASTORE_BOOTSTRAP_SERVERS="+name+"-1:29092", "-e", "SCHEMA_REGISTRY_KAFKASTORE_TOPIC_REPLICATION_FACTOR=1", "-e", "SCHEMA_REGISTRY_LISTENERS=http://0.0.0.0:8081", "confluentinc/cp-schema-registry:7.9.0")
	t.Cleanup(func() { sh(t, "rm", "-fv", registry) })
	var schema struct{ ID uint32 }
	raw := sh(t, "exec", registry, "bash", "-ec", `for i in {1..60}; do curl -sf http://localhost:8081/subjects >/dev/null && break; sleep 1; done
 curl -sf -H 'Content-Type: application/vnd.schemaregistry.v1+json' --data '{"schema":"\"string\""}' http://localhost:8081/subjects/lab-value/versions`)
	if err := json.Unmarshal([]byte(raw), &schema); err != nil || schema.ID == 0 {
		t.Fatal(raw, err)
	}
	s, err := m.OpenKafka(context.Background(), id, &explorer.Login{Manage: true, Registry: "http://" + name + "-registry:8081"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(s.ID)
	deadline := time.Now().Add(time.Minute)
	for s.Phase != explorer.PhaseReady {
		if time.Now().After(deadline) || s.Phase == explorer.PhaseError {
			t.Fatal(s.Error)
		}
		time.Sleep(100 * time.Millisecond)
		for _, current := range m.Sessions() {
			if current.ID == s.ID {
				s = current
			}
		}
	}
	root, _ := url.Parse(s.URL)
	req := func(path string, body any) string {
		t.Helper()
		u, _ := root.Parse(path)
		method := "GET"
		var b bytes.Buffer
		if body != nil {
			method = "POST"
			if err := json.NewEncoder(&b).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		r, _ := http.NewRequest(method, u.String(), &b)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Rihtim-Change", "confirm")
		resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s %v: %s", path, body, data)
		}
		return string(data)
	}
	var topicID string
	change := func(action, target string, params map[string]any) {
		t.Helper()
		params["Action"] = action
		params["Cluster"] = cluster
		params["Confirm"] = action + " " + target
		params["Topic"] = "lab"
		params["ID"] = topicID
		req("manage", params)
	}
	change("create", "lab", map[string]any{"Partitions": 1, "Replicas": 1})
	var data struct{ Topics []struct{ Name, ID string } }
	if err := json.Unmarshal([]byte(req("cluster", nil)), &data); err != nil {
		t.Fatal(err)
	}
	for _, x := range data.Topics {
		if x.Name == "lab" {
			topicID = x.ID
		}
	}
	if topicID == "" {
		t.Fatal("no topic ID")
	}
	change("configure", "lab", map[string]any{"Config": "cleanup.policy", "Setting": "compact"})
	change("expand", "lab", map[string]any{"Partitions": 2})
	for _, op := range []string{"acl-add", "acl-remove"} {
		change(op, "lab", map[string]any{"Principal": "User:sample-reader", "Permission": "ALLOW", "Host": "*", "Operation": "READ"})
	}
	value := binary.BigEndian.AppendUint32([]byte{0}, schema.ID)
	value = append(value, 4, 'o', 'k')
	change("produce", "lab", map[string]any{"Partition": 0, "Key": []byte("a"), "Value": value})
	path := "records?topic=lab&partition=0&offset=first&schema=1&cluster=" + url.QueryEscape(cluster) + "&id=" + url.QueryEscape(topicID)
	if result := req(path, nil); !strings.Contains(result, `"Decoded":"schema `) || !strings.Contains(result, "ok") {
		t.Fatal(result)
	}
	change("produce", "lab", map[string]any{"Partition": 0, "Key": []byte("a"), "Value": nil})
	if result := req(path, nil); !strings.Contains(result, `"Value":null`) {
		t.Fatal(result)
	}
	if edge := os.Getenv("RIHTIM_TEST_BROWSER"); edge != "" && os.Getenv("RIHTIM_KAFKA_BROWSER") == "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		if b, e := exec.CommandContext(ctx, "node", "../../scripts/perf/kafka-browser.mjs", edge, t.TempDir(), s.URL, "manage").CombinedOutput(); e != nil {
			t.Fatalf("browser management: %v %s", e, b)
		}
		// The bytes typed in the form, read back outside of the browser.
		if result := req(path, nil); !strings.Contains(result, base64.StdEncoding.EncodeToString([]byte(`{"şehir":"İzmir"}`))) {
			t.Fatal(result)
		}
	}
	change("reset", "lag-test/lab/0", map[string]any{"Group": "lag-test", "Partition": 0, "Offset": "1"})
	if result := req("lag?group=lag-test", nil); !strings.Contains(result, `"Topic":"lab"`) {
		t.Fatal(result)
	}
	change("delete-group", "lag-test", map[string]any{"Group": "lag-test"})
	change("delete", "lab", map[string]any{})
}
