// Command dbbackup is the load test of a running database's backup (internal/snapshot): how much slower
// a busy PostgreSQL answers while it is backed up. It makes a container of its own and deletes it at the
// end.
//
//	go run ./scripts/perf/dbbackup -scale 50
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/snapshot"
)

const name = "rihtim-perf-dbbackup"

func docker(args ...string) string {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		log.Panicf("docker %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Panic(err)
	}
	return v
}

// bench gives pgbench's latency and speed over some seconds.
func bench(seconds int) string {
	var got []string
	for line := range strings.Lines(docker("exec", name, "pgbench", "-U", "postgres", "-n", "-c", "8", "-j", "2", "-T", fmt.Sprint(seconds), "postgres")) {
		if strings.HasPrefix(line, "latency average") || strings.HasPrefix(line, "tps") {
			got = append(got, strings.TrimSpace(line))
		}
	}
	return strings.Join(got, ", ")
}

func main() {
	scale := flag.Int("scale", 50, "pgbench's scale: about 15 MB each")
	seconds := flag.Int("seconds", 10, "how long each measurement is")
	image := flag.String("image", "postgres:17-alpine", "")
	flag.Parse()
	home := must(os.MkdirTemp("", "rihtim-perf-dbbackup-"))
	defer os.RemoveAll(home)
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "AppData", "LocalAppData"} {
		os.Setenv(k, home)
	}
	root := filepath.Join(home, "workspace")
	must(0, os.Mkdir(root, 0o755))
	must(0, os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("project: perf\nservices:\n  db:\n    image: "+*image+"\n"), 0o644))

	docker("run", "-d", "--name", name, "-e", "POSTGRES_PASSWORD=x", *image)
	defer docker("rm", "-fv", name)
	for exec.Command("docker", "exec", name, "pg_isready", "-h", "127.0.0.1").Run() != nil {
		time.Sleep(300 * time.Millisecond)
	}
	docker("exec", name, "pgbench", "-U", "postgres", "-i", "-q", "-s", fmt.Sprint(*scale), "postgres")
	fmt.Println("database:", docker("exec", name, "psql", "-U", "postgres", "-Atc", "SELECT pg_size_pretty(pg_database_size('postgres'))"))

	store, c := must(snapshot.For(root)), must(config.Load(root))
	d := snapshot.Database{Kind: "postgres", Container: name, Name: name, Service: "db", Port: "5432", User: "postgres", Database: "postgres"}
	backup := func(ctx context.Context) (snapshot.Backup, time.Duration, error) {
		start := time.Now()
		b, err := store.BackUp(ctx, c, d, nil)
		return b, time.Since(start), err
	}
	bench(5) // warm
	for range 2 {
		fmt.Println("alone:         ", bench(*seconds))
		// Backed up again and again for as long as the measurement goes on.
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int)
		go func() {
			n := 0
			for ctx.Err() == nil {
				if _, _, err := backup(ctx); err != nil && ctx.Err() == nil {
					log.Panic(err)
				}
				n++
			}
			done <- n
		}()
		fmt.Println("while backed up:", bench(*seconds))
		cancel()
		<-done
	}
	b, took, err := backup(context.Background())
	if err != nil {
		log.Panic(err)
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Printf("one backup, nothing beside it: %.1f s, %d MB; memory of this program: %d MiB\n", took.Seconds(), b.Files[0].Bytes/1e6, m.Sys>>20)
}
