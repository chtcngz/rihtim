//go:build e2e

// End to end, against a Docker engine: go test -tags e2e ./internal/plugins -run E2E -v
// It pulls tchiotludo/akhq and apache/kafka, runs two small workspaces with a Kafka each and AKHQ,
// and removes everything it made.
package plugins_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/pull"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
)

// A workspace whose Kafka has a listener for containers and one for the machine, as the sample's.
func workspace(t *testing.T, project, service, network string, extPort int) string {
	dir := t.TempDir()
	nets := ""
	if network != "" {
		nets = fmt.Sprintf("    networks: [%s]\nnetworks:\n  %s: {}\n", network, network)
	}
	compose := fmt.Sprintf(`name: %[1]s
services:
  %[2]s:
    image: apache/kafka:3.9.0
    ports: ["%[3]d:9092"]
    environment:
      KAFKA_NODE_ID: 1
      KAFKA_PROCESS_ROLES: broker,controller
      KAFKA_LISTENERS: INTERNAL://0.0.0.0:29092,EXTERNAL://0.0.0.0:9092,CONTROLLER://:9093
      KAFKA_ADVERTISED_LISTENERS: INTERNAL://%[2]s:29092,EXTERNAL://localhost:%[3]d
      KAFKA_LISTENER_SECURITY_PROTOCOL_MAP: CONTROLLER:PLAINTEXT,INTERNAL:PLAINTEXT,EXTERNAL:PLAINTEXT
      KAFKA_INTER_BROKER_LISTENER_NAME: INTERNAL
      KAFKA_CONTROLLER_LISTENER_NAMES: CONTROLLER
      KAFKA_CONTROLLER_QUORUM_VOTERS: 1@%[2]s:9093
      KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR: 1
%[4]s`, project, service, extPort, nets)
	must(t, os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(compose), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "rihtim.yaml"), []byte("project: "+project+"\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\n"), 0o644))
	return dir
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func up(t *testing.T, ctx context.Context, dir string) {
	t.Helper()
	if _, err := run.Output(ctx, dir, "docker", "compose", "up", "-d", "--wait"); err != nil {
		t.Fatal(err)
	}
}

func wsOf(t *testing.T, dir string) *plugins.Workspace {
	c, err := config.Load(dir)
	must(t, err)
	return plugins.WorkspaceOf(dir, c)
}

// clusters asks AKHQ which clusters it has, waiting for it to answer.
func clusters(t *testing.T, port int) []string {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://localhost:%d/api/cluster", port))
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				var list []struct{ ID string }
				must(t, json.Unmarshal(body, &list))
				var ids []string
				for _, c := range list {
					ids = append(ids, c.ID)
				}
				sort.Strings(ids)
				return ids
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatal("AKHQ did not answer")
	return nil
}

// topics lists a cluster's topics through AKHQ: it reached the broker.
func topics(t *testing.T, port int, cluster string) string {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://localhost:%d/api/%s/topic?show=ALL", port, cluster))
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			last = fmt.Sprintf("%d %s", resp.StatusCode, body)
			if resp.StatusCode == 200 {
				return string(body)
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("AKHQ did not reach %s: %s", cluster, last)
	return ""
}

func TestE2E(t *testing.T) {
	ctx := context.Background()
	w := io.Writer(os.Stdout)
	one := workspace(t, "e2e-one", "kafka", "backend", 19092)
	two := workspace(t, "e2e-two", "broker", "", 19093)
	empty := t.TempDir()
	must(t, os.WriteFile(filepath.Join(empty, "docker-compose.yml"), []byte("name: e2e-none\nservices:\n  web:\n    image: nginx\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(empty, "rihtim.yaml"), []byte("project: e2e-none\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\n"), 0o644))

	m := plugins.New(t.TempDir())
	// Its image comes through the pull service, as in the app (no registry logged in: Docker Hub).
	pulls, err := pull.New("")
	must(t, err)
	pulls.LoggedIn = func() []string { return nil }
	var ensured []string
	m.Ensure = func(ctx context.Context, image, reason string, out io.Writer) error {
		ensured = append(ensured, image+" for "+reason)
		return pulls.Ensure(ctx, docker.DefaultManager().ActiveClient(), image, reason, nil)
	}
	t.Cleanup(func() {
		_ = m.Uninstall(ctx, "akhq", io.Discard)
		for _, d := range []string{one, two} {
			_, _ = run.Output(ctx, d, "docker", "compose", "down", "-v")
		}
	})
	up(t, ctx, one)
	up(t, ctx, two)

	// Installed with the first workspace open: connected to its Kafka over its network.
	ws1 := wsOf(t, one)
	must(t, m.Install(ctx, "akhq", ws1, w))
	if len(ensured) == 0 || !strings.HasPrefix(ensured[0], "tchiotludo/akhq:") || !strings.HasSuffix(ensured[0], " for extension AKHQ") {
		t.Fatalf("the image was not ensured: %v", ensured)
	}
	if got := clusters(t, 8085); strings.Join(got, ",") != "ws-e2e-one" {
		t.Fatalf("clusters: %v", got)
	}
	topics(t, 8085, "ws-e2e-one")
	if p := m.Pending(ctx, ws1); p != "" {
		t.Errorf("nothing should be pending: %s", p)
	}

	// A broker added by hand stays whatever the workspace.
	must(t, m.SetManual("akhq", []plugins.Connection{{Name: "mine", Bootstrap: "localhost:19092"}}))
	must(t, m.Sync(ctx, ws1, w))
	if got := clusters(t, 8085); strings.Join(got, ",") != "mine,ws-e2e-one" {
		t.Fatalf("with a manual broker: %v", got)
	}

	// Another workspace opens: AKHQ leaves the first's network, joins the second's, restarts.
	ws2 := wsOf(t, two)
	if p := m.Pending(ctx, ws2); p == "" {
		t.Fatal("a switch should be pending")
	}
	must(t, m.Sync(ctx, ws2, w))
	if got := clusters(t, 8085); strings.Join(got, ",") != "mine,ws-e2e-two" {
		t.Fatalf("after the switch: %v", got)
	}
	topics(t, 8085, "ws-e2e-two")
	st := m.List(ctx, ws2)[0]
	nets := map[string]bool{}
	for _, c := range st.Connections {
		nets[c.Network] = c.Attached
	}
	if !nets["e2e-two_default"] || st.State != "running" {
		t.Errorf("status: %+v", st)
	}

	// The second workspace stops: its network goes though AKHQ is on it.
	s2, err := stack.Open(two)
	must(t, err)
	must(t, s2.Down(ctx, w))
	if _, err := run.Output(ctx, "", "docker", "network", "inspect", "e2e-two_default"); err == nil {
		t.Error("the network of the stopped workspace is still there")
	}
	up(t, ctx, two)
	if p := m.Pending(ctx, ws2); !strings.Contains(p, "") || p == "" {
		t.Error("the restarted workspace's network should be joined again")
	}
	must(t, m.Sync(ctx, ws2, w))
	topics(t, 8085, "ws-e2e-two")

	// A workspace with no Kafka: AKHQ goes on with the broker added by hand alone…
	ws3 := wsOf(t, empty)
	must(t, m.Sync(ctx, ws3, w))
	if got := clusters(t, 8085); strings.Join(got, ",") != "mine" {
		t.Fatalf("no Kafka in the workspace: %v", got)
	}
	// …and stops when there is none: it waits for the address to be given.
	must(t, m.SetManual("akhq", nil))
	must(t, m.Sync(ctx, ws3, w))
	if st := m.List(ctx, ws3)[0]; st.State != "waiting" || st.Problem == "" {
		t.Fatalf("with nothing to connect to: %+v", st)
	}
	// Given by hand for that workspace, it starts again; the other workspaces are not affected.
	must(t, m.SetWorkspaceConnection("akhq", empty, &plugins.Connection{Bootstrap: "kafka:29092", Network: "e2e-one_backend"}))
	must(t, m.Sync(ctx, ws3, w))
	if got := clusters(t, 8085); strings.Join(got, ",") != "ws-e2e-none" {
		t.Fatalf("given by hand: %v", got)
	}
	topics(t, 8085, "ws-e2e-none")
	must(t, m.Sync(ctx, ws1, w))
	if got := clusters(t, 8085); strings.Join(got, ",") != "ws-e2e-one" {
		t.Fatalf("back to the first workspace: %v", got)
	}
	_ = docker.PluginLabel
}
