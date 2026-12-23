//go:build e2e

package explorer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// A broker that names only this computer's address to its clients, the usual one for local work and
// the images' default: the topic list comes from the address it was opened with, the records from the
// one the broker names, and both must be the container.
func TestE2EKafkaOnlyOnLocalhost(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	// The listener's port in the container is not the one it names, as with -p 9092:19092.
	mapped := []string{"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=PLAINTEXT://:19092,CONTROLLER://:9093", "-e", "KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://localhost:9092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=PLAINTEXT:PLAINTEXT,CONTROLLER:PLAINTEXT", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1"}
	ownNetwork := fmt.Sprintf("rihtim-localhost-%d", time.Now().UnixNano())
	sh(t, "network", "create", ownNetwork)
	t.Cleanup(func() { sh(t, "network", "rm", ownNetwork) })
	for _, c := range []struct {
		name, network string
		args          []string
	}{
		{"the image's own settings", "bridge", nil},
		{"another port in the container", ownNetwork, mapped},
	} {
		t.Run(c.name, func(t *testing.T) {
			id := sh(t, append(append([]string{"run", "-d", "--network", c.network}, c.args...), "apache/kafka:3.9.1")...)
			t.Cleanup(func() { sh(t, "rm", "-fv", id) })
			m, err := explorer.NewManager(func() (explorer.Engine, error) { return apart{cl}, nil })
			if err != nil {
				t.Fatal(err)
			}
			defer m.Shutdown()
			events := make(chan explorer.SessionInfo, 32)
			m.OnStatus = func(s explorer.SessionInfo) { events <- s }
			s, err := m.OpenKafka(context.Background(), id, nil)
			if err != nil {
				t.Fatal(err)
			}
			for deadline := time.After(time.Minute); s.Phase != explorer.PhaseReady; {
				select {
				case s = <-events:
					if s.Phase == explorer.PhaseError {
						t.Fatal(s.Error)
					}
				case <-deadline:
					t.Fatal("the agent is not ready")
				}
			}
			root, _ := url.Parse(s.URL)
			client := http.Client{Timeout: 18 * time.Second}
			ask := func(path string) string {
				t.Helper()
				u, err := root.Parse(path)
				if err != nil {
					t.Fatal(err)
				}
				res, err := client.Get(u.String())
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				b, _ := io.ReadAll(res.Body)
				if res.StatusCode != http.StatusOK {
					t.Fatalf("%s: %d %s", path, res.StatusCode, b)
				}
				return string(b)
			}
			orders(t, id, c.args != nil)
			var meta struct {
				Cluster string
				Topics  []struct{ Name, ID string }
			}
			if err := json.Unmarshal([]byte(ask("cluster")), &meta); err != nil {
				t.Fatal(err)
			}
			topic := ""
			for _, x := range meta.Topics {
				if x.Name == "orders" {
					topic = x.ID
				}
			}
			var page struct{ Records []struct{ Value []byte } }
			if err := json.Unmarshal([]byte(ask("records?topic=orders&partition=0&offset=first&id="+url.QueryEscape(topic)+"&cluster="+url.QueryEscape(meta.Cluster))), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Records) != 3 || string(page.Records[2].Value) != "3" {
				t.Fatalf("%+v", page)
			}
		})
	}
}

// orders makes the topic orders with the records 1, 2 and 3. Where the broker listens on another
// port than the one it names, a relay in the container stands for the published port.
func orders(t *testing.T, id string, relay bool) {
	t.Helper()
	if relay {
		helper := sh(t, "run", "-d", "--network", "container:"+id, "node:22-bookworm-slim", "node", "-e",
			`const n=require("net");n.createServer(a=>{const b=n.connect(19092,"127.0.0.1");a.pipe(b).pipe(a);a.on("error",()=>b.destroy());b.on("error",()=>a.destroy())}).listen(9092)`)
		t.Cleanup(func() { sh(t, "rm", "-f", helper) })
	}
	sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 for i in 1 2 3 4 5; do ./kafka-topics.sh --bootstrap-server localhost:9092 --create --if-not-exists --topic orders --partitions 1 --replication-factor 1 && break; sleep 2; done
 seq 1 3 | ./kafka-console-producer.sh --bootstrap-server localhost:9092 --topic orders`)
}
