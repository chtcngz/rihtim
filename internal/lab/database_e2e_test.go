package lab

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

// Each fixture is isolated from host ports and uses two independent Docker volumes.
func TestDatabaseRoundTrip(t *testing.T) {
	cases := []struct {
		name, image, mount, ready, seed, read string
		env                                   []string
	}{
		{"postgres", "postgres:17-alpine", "/var/lib/postgresql/data", "pg_isready -U postgres -h 127.0.0.1",
			`psql -v ON_ERROR_STOP=1 -U postgres -c "CREATE TABLE proof (id integer PRIMARY KEY, val text); INSERT INTO proof VALUES (1,'rihtim-value'); CHECKPOINT;"`,
			`psql -At -U postgres -c "SELECT val FROM proof ORDER BY id"`, []string{"POSTGRES_HOST_AUTH_METHOD=trust"}},
		{"redis", "redis:7-alpine", "/data", "redis-cli ping | grep PONG", "redis-cli set proof rihtim-value && redis-cli save", "redis-cli get proof", nil},
		{"kafka", "apache/kafka:3.9.1", "/var/lib/kafka/data",
			"/opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --list",
			"/opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --create --topic proof --partitions 1 --replication-factor 1 && echo rihtim-value | /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server localhost:9092 --topic proof",
			"/opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server localhost:9092 --from-beginning --topic proof --max-messages 1 --timeout-ms 15000",
			[]string{"KAFKA_NODE_ID=1", "KAFKA_PROCESS_ROLES=broker,controller", "KAFKA_LISTENERS=PLAINTEXT://:9092,CONTROLLER://:9093", "KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://localhost:9092", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1", "KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS=0", "KAFKA_LOG_DIRS=/var/lib/kafka/data", "CLUSTER_ID=MkU3OEVBNTcwNTJENDM2Qk"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
			defer cancel()
			d := engine{run.DockerEnv()}
			if _, e := d.query(ctx, "image", "inspect", tc.image); e != nil {
				t.Skip("Docker or cached fixture unavailable")
			}
			if _, e := d.helper(ctx); e != nil {
				t.Skip("archive helper unavailable")
			}
			project := fmt.Sprintf("rihtim-lab-%d", time.Now().UnixNano())
			root := t.TempDir()
			file := filepath.Join(root, "rihtim.yaml")
			if err := os.WriteFile(file, []byte("project: "+project+"\nservices:\n  demo:\n    image: "+tc.image+"\nvolumes:\n  data: {}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			c, err := config.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			cleanup := func(args ...string) {
				t.Cleanup(func() {
					clean, stop := context.WithTimeout(context.Background(), 20*time.Second)
					defer stop()
					if _, e := d.query(clean, args...); e != nil {
						t.Error(e)
					}
				})
			}
			query := func(args ...string) string {
				t.Helper()
				out, e := d.query(ctx, args...)
				if e != nil {
					t.Fatal(args[0], e)
				}
				return out
			}
			vol := project + "_data"
			query("volume", "create", "--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.volume=data", vol)
			cleanup("volume", "rm", vol)
			start := func(volume, proj string) string {
				t.Helper()
				args := []string{"run", "-d", "--network=none", "--hostname=localhost", "--label", "com.docker.compose.service=demo", "--label", "com.docker.compose.project=" + proj, "--label", "com.docker.compose.project.working_dir=" + root, "-v", volume + ":" + tc.mount}
				for _, pair := range tc.env {
					args = append(args, "-e", pair)
				}
				id := query(append(args, tc.image)...)
				cleanup("rm", "-fv", id)
				until := time.Now().Add(time.Minute)
				for time.Now().Before(until) {
					if _, e := d.query(ctx, "exec", id, "sh", "-ec", tc.ready); e == nil {
						return id
					}
					if query("inspect", "--format", "{{.State.Status}}", id) != "running" {
						break
					}
					time.Sleep(time.Second)
				}
				logs := query("logs", "--tail", "12", id)
				t.Fatal("not ready", logs)
				return ""
			}
			id := start(vol, project)
			query("exec", id, "sh", "-ec", tc.seed)
			if got := query("exec", id, "sh", "-ec", tc.read); strings.TrimSpace(got) != "rihtim-value" {
				t.Fatal("bad seed", got)
			}
			store := ArchiveStore{t.TempDir()}
			if tc.name != "kafka" {
				online, e := store.Live(ctx, c, "demo", tc.name, func() error { return nil })
				if e != nil || online.Bytes == 0 {
					t.Fatal(online, e)
				}
				if query("inspect", "--format", "{{.State.Running}}", id) != "true" {
					t.Fatal("online export stopped the database")
				}
				if tc.name == "postgres" {
					query("exec", id, "createdb", "-U", "postgres", "recovered")
					query("cp", online.File, id+":/tmp/proof.dump")
					query("exec", id, "pg_restore", "--exit-on-error", "-U", "postgres", "-d", "recovered", "/tmp/proof.dump")
					if got := query("exec", id, "psql", "-At", "-U", "postgres", "-d", "recovered", "-c", "SELECT val FROM proof"); got != "rihtim-value" {
						t.Fatal(got)
					}
				} else {
					fresh := query("create", "--network=none", tc.image)
					cleanup("rm", "-fv", fresh)
					query("cp", online.File, fresh+":/data/dump.rdb")
					query("start", fresh)
					until := time.Now().Add(15 * time.Second)
					for {
						got, err := d.query(ctx, "exec", fresh, "redis-cli", "get", "proof")
						if err == nil && got == "rihtim-value" {
							break
						}
						if time.Now().After(until) {
							t.Fatal("incorrect RDB", got, err)
						}
						time.Sleep(200 * time.Millisecond)
					}
				}
			}
			query("stop", "-t", "40", id)
			m, e := store.Capture(ctx, c, true, func() error { return nil })
			if e != nil {
				t.Fatal(e)
			}
			dest, e := store.Fork(ctx, root, project, m.ID, func() error { return nil })
			if e != nil {
				t.Fatal(e)
			}
			restored, e := config.Load(dest)
			if e != nil || restored.Project == project {
				t.Fatal("wrong project", e)
			}
			clone := restored.Project + "_data"
			cleanup("volume", "rm", clone)
			other := start(clone, restored.Project)
			if got := query("exec", other, "sh", "-ec", tc.read); strings.TrimSpace(got) != "rihtim-value" {
				t.Fatal("incorrect restored data", got)
			}
		})
	}
}
