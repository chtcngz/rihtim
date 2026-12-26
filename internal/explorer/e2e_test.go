//go:build e2e

// End to end, against a Docker engine: go test -tags e2e ./internal/explorer -run E2E -v
// It runs a PostgreSQL, a Redis and a Kafka on a network of their own, none of their ports
// published, opens each one's explorer through the proxy and checks the tool reaches it; then
// closes them and removes everything it made. datacc's image comes from the archive in
// RIHTIM_TOOLS_DIR (datacc.tar.gz) where it is set, else from inside the test, as in Rıhtım. Both are
// made by go run ./tools/dataccimage, before the test is built.
package explorer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/pull"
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
	exec.Command("docker", "rm", "-f", "xp-pg", "xp-redis", "xp-kafka", "xp-kafka-plain", "xp-kafka-scram", "xp-redpanda", "xp-pg-file").Run()
	exec.Command("docker", "network", "rm", net).Run()
	sh(t, "network", "create", net)
	t.Cleanup(func() {
		exec.Command("docker", "rm", "-f", "xp-pg", "xp-redis", "xp-kafka", "xp-kafka-plain", "xp-kafka-scram", "xp-redpanda", "xp-pg-file").Run()
		exec.Command("docker", "network", "rm", net).Run()
	})
	sh(t, "run", "-d", "--name", "xp-pg", "--network", net, "-e", "POSTGRES_USER=shop", "-e", "POSTGRES_PASSWORD=s3cret", "postgres:16-alpine")
	// The password is in a file Rıhtım can't read: datacc opens with the connection set but not
	// connected, and its Connect dialog asks for the password.
	sh(t, "run", "-d", "--name", "xp-pg-file", "--network", net, "-e", "POSTGRES_USER=rep", "-e", "POSTGRES_PASSWORD_FILE=/tmp/pw",
		"--entrypoint", "sh", "postgres:16-alpine", "-c", "echo hidden > /tmp/pw && exec docker-entrypoint.sh postgres")
	sh(t, "run", "-d", "--name", "xp-redis", "--network", net, "redis:7-alpine", "redis-server", "--requirepass", "hunter2")
	sh(t, "run", "-d", "--name", "xp-kafka", "--network", net,
		"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=INTERNAL://0.0.0.0:29092,EXTERNAL://0.0.0.0:9092,CONTROLLER://localhost:9093",
		"-e", "KAFKA_ADVERTISED_LISTENERS=INTERNAL://xp-kafka:29092,EXTERNAL://localhost:9092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=INTERNAL:PLAINTEXT,EXTERNAL:PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=INTERNAL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1",
		"apache/kafka:3.9.0")
	// SASL_PLAINTEXT with PLAIN: the login is in the listener's JAAS config.
	sh(t, "run", "-d", "--name", "xp-kafka-plain", "--network", net,
		"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=SASL://0.0.0.0:29092,CONTROLLER://localhost:9093",
		"-e", "KAFKA_ADVERTISED_LISTENERS=SASL://xp-kafka-plain:29092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=SASL:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=SASL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_SASL_ENABLED_MECHANISMS=PLAIN", "-e", "KAFKA_SASL_MECHANISM_INTER_BROKER_PROTOCOL=PLAIN",
		"-e", `KAFKA_LISTENER_NAME_SASL_PLAIN_SASL_JAAS_CONFIG=org.apache.kafka.common.security.plain.PlainLoginModule required username="admin" password="admin-secret" user_admin="admin-secret";`,
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1",
		"apache/kafka:3.9.0")
	// SASL_PLAINTEXT with SCRAM-SHA-512: bitnami makes the client users SCRAM users.
	sh(t, "run", "-d", "--name", "xp-kafka-scram", "--network", net,
		"-e", "KAFKA_CFG_NODE_ID=0", "-e", "KAFKA_CFG_PROCESS_ROLES=controller,broker",
		"-e", "KAFKA_CFG_CONTROLLER_QUORUM_VOTERS=0@xp-kafka-scram:9093",
		"-e", "KAFKA_CFG_LISTENERS=CLIENT://:9092,CONTROLLER://:9093",
		"-e", "KAFKA_CFG_ADVERTISED_LISTENERS=CLIENT://xp-kafka-scram:9092",
		"-e", "KAFKA_CFG_LISTENER_SECURITY_PROTOCOL_MAP=CLIENT:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_CFG_CONTROLLER_LISTENER_NAMES=CONTROLLER", "-e", "KAFKA_CFG_INTER_BROKER_LISTENER_NAME=CLIENT",
		"-e", "KAFKA_CFG_SASL_ENABLED_MECHANISMS=SCRAM-SHA-512", "-e", "KAFKA_CFG_SASL_MECHANISM_INTER_BROKER_PROTOCOL=SCRAM-SHA-512",
		"-e", "KAFKA_CLIENT_USERS=app", "-e", "KAFKA_CLIENT_PASSWORDS=app-pw",
		"-e", "KAFKA_INTER_BROKER_USER=broker", "-e", "KAFKA_INTER_BROKER_PASSWORD=b-pw",
		"bitnamilegacy/kafka:3.9")

	// A Redpanda broker speaks Kafka too: its listeners are in its command.
	sh(t, "run", "-d", "--name", "xp-redpanda", "--network", net, "redpandadata/redpanda:v24.3.1", "redpanda", "start", "--mode", "dev-container", "--smp", "1",
		"--kafka-addr", "internal://0.0.0.0:9092,external://0.0.0.0:19092", "--advertise-kafka-addr", "internal://xp-redpanda:9092,external://localhost:19092")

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
	want := map[string]string{"xp-pg": "postgres", "xp-redis": "redis", "xp-kafka": "kafka", "xp-kafka-plain": "kafka", "xp-kafka-scram": "kafka", "xp-redpanda": "kafka"}
	for _, c := range list {
		if w, ok := want[c.Name]; ok && c.ExplorerType != w {
			t.Errorf("%s: explorerType %q, want %q", c.Name, c.ExplorerType, w)
		}
	}

	open := func(name string) explorer.SessionInfo {
		t.Helper()
		s, err := m.Open(ctx, name, nil)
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

	{
		s := open("xp-pg-file")
		if code, body := get(s.URL); code != 200 || !strings.Contains(strings.ToLower(body), "<html") {
			t.Fatalf("page: %d %.200s", code, body)
		}
		u, _ := url.Parse(s.URL)
		code, body := get("http://" + u.Host + u.Path + "api/session")
		if code != 200 || !strings.Contains(body, `"user":"rep"`) || !strings.Contains(body, `"host":"xp-pg-file"`) {
			t.Fatalf("xp-pg-file session: %d %.300s", code, body)
		}
		m.Close(s.ID)
	}

	for _, name := range []string{"xp-pg", "xp-redis", "xp-kafka", "xp-kafka-plain", "xp-kafka-scram", "xp-redpanda"} {
		s := open(name)
		t.Logf("%s ready at %s", name, s.URL)
		code, body := get(s.URL) // follows the token redirect
		if code != 200 || !strings.Contains(strings.ToLower(body), "<html") {
			t.Fatalf("%s page: %d %.200s", name, code, body)
		}
		u, _ := url.Parse(s.URL)
		base := "http://" + u.Host + u.Path
		switch name {
		case "xp-pg":
			// datacc, connected from the container's settings, reads its schema (through the proxy,
			// which takes the base path off and adds the tool's token).
			code, body = get(base + "api/schema")
			if code != 200 || !strings.Contains(body, `"database":"shop"`) {
				t.Fatalf("xp-pg schema: %d %.300s", code, body)
			}
			// The workspace's Kafka and Redis (on the same network) are connected in the same datacc: its
			// engine switch needs no second panel.
			if !slices.Equal(s.Companions, []string{"xp-kafka", "xp-redis"}) {
				t.Fatalf("xp-pg companions %v", s.Companions)
			}
			// Its panel does not wait for a broker that is still starting.
			for end := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
				if code, body = get(base + "api/kafka/cluster"); code == 200 || time.Now().After(end) {
					break
				}
			}
			if code != 200 || !strings.Contains(body, `"Host":"xp-kafka"`) {
				t.Fatalf("xp-pg's Kafka: %d %.300s", code, body)
			}
			code, body = get(base + "api/redis/keys?pattern=*&cursor=0&count=10")
			if code != 200 {
				t.Fatalf("xp-pg's Redis keys: %d %.300s", code, body)
			}
		case "xp-redis":
			code, body = get(base + "api/redis/keys?pattern=*&cursor=0&count=10")
			if code != 200 {
				t.Fatalf("xp-redis keys: %d %.300s", code, body)
			}
		}
		if s.Type == "kafka" {
			// Ready means that the brokers answered, with the login found in the settings.
			code, body = get(base + "api/kafka/cluster")
			if code != 200 || !strings.Contains(body, `"Host":"`+name+`"`) {
				t.Fatalf("%s: %d %.400s", name, code, body)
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
		if insp[0].Config.Labels["rihtim.helper"] != "explorer" || !insp[0].HostConfig.AutoRemove {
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

// The tool's image is pulled (its newest version under its tag), and then said to be up to date.
func TestE2EDataccUpdate(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return cl, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	m.Pulls.LoggedIn = func() []string { return nil } // Docker Hub, whatever this computer logged in to
	var last explorer.PullStatus
	m.OnPull = func(p explorer.PullStatus) { last = p }
	ctx := context.Background()
	if err := m.PullImage(ctx, "getccapps/datacc:latest"); err != nil {
		t.Skipf("Docker Hub not reachable: %v", err)
	}
	if last.Phase != "done" || last.Source != "getccapps/datacc:latest" {
		t.Fatalf("last pull status %+v", last)
	}
	us, err := m.CheckUpdates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range us {
		if u.Image == "getccapps/datacc:latest" && (u.Newer || u.Error != "" || u.Remote == "") {
			t.Fatalf("just pulled, yet %+v", u)
		}
	}
}

// datacc updates itself from the registry: the container that runs the old one goes on, a second look
// finds nothing newer, and a version chosen afterwards stays.
func TestE2EDataccUpdatesItself(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	const image, old, running = "getccapps/datacc:latest", "0.16.0", "xp-auto-old"
	ctx := context.Background()
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return cl, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	m.KeepDir = t.TempDir()
	m.Pulls.LoggedIn = func() []string { return nil }
	if err := m.UseVersion(ctx, old); err != nil {
		t.Skipf("Docker Hub not reachable: %v", err)
	}
	m.KeepDir = t.TempDir() // the engine's alone: not a version chosen
	exec.Command("docker", "rm", "-f", running).Run()
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", running).Run() })
	sh(t, "run", "-d", "--name", running, image)

	start := time.Now()
	news, ok := m.AutoUpdate(ctx)
	if !ok || !news.Installed || news.Version == old {
		t.Fatalf("%+v %v", news, ok)
	}
	t.Logf("updated to %s in %s", news.Version, time.Since(start).Round(time.Millisecond))
	info, err := cl.ImageInfoAPI(ctx, image)
	if err != nil || info.Version != news.Version || cl.ImageExists(ctx, "getccapps/datacc:"+news.Version) {
		t.Fatalf("%+v %v", info, err)
	}
	if out, err := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", running).Output(); err != nil || strings.TrimSpace(string(out)) != "true" {
		t.Fatalf("the old one's container: %s %v", out, err)
	}
	if us, err := m.CheckUpdates(ctx); err != nil || len(us) != 1 || us[0].Newer || us[0].Error != "" {
		t.Fatalf("just updated, yet %+v %v", us, err)
	}
	kept := m.KeepDir
	m.KeepDir = t.TempDir() // a new day
	if news, ok := m.AutoUpdate(ctx); ok {
		t.Fatalf("again: %+v", news)
	}
	m.KeepDir = kept
	if err := m.UseVersion(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(kept, "check.json")); err != nil {
		t.Fatal(err)
	}
	if news, ok := m.AutoUpdate(ctx); !ok || news.Installed {
		t.Fatalf("a version chosen: %+v %v", news, ok)
	}
	if info, err := cl.ImageInfoAPI(ctx, image); err != nil || info.Version != old {
		t.Fatalf("the version chosen was replaced: %+v %v", info, err)
	}
}

// datacc opens a PostgreSQL with no registry in reach: from inside Rıhtım, and, once updated or put
// back to an older version, from Rıhtım's folder after the engine lost every image of it.
func TestE2EDataccOffline(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	ctx := context.Background()
	const image, pg = "getccapps/datacc:latest", "xp-offline-pg"
	exec.Command("docker", "rm", "-f", pg).Run()
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", pg).Run() })
	sh(t, "run", "-d", "--name", pg, "-e", "POSTGRES_PASSWORD=s3cret", "postgres:16-alpine")
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return cl, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	m.KeepDir = t.TempDir()
	offline := func(on bool) {
		s := pull.Settings{}
		if on { // every pull goes to a registry that is not there
			s = pull.Settings{Strict: true, Rules: []pull.Rule{{Source: "*", Targets: []string{"127.0.0.1:1"}}}}
		}
		if _, err := m.Pulls.SetSettings(s); err != nil {
			t.Fatal(err)
		}
	}
	m.Pulls.LoggedIn = func() []string { return nil }
	statuses := make(chan explorer.SessionInfo, 64)
	m.OnStatus = func(s explorer.SessionInfo) { statuses <- s }
	open := func(step string) string {
		t.Helper()
		start := time.Now()
		s, err := m.Open(ctx, pg, nil)
		if err != nil {
			t.Fatal(step, err)
		}
		for st := range statuses {
			if st.ID != s.ID || st.Phase != explorer.PhaseReady && st.Phase != explorer.PhaseError {
				continue
			}
			if st.Phase == explorer.PhaseError {
				t.Fatalf("%s: %s", step, st.Error)
			}
			break
		}
		took := time.Since(start)
		m.Close(s.ID)
		info, err := cl.ImageInfoAPI(ctx, image)
		if err != nil {
			t.Fatal(step, err)
		}
		t.Logf("%s: datacc %s ready in %s", step, info.Version, took.Round(time.Millisecond))
		return info.Version
	}
	forget := func() { // the engine loses datacc, as with docker image prune -a
		t.Helper()
		for i := 0; i < 50; i++ {
			exec.Command("docker", "rmi", "-f", image).Run()
			if !cl.ImageExists(ctx, image) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the engine still has datacc")
	}
	list, err := m.ToolImages(ctx)
	if err != nil || list[0].Embedded == "" {
		t.Skipf("no datacc inside (go run ./tools/dataccimage): %v", err)
	}
	embedded := list[0].Embedded

	offline(true)
	forget()
	if got := open("offline, nothing in the engine"); got != embedded {
		t.Fatalf("opened %s, want %s", got, embedded)
	}
	open("again")
	offline(false)
	if us, err := m.CheckUpdates(ctx); err != nil || len(us) != 1 || us[0].Unknown {
		t.Errorf("the embedded version is not known to the registry: %+v %v", us, err)
	}
	if err := m.UseVersion(ctx, "0.13.0"); err != nil {
		t.Skipf("Docker Hub not reachable: %v", err)
	}
	offline(true)
	forget()
	if got := open("an older version, chosen, after a prune"); got != "0.13.0" {
		t.Fatalf("opened %s", got)
	}
	offline(false)
	if err := m.PullImage(ctx, image); err != nil {
		t.Fatal(err)
	}
	offline(true)
	forget()
	if got := open("updated, after a prune"); got == "0.13.0" {
		t.Fatalf("opened %s", got)
	}
}
