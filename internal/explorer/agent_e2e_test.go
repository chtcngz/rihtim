//go:build e2e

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
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

func TestE2EKafkaAgent(t *testing.T)      { runKafkaAgent(t, 1) }
func TestE2EKafkaAgentMulti(t *testing.T) { runKafkaAgent(t, 3) }

// With one of three brokers down, its unreplicated partitions have no leader.
// The topic list and every other partition must stay readable.
func checkOfflineBroker(t *testing.T, root *url.URL, get func(string) string, cluster string, ids []string) {
	t.Helper()
	sh(t, "exec", ids[0], "/opt/kafka/bin/kafka-topics.sh", "--bootstrap-server", "localhost:29092", "--create", "--topic", "fragile", "--partitions", "3", "--replication-factor", "1")
	sh(t, "stop", "-t", "15", ids[2])
	defer sh(t, "start", ids[2])
	deadline := time.Now().Add(40 * time.Second)
	for {
		var now struct {
			Topics []struct {
				Name, ID   string
				Partitions []struct {
					Partition, Leader int
					Problem           string
				}
			}
		}
		if err := json.Unmarshal([]byte(get("cluster")), &now); err != nil {
			t.Fatal(err)
		}
		id, offline, online := "", 0, []int{}
		for _, topic := range now.Topics {
			if topic.Name != "fragile" {
				continue
			}
			id = topic.ID
			for _, p := range topic.Partitions {
				if p.Leader < 0 && p.Problem != "" {
					offline++
				} else {
					online = append(online, p.Partition)
				}
			}
		}
		if offline == 1 && len(online) == 2 {
			for _, p := range online {
				page := get(fmt.Sprintf("records?topic=fragile&partition=%d&offset=first&id=%s&cluster=%s", p, url.QueryEscape(id), url.QueryEscape(cluster)))
				if !strings.Contains(page, `"Records":[]`) {
					t.Fatal(page)
				}
			}
			t.Log("one broker down: topic list and online partitions stay readable")
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("offline partition not reported: %+v", now)
		}
		time.Sleep(time.Second)
	}
}
func runKafkaAgent(t *testing.T, brokers int) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Fatal("Docker required")
	}
	dir, err := filepath.Abs("../../tools")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIHTIM_TOOLS_DIR", dir)
	name := fmt.Sprintf("rihtim-agent-test-%d-%d", brokers, time.Now().UnixNano())
	sh(t, "network", "create", name)
	t.Cleanup(func() { sh(t, "network", "rm", name) })
	var voters []string
	for i := 1; i <= brokers; i++ {
		voters = append(voters, fmt.Sprintf("%d@%s-%d:9093", i, name, i))
	}
	var ids []string
	for i := 1; i <= brokers; i++ {
		host := fmt.Sprintf("%s-%d", name, i)
		id := sh(t, "run", "-d", "--network", name, "--name", host,
			"-e", fmt.Sprintf("KAFKA_NODE_ID=%d", i), "-e", "KAFKA_PROCESS_ROLES=broker,controller",
			"-e", "KAFKA_AUTHORIZER_CLASS_NAME=org.apache.kafka.metadata.authorizer.StandardAuthorizer", "-e", "KAFKA_SUPER_USERS=User:ANONYMOUS",
			"-e", "KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR=1", "-e", "KAFKA_TRANSACTION_STATE_LOG_MIN_ISR=1",
			"-e", "KAFKA_HEAP_OPTS=-Xms128m -Xmx256m", "-e", "CLUSTER_ID=MkU3OEVBNTcwNTJENDM2Qk",
			"-e", "KAFKA_LISTENERS=INTERNAL://0.0.0.0:29092,CONTROLLER://0.0.0.0:9093",
			"-e", "KAFKA_ADVERTISED_LISTENERS=INTERNAL://"+host+":29092",
			"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=INTERNAL:PLAINTEXT,CONTROLLER:PLAINTEXT",
			"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=INTERNAL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
			"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS="+strings.Join(voters, ","), "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1", "apache/kafka:3.9.1")
		t.Cleanup(func() { sh(t, "rm", "-fv", id) })
		ids = append(ids, id)
	}
	id := ids[0]
	sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 for i in 1 2 3 4 5; do ./kafka-topics.sh --bootstrap-server localhost:29092 --create --if-not-exists --topic sample --partitions 1 --replication-factor `+fmt.Sprint(brokers)+` && break; sleep 2; done
 seq 1 1000 | ./kafka-console-producer.sh --bootstrap-server localhost:29092 --topic sample`)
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
	deadline := time.After(time.Minute)
	for s.Phase != explorer.PhaseReady {
		select {
		case s = <-events:
			if s.Phase == explorer.PhaseError {
				t.Fatal(s.Error)
			}
		case <-deadline:
			t.Fatal("agent timeout")
		}
	}
	root, _ := url.Parse(s.URL)
	client := http.Client{Timeout: 18 * time.Second}
	get := func(path string) string {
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
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %d %s %v", path, res.StatusCode, b, err)
		}
		return string(b)
	}
	if !strings.Contains(get(""), "ui.js") || !strings.Contains(get("ui.js"), "selectTopic") || !strings.Contains(get("cluster"), "sample") {
		t.Fatal("missing UI or topic")
	}
	var meta struct {
		Cluster string
		Brokers []struct{ NodeID int }
		Topics  []struct {
			Name, ID   string
			Partitions []struct{ Leader int }
		}
	}
	if err := json.Unmarshal([]byte(get("cluster")), &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Brokers) != brokers {
		t.Fatalf("expected %d brokers: %+v", brokers, meta)
	}
	var leader int
	var topicID string
	for _, topic := range meta.Topics {
		if topic.Name == "sample" {
			topicID = topic.ID
			leader = topic.Partitions[0].Leader
		}
	}
	if topicID == "" {
		t.Fatal("no topic id")
	}
	path := "records?topic=sample&partition=0&id=" + url.QueryEscape(topicID) + "&cluster=" + url.QueryEscape(meta.Cluster) + "&offset="
	if edge := os.Getenv("RIHTIM_TEST_BROWSER"); edge != "" && os.Getenv("RIHTIM_KAFKA_BROWSER") == "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
		defer cancel()
		if b, e := exec.CommandContext(ctx, "node", "../../scripts/perf/kafka-browser.mjs", edge, t.TempDir(), s.URL).CombinedOutput(); e != nil {
			t.Fatalf("browser interaction: %v %s", e, b)
		}
	} else if edge := os.Getenv("RIHTIM_TEST_BROWSER"); edge != "" {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, edge, "--headless=new", "--disable-extensions", "--no-first-run", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=4000", "--dump-dom", s.URL)
		dom, err := cmd.Output()
		if err != nil || !strings.Contains(string(dom), "<span>sample</span><span>1</span>") {
			t.Fatalf("browser failed: %v %.1600s", err, dom)
		}
	}
	start := time.Now()
	next := "first"
	for count := 0; count < 1000; {
		var page struct {
			Next    string
			Records []struct {
				Offset string
				Value  []byte
			}
		}
		if err := json.Unmarshal([]byte(get(path+next)), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Records) == 0 || len(page.Records) > 50 {
			t.Fatal("bad page size")
		}
		for _, r := range page.Records {
			if r.Offset != fmt.Sprint(count) || string(r.Value) != fmt.Sprint(count+1) {
				t.Fatalf("unexpected record %d at %s", count, r.Offset)
			}
			count++
		}
		next = page.Next
	}
	t.Log("1000 sequential records", time.Since(start))
	if groups := strings.TrimSpace(get("groups")); groups != "[]" && groups != "null" {
		t.Fatal(groups)
	}
	t.Log(sh(t, "stats", "--no-stream", "--format", "{{.MemUsage}} {{.CPUPerc}}", "rihtim-explorer-kafka-"+s.ID))
	sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 ./kafka-consumer-groups.sh --bootstrap-server localhost:29092 --group lag-test --topic sample --reset-offsets --to-offset 750 --execute`)
	if b := get("lag?group=lag-test"); !strings.Contains(b, `"Lag":"250"`) {
		t.Fatal(b)
	}
	if raw := os.Getenv("RIHTIM_KAFKA_SOAK"); raw != "" && brokers == 1 {
		d, e := time.ParseDuration(raw)
		if e != nil || d < time.Second {
			t.Fatal("invalid soak duration")
		}
		compareKafkaTools(t, name, "rihtim-explorer-kafka-"+s.ID, path+"first", root, d)
	}
	if brokers == 1 {
		stats := "stats?topic=sample&cluster=" + url.QueryEscape(meta.Cluster) + "&id=" + url.QueryEscape(topicID) + "&view="
		for _, view := range []string{"time&ms=0", "end", "disk", "config", "acl"} {
			get(stats + view)
		}
		if b := get("health"); !strings.Contains(b, `"Status":"OK"`) {
			t.Fatal(b)
		}
		get("members?group=lag-test")
		if os.Getenv("RIHTIM_KAFKA_EXTENDED") == "1" {
			testKafkaChanges(t, m, name, id, meta.Cluster)
		}
	}
	if brokers == 1 && os.Getenv("RIHTIM_KAFKA_LOAD") == "1" {
		sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 ./kafka-topics.sh --bootstrap-server localhost:29092 --create --topic wide --partitions 100 --replication-factor 1
 seq 1001 1000000 | ./kafka-console-producer.sh --bootstrap-server localhost:29092 --topic sample`)
		var current struct {
			Topics []struct {
				Name       string
				Partitions []json.RawMessage
			}
		}
		if err := json.Unmarshal([]byte(get("cluster")), &current); err != nil {
			t.Fatal(err)
		}
		wide := 0
		for _, topic := range current.Topics {
			if topic.Name == "wide" {
				wide = len(topic.Partitions)
			}
		}
		if wide != 100 {
			t.Fatalf("partitions: %d", wide)
		}
		var last struct {
			End     string
			Records []struct {
				Offset string
				Value  []byte
			}
		}
		if err := json.Unmarshal([]byte(get(path+"last")), &last); err != nil {
			t.Fatal(err)
		}
		if last.End != "1000000" || len(last.Records) != 50 {
			t.Fatalf("expected final 50 records, got %d ending at %s", len(last.Records), last.End)
		}
		for i, r := range last.Records {
			if r.Offset != fmt.Sprint(999950+i) || string(r.Value) != fmt.Sprint(999951+i) {
				t.Fatalf("invalid record %d", i)
			}
		}
		t.Log("verified 100 partitions and final 50 of 1,000,000 records")
	}
	if brokers > 1 {
		if leader < 1 || leader > brokers {
			t.Fatal("missing leader")
		}
		checkOfflineBroker(t, root, get, meta.Cluster, ids)
		sh(t, "restart", "-t", "15", ids[leader-1])
		deadline := time.Now().Add(50 * time.Second)
		for {
			u, _ := root.Parse(path + "999")
			res, e := client.Get(u.String())
			if e == nil {
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode == 200 && strings.Contains(string(b), `"Offset":"999"`) && strings.Contains(string(b), `"Value":"MTAwMA=="`) {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("leader restart recovery failed")
			}
			time.Sleep(time.Second)
		}
		m.Close(s.ID)
		return
	}
	sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 ./kafka-topics.sh --bootstrap-server localhost:29092 --delete --topic sample
 ./kafka-topics.sh --bootstrap-server localhost:29092 --create --topic sample --partitions 1 --replication-factor 1`)
	u, _ := root.Parse(path + "first")
	resp, err := client.Get(u.String())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 502 || !strings.Contains(string(b), "changed") {
		t.Fatalf("stale cursor: %s", b)
	}
	m.Close(s.ID)
}
