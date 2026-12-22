//go:build e2e

package explorer_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

type truthHeader struct {
	Key   string
	Value []byte
}
type truthRecord struct {
	Offset     string
	Time       int64
	Key, Value []byte
	Headers    []truthHeader
	JSON       bool
	Tree       []string `json:",omitempty"`
}
type truthGroup struct {
	Rows    [][]string `json:"rows"`
	State   string     `json:"state"`
	Members []string   `json:"members"`
}

// TestE2EScreenShowsWhatKafkaHolds writes records that are easy to show wrong
// and compares the real page with them, and its groups with Kafka's own tool.
// RIHTIM_KAFKA_IMAGE=apache/kafka:4.1.0 adds a group of the new protocol.
func TestE2EScreenShowsWhatKafkaHolds(t *testing.T) {
	edge := os.Getenv("RIHTIM_TEST_BROWSER")
	if edge == "" {
		t.Skip("RIHTIM_TEST_BROWSER is not set")
	}
	m := concernManager(t)
	_, ids, cl := concernBrokers(t, 1)
	admin := kadm.NewClient(cl)
	if _, err := admin.CreateTopic(t.Context(), 3, 1, nil, "truth"); err != nil {
		t.Fatal(err)
	}
	long := `{"n":9007199254740993,"s":"9007199254740993","f":1.50,"o":null}`
	tree := []string{"n: 9007199254740993", `s: "9007199254740993"`, "f: 1.50", "o: null"}
	cases := []truthRecord{
		{Key: nil, Value: nil}, {Key: []byte{}, Value: []byte{}}, {Key: []byte("null"), Value: []byte("null")},
		{Key: []byte("∅ null"), Value: []byte("  spaces\tand\nlines ")}, {Key: []byte{0, 255, '\\'}, Value: []byte{0, 1, 2, 0xfe}},
		{Key: []byte("0012"), Value: []byte("+1,\"quoted\"\r\nsecond")}, {Key: []byte("ğüşİ🚢"), Value: []byte("\ufeffbom")},
		{Key: []byte("json"), Value: []byte(long), JSON: true, Tree: tree}, {Key: []byte("twice"), Value: []byte(`{"a":1,"a":2}`), JSON: true},
		{Key: []byte("headers"), Value: []byte("h"), Headers: []truthHeader{{"h", []byte{200}}, {"h", []byte("again")}, {"", nil}, {"empty", []byte{}}}},
		{Key: []byte(strings.Repeat("k", 81)), Value: []byte(strings.Repeat("v", 401))}, {Key: []byte("html"), Value: []byte("<b>&amp;</b>")},
	}
	want := map[string][]truthRecord{"0": {}, "1": {}, "2": {}}
	base := time.Now().Add(-48 * time.Hour).UnixMilli()
	for i := range 264 {
		p, c := i%2, cases[i/2%len(cases)]
		name := fmt.Sprint(p)
		c.Offset, c.Time = fmt.Sprint(len(want[name])), base+int64(i)*1234
		if c.Headers == nil {
			c.Headers = []truthHeader{}
		}
		r := &kgo.Record{Topic: "truth", Partition: int32(p), Key: c.Key, Value: c.Value, Timestamp: time.UnixMilli(c.Time)}
		for _, h := range c.Headers {
			r.Headers = append(r.Headers, kgo.RecordHeader{Key: h.Key, Value: h.Value})
		}
		produce(t, cl, r)
		want[name] = append(want[name], c)
	}
	var offsets kadm.Offsets
	offsets.AddOffset("truth", 0, 32, -1)
	offsets.AddOffset("truth", 1, 132, -1)
	if err := admin.CommitAllOffsets(t.Context(), "stopped", offsets); err != nil {
		t.Fatal(err)
	}
	bin := "/opt/kafka/bin/"
	groups := []string{"stopped", "reading"}
	args := map[string]string{"reading": ""}
	if strings.Contains(kafkaImage(), ":4") {
		groups = append(groups, "modern")
		args["modern"] = " --consumer-property group.protocol=consumer"
	}
	for group, extra := range args {
		// Reads every partition and never commits.
		sh(t, "exec", "-d", ids[0], "sh", "-c", bin+"kafka-console-consumer.sh --bootstrap-server localhost:29092 --topic truth --group "+group+
			" --consumer-property enable.auto.commit=false --consumer-property client.id="+group+"-client"+extra+" >/dev/null 2>&1")
	}
	truth := map[string]truthGroup{}
	for _, group := range groups {
		deadline := time.Now().Add(40 * time.Second)
		for {
			out, err := exec.Command("docker", "exec", ids[0], bin+"kafka-consumer-groups.sh", "--bootstrap-server", "localhost:29092", "--describe", "--group", group).CombinedOutput()
			g := javaGroup(string(out), group)
			if err == nil && (group == "stopped" && len(g.Rows) == 2 || len(g.Rows) == 3 && len(g.Members) > 0) {
				truth[group] = g
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %v %s", group, err, out)
			}
			time.Sleep(time.Second)
		}
	}
	file := filepath.Join(t.TempDir(), "truth.json")
	b, err := json.Marshal(map[string]any{"records": want, "groups": truth})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s := openAgent(t, m, ids[0], nil)
	b, err = exec.CommandContext(t.Context(), "node", "../../scripts/perf/kafka-browser.mjs", edge, t.TempDir(), s.URL, "truth", file).CombinedOutput()
	t.Logf("%s", b)
	if err != nil {
		t.Fatal(err)
	}
}

// javaGroup reads GROUP TOPIC PARTITION CURRENT-OFFSET LOG-END-OFFSET LAG
// CONSUMER-ID HOST CLIENT-ID; the tool writes "-" for what is not there.
func javaGroup(out, group string) truthGroup {
	g := truthGroup{State: "Empty", Members: []string{}}
	found := map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] != group {
			continue
		}
		row := []string{f[1], f[2], f[3], f[4], f[5]}
		if f[3] == "-" {
			row[2], row[4] = "–", "no commit"
		}
		found[f[2]] = row
		if len(f) > 8 && f[6] != "-" {
			g.State = "Stable"
			g.Members = []string{f[8], "truth [0, 1, 2]"}
		}
	}
	for _, p := range []string{"0", "1", "2"} {
		if row, ok := found[p]; ok {
			g.Rows = append(g.Rows, row)
		}
	}
	return g
}
