//go:build e2e

package main

import (
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

// Redpanda, like Kafka before 2.8, gives topics no id. Its topics are read, written and deleted all
// the same: Rıhtım has no other screen for them.
func TestE2EBrokerWithoutTopicIDs(t *testing.T) {
	name := fmt.Sprintf("rihtim-noid-%d", time.Now().UnixNano())
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("run", "-d", "--name", name, "-p", "127.0.0.1:39092:39092", "redpandadata/redpanda:v24.3.1", "redpanda", "start", "--mode", "dev-container", "--smp", "1",
		"--kafka-addr", "local://0.0.0.0:39092", "--advertise-kafka-addr", "local://127.0.0.1:39092")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-fv", name).Run() })
	t.Setenv("KAFKA_BROKERS", "127.0.0.1:39092")
	opts, err := options()
	if err != nil {
		t.Fatal(err)
	}
	client, err := kgo.NewClient(opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	a := kadm.NewClient(client)
	var meta kadm.Metadata
	for i := 0; ; i++ {
		if meta, err = a.Metadata(t.Context()); err == nil && len(meta.Brokers) == 1 {
			break
		}
		if i == 60 {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	apply := func(c change) string {
		t.Helper()
		c.Cluster, c.Topic, c.Confirm = meta.Cluster, "orders", c.Action+" orders"
		got, err := applyChange(t.Context(), a, opts, c)
		if err != nil {
			t.Fatalf("%s: %v", c.Action, err)
		}
		return got
	}
	apply(change{Action: "create", Partitions: 1, Replicas: 1})
	meta, err = a.Metadata(t.Context(), "orders")
	if err != nil {
		t.Fatal(err)
	}
	topic := meta.Topics["orders"]
	if topic.ID != (kadm.TopicID{}) {
		t.Skip("this Redpanda gives topic ids")
	}
	id := topic.ID.String()
	apply(change{Action: "produce", ID: id, Key: []byte("k"), Value: []byte("written")})
	q := url.Values{"topic": {"orders"}, "partition": {"0"}, "offset": {"first"}, "id": {id}, "cluster": {meta.Cluster}}
	got, err := query(t.Context(), a, opts, "/records", q)
	if err != nil {
		t.Fatal(err)
	}
	if p := got.(page); len(p.Records) != 1 || string(p.Records[0].Value) != "written" || p.End != "1" {
		t.Fatalf("%+v", p)
	}
	// Another cluster, and an id the topic does not have, are refused as elsewhere.
	for k, v := range map[string]string{"cluster": "other", "id": "MTIzNDU2Nzg5MDEyMzQ1Ng==", "topic": "missing"} {
		bad := url.Values{}
		for key, val := range q {
			bad[key] = val
		}
		bad.Set(k, v)
		if _, err := query(t.Context(), a, opts, "/records", bad); err == nil {
			t.Errorf("read with another %s", k)
		}
	}
	apply(change{Action: "delete", ID: id})
}
