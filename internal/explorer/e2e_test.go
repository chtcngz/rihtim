//go:build e2e

// End to end, against a Docker engine: go test -tags e2e ./internal/explorer -run E2E -v
// It runs a PostgreSQL, a Redis and a Kafka on a network of their own, none of their ports
// published, opens each one's explorer through the proxy and checks the tool reaches it; then
// closes them and removes everything it made. The tools' images come from the archives in
// RIHTIM_TOOLS_DIR (whodb.tar.gz, redpanda-console.tar.gz) where it is set: the offline path.
package explorer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

func sh(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestE2EExplorers(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	ctx := context.Background()
	const net = "rihtim-xp-e2e"
	exec.Command("docker", "rm", "-f", "xp-pg", "xp-redis", "xp-kafka").Run()
	exec.Command("docker", "network", "rm", net).Run()
	sh(t, "network", "create", net)
	t.Cleanup(func() {
		exec.Command("docker", "rm", "-f", "xp-pg", "xp-redis", "xp-kafka").Run()
		exec.Command("docker", "network", "rm", net).Run()
	})
	sh(t, "run", "-d", "--name", "xp-pg", "--network", net, "-e", "POSTGRES_USER=shop", "-e", "POSTGRES_PASSWORD=s3cret", "postgres:16-alpine")
	sh(t, "run", "-d", "--name", "xp-redis", "--network", net, "redis:7-alpine", "redis-server", "--requirepass", "hunter2")
	sh(t, "run", "-d", "--name", "xp-kafka", "--network", net,
		"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=INTERNAL://0.0.0.0:29092,EXTERNAL://0.0.0.0:9092,CONTROLLER://localhost:9093",
		"-e", "KAFKA_ADVERTISED_LISTENERS=INTERNAL://xp-kafka:29092,EXTERNAL://localhost:9092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=INTERNAL:PLAINTEXT,EXTERNAL:PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=INTERNAL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1",
		"apache/kafka:3.9.0")

	m, err := explorer.NewManager(func() (explorer.Engine, error) { return cl, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	docker.SetExplorerDetector(m.Detect)
	statuses := make(chan explorer.SessionInfo, 64)
	m.OnStatus = func(s explorer.SessionInfo) {
		t.Logf("%s %s: %s %s", s.Type, s.Phase, s.Text, s.Error)
		statuses <- s
	}

	// The list names each one's explorer, and hides the tools.
	list, err := cl.ContainersAPI(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"xp-pg": "postgres", "xp-redis": "redis", "xp-kafka": "kafka"}
	for _, c := range list {
		if w, ok := want[c.Name]; ok && c.ExplorerType != w {
			t.Errorf("%s: explorerType %q, want %q", c.Name, c.ExplorerType, w)
		}
	}

	open := func(name string) explorer.SessionInfo {
		t.Helper()
		s, err := m.Open(ctx, name)
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		deadline := time.After(4 * time.Minute)
		for {
			select {
			case st := <-statuses:
				if st.ID != s.ID {
					continue
				}
				if st.Phase == explorer.PhaseError {
					t.Fatalf("%s: %s", name, st.Error)
				}
				if st.Phase == explorer.PhaseReady {
					return st
				}
			case <-deadline:
				t.Fatalf("%s: not ready", name)
			}
		}
	}
	client := &http.Client{Timeout: 20 * time.Second}
	get := func(u string) (int, string) {
		resp, err := client.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	for _, name := range []string{"xp-pg", "xp-redis", "xp-kafka"} {
		s := open(name)
		t.Logf("%s ready at %s", name, s.URL)
		code, body := get(s.URL) // follows the token redirect
		if code != 200 || !strings.Contains(strings.ToLower(body), "<html") {
			t.Fatalf("%s page: %d %.200s", name, code, body)
		}
		u, _ := url.Parse(s.URL)
		base := "http://" + u.Host + u.Path
		if name == "xp-kafka" {
			// Redpanda Console reaches the broker over the network: its brokers are listed.
			var ok bool
			for i := 0; i < 60 && !ok; i++ {
				code, body = get(base + "api/brokers")
				ok = code == 200 && strings.Contains(body, "xp-kafka")
				if !ok {
					time.Sleep(2 * time.Second)
				}
			}
			if !ok {
				t.Fatalf("console sees no broker: %d %.400s", code, body)
			}
		}
		// The tool's port is published on the loopback only, and the tool carries the label.
		var insp []struct {
			Config     struct{ Labels map[string]string }
			HostConfig struct {
				AutoRemove   bool
				PortBindings map[string][]struct{ HostIp string }
			}
		}
		id := sh(t, "ps", "-q", "--filter", "label=com.rihtim.explorer.target", "--filter", "name=rihtim-explorer-"+s.Type+"-"+s.ID)
		must(t, json.Unmarshal([]byte(sh(t, "inspect", id)), &insp))
		if insp[0].Config.Labels["com.rihtim.internal"] != "true" || !insp[0].HostConfig.AutoRemove {
			t.Fatalf("%s tool: labels %v autoremove %v", name, insp[0].Config.Labels, insp[0].HostConfig.AutoRemove)
		}
		for _, bs := range insp[0].HostConfig.PortBindings {
			for _, b := range bs {
				if b.HostIp != "127.0.0.1" {
					t.Fatalf("%s tool published on %q", name, b.HostIp)
				}
			}
		}
		list, _ := cl.ContainersAPI(ctx, false)
		for _, c := range list {
			if strings.HasPrefix(c.Name, "rihtim-explorer-") {
				t.Fatalf("the tool %s is listed", c.Name)
			}
		}
		m.Close(s.ID)
		time.Sleep(2 * time.Second)
		if left := sh(t, "ps", "-aq", "--filter", "id="+id); left != "" {
			t.Fatalf("%s tool left after close", name)
		}
		if code, _ := get(base); code != 404 {
			t.Fatalf("closed session answered %d", code)
		}
	}
	fmt.Println("all explorers opened and closed")
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
