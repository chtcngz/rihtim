//go:build e2e

package explorer_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// Use the same broker, topic list and polling frequency. Stats are container
// samples, not desktop totals or peak RSS.
func compareKafkaTools(t *testing.T, network, agent, records string, root *url.URL, duration time.Duration) {
	t.Helper()
	config := "akhq:\n  connections:\n    lab:\n      properties:\n        bootstrap.servers: " + network + "-1:29092"
	id := sh(t, "run", "-d", "--network", network, "-p", "127.0.0.1::8080", "-e", "AKHQ_CONFIGURATION="+config, "tchiotludo/akhq:0.29.2")
	t.Cleanup(func() { sh(t, "rm", "-fv", id) })
	base := "http://" + sh(t, "port", id, "8080/tcp") + "/api/lab/topic/"
	akhq := base + "name"
	native, _ := root.Parse("cluster")
	page, _ := root.Parse(records)
	reads := map[string]string{"agent": page.String(), "akhq": base + "sample/data?sort=OLDEST&partition=0"}
	spent := map[string][]time.Duration{}
	client := http.Client{Timeout: 10 * time.Second}
	check := func(address string) error {
		resp, e := client.Get(address)
		if e != nil {
			return e
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		if e != nil {
			return e
		}
		if resp.StatusCode != 200 || !strings.Contains(string(b), "sample") {
			return fmt.Errorf("unexpected topic response %d: %.120s", resp.StatusCode, b)
		}
		return nil
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		err := check(akhq)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
	}
	stats := func() {
		t.Log(sh(t, "stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}} {{.CPUPerc}}", agent, id))
	}
	stats()
	start := time.Now()
	next := start.Add(duration / 5)
	count := 0
	for time.Since(start) < duration {
		for _, address := range []string{native.String(), akhq} {
			if err := check(address); err != nil {
				t.Fatal(err)
			}
		}
		for tool, address := range reads {
			start := time.Now()
			resp, err := client.Get(address)
			if err != nil {
				t.Fatal(tool, err)
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 200 || !strings.Contains(string(b), map[string]string{"agent": `"Offset":"49"`, "akhq": `"offset":49`}[tool]) {
				t.Fatalf("%s: %d %.300s %v", tool, resp.StatusCode, b, err)
			}
			spent[tool] = append(spent[tool], time.Since(start))
		}
		count++
		if time.Now().After(next) {
			stats()
			next = next.Add(duration / 5)
		}
		time.Sleep(250 * time.Millisecond)
	}
	stats()
	for tool, all := range spent {
		slices.Sort(all)
		t.Logf("%s: 50-record page median %v, p95 %v", tool, all[len(all)/2], all[len(all)*95/100])
	}
	t.Logf("%d successful topic polls per tool in %v", count, time.Since(start))
}
