//go:build e2e

// End to end, against a Docker engine: go test -tags e2e ./internal/plugins -run E2ERedis -v
// It pulls redis/redisinsight and redis, runs two small workspaces with a Redis each and
// RedisInsight, and removes everything it made.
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

	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/run"
)

// A workspace with a Redis, published to the machine on hostPort, with a password or none.
func redisWorkspace(t *testing.T, project, service, password string, hostPort int) string {
	dir := t.TempDir()
	cmd := `["redis-server", "--save", ""]`
	if password != "" {
		cmd = fmt.Sprintf(`["redis-server", "--save", "", "--requirepass", %q]`, password)
	}
	compose := fmt.Sprintf(`name: %s
services:
  %s:
    image: redis:7-alpine
    command: %s
    ports: ["%d:6379"]
`, project, service, cmd, hostPort)
	must(t, os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(compose), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "rihtim.yaml"), []byte("project: "+project+"\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\n"), 0o644))
	return dir
}

// databases asks RedisInsight which databases it has, waiting for it to answer with want of them.
func databases(t *testing.T, port int, want int) []string {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var ids []string
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://localhost:%d/api/databases", port))
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				var list []struct{ ID string }
				must(t, json.Unmarshal(body, &list))
				ids = ids[:0]
				for _, d := range list {
					ids = append(ids, d.ID)
				}
				sort.Strings(ids)
				if len(ids) == want {
					return ids
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("RedisInsight did not list %d databases: %v", want, ids)
	return nil
}

// connects: RedisInsight reached the database (with its password) and read its keys.
func connects(t *testing.T, port int, id, key string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://localhost:%d/api/databases/%s/connect", port, id))
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			last = fmt.Sprintf("connect %d %s", resp.StatusCode, body)
			if resp.StatusCode == 200 {
				req, _ := http.NewRequest("POST", fmt.Sprintf("http://localhost:%d/api/databases/%s/keys?encoding=utf8", port, id),
					strings.NewReader(`{"cursor":"0","count":100,"match":"*"}`))
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if err == nil {
					body, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					last = fmt.Sprintf("keys %d %s", resp.StatusCode, body)
					if resp.StatusCode < 300 && strings.Contains(string(body), key) {
						return
					}
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("RedisInsight did not read %s from %s: %s", key, id, last)
}

func TestE2ERedis(t *testing.T) {
	ctx := context.Background()
	w := io.Writer(os.Stdout)
	one := redisWorkspace(t, "e2e-r-one", "redis", "s3cret", 16379)
	two := redisWorkspace(t, "e2e-r-two", "cache", "", 16380)
	m := plugins.New(t.TempDir())
	t.Cleanup(func() {
		_ = m.Uninstall(ctx, "redisinsight", io.Discard)
		for _, d := range []string{one, two} {
			_, _ = run.Output(ctx, d, "docker", "compose", "down", "-v")
		}
	})
	up(t, ctx, one)
	up(t, ctx, two)
	_, err := run.Output(ctx, one, "docker", "compose", "exec", "-T", "redis", "redis-cli", "-a", "s3cret", "set", "from-one", "1")
	must(t, err)
	_, err = run.Output(ctx, two, "docker", "compose", "exec", "-T", "cache", "redis-cli", "set", "from-two", "2")
	must(t, err)

	// Installed with the first workspace open: its Redis, with the password found in its command.
	ws1 := wsOf(t, one)
	must(t, m.Install(ctx, "redisinsight", ws1, w))
	if got := databases(t, 5540, 1); strings.Join(got, ",") != "rihtim-ws-e2e-r-one" {
		t.Fatalf("databases: %v", got)
	}
	connects(t, 5540, "rihtim-ws-e2e-r-one", "from-one")
	st := m.List(ctx, ws1)[1]
	if st.ID != "redisinsight" || st.State != "running" || st.URL != "http://localhost:5540/rihtim-ws-e2e-r-one/browser" {
		t.Errorf("status: %+v", st)
	}
	if p := m.Pending(ctx, ws1); p != "" {
		t.Errorf("nothing should be pending: %s", p)
	}

	// A server added by hand (the machine's port of the second workspace) stays whatever the workspace.
	must(t, m.SetManual("redisinsight", []plugins.Connection{{Name: "mine", Bootstrap: "localhost:16380"}}))
	must(t, m.Sync(ctx, ws1, w))
	if got := databases(t, 5540, 2); strings.Join(got, ",") != "rihtim-mine,rihtim-ws-e2e-r-one" {
		t.Fatalf("with a manual server: %v", got)
	}
	connects(t, 5540, "rihtim-mine", "from-two")

	// Another workspace opens: the first one's database goes, the second's comes.
	ws2 := wsOf(t, two)
	must(t, m.Sync(ctx, ws2, w))
	if got := databases(t, 5540, 2); strings.Join(got, ",") != "rihtim-mine,rihtim-ws-e2e-r-two" {
		t.Fatalf("after the switch: %v", got)
	}
	connects(t, 5540, "rihtim-ws-e2e-r-two", "from-two")
}
