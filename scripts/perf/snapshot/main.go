// Command snapshot is the load test of internal/snapshot: how long a snapshot and a restore of a large
// volume take, how much memory they need, and whether the earlier data comes back when the restore is
// killed halfway. It makes a project of its own in Docker and deletes it at the end; it needs about
// three times the volume's size of free disk.
//
//	go run ./scripts/perf/snapshot -gb 15
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/snapshot"
)

const project = "rihtim-perf-snapshot"

// A block of 1 MiB is half random and half text; the numbered files are 16 KiB each.
const fill = `set -e; cd /data; n=$1; small=$2
mkdir -p many; i=0
while [ $i -lt $small ]; do d=many/$((i/1000)); [ -d $d ] || mkdir $d; head -c 16384 /dev/urandom > $d/$i; i=$((i+1)); done
head -c 33554432 /dev/urandom > /tmp/r; yes 'a row of a table, much like the one before it' | head -c 33554432 > /tmp/t
i=0; while [ $i -lt $n ]; do cat /tmp/r /tmp/t; i=$((i+1)); done > one-large-file
i=0; while [ $i -lt $((n/2)) ]; do cat /tmp/t /tmp/r > part-$i; i=$((i+1)); done
echo before > marker; sync`

func docker(ctx context.Context, args ...string) string {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		log.Panicf("docker %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func helper(ctx context.Context, script string, args ...string) string {
	return docker(ctx, append([]string{"run", "--rm", "--network=none", "-v", project + "_data:/data", snapshot.HelperImage, "sh", "-c", script, "sh"}, args...)...)
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Panic(err)
	}
	return v
}

func load(root string) *config.Config { return must(config.Load(root)) }

// kill ends this process at the wanted step, as a crash would.
func kill(at string) snapshot.Progress {
	return func(s snapshot.Step) {
		if s.Phase == at && (at != "unpack" || s.Done > s.Total/2) {
			must(0, must(os.FindProcess(os.Getpid())).Kill())
			select {}
		}
	}
}

func main() {
	gb := flag.Int("gb", 15, "size of the volume")
	child := flag.String("child", "", "internal")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *child != "" {
		root, id, at := flag.Arg(0), flag.Arg(1), *child
		must(must(snapshot.For(root)).Restore(ctx, load(root), id, snapshot.RestoreOptions{Progress: kill(at)}))
		return
	}

	home := must(os.MkdirTemp("", "rihtim-perf-snapshot-"))
	defer os.RemoveAll(home)
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "AppData", "LocalAppData"} {
		os.Setenv(k, home)
	}
	root := filepath.Join(home, "workspace")
	must(0, os.Mkdir(root, 0o755))
	must(0, os.WriteFile(filepath.Join(root, "compose.yaml"), []byte("name: "+project+"\nservices:\n  db:\n    image: "+snapshot.HelperImage+"\n    volumes: [data:/data]\nvolumes:\n  data:\n"), 0o644))
	must(0, os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("project: "+project+"\ncompose:\n  files: [compose.yaml]\n"), 0o644))
	defer func() { docker(context.Background(), "volume", "rm", "-f", project+"_data") }()
	docker(ctx, "volume", "create", "--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.volume=data", project+"_data")

	step := func(name string, f func()) {
		start := time.Now()
		f()
		fmt.Printf("%-46s %7.1f s\n", name, time.Since(start).Seconds())
	}
	phases := func() snapshot.Progress {
		var phase string
		start := time.Now()
		return func(s snapshot.Step) {
			if s.Phase != phase {
				phase = s.Phase
				fmt.Printf("  %6.1f s  %s\n", time.Since(start).Seconds(), phase)
			}
		}
	}
	marker := func(want string) {
		if got := helper(ctx, "cat /data/marker; ls -A /data | wc -l"); !strings.HasPrefix(got, want+"\n") {
			log.Panicf("the marker is %q, want %q", got, want)
		}
	}
	sum := func() string {
		return helper(ctx, `cd /data; find . -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum; find . | wc -l`)
	}

	step("fill the volume", func() { helper(ctx, fill, fmt.Sprint(*gb*1024/96), "20000") })
	fmt.Println("volume:", helper(ctx, "du -sh /data | cut -f1; ls -l /data/one-large-file"))
	store := must(snapshot.For(root))
	var first snapshot.Snapshot
	step("take", func() { first = must(store.Take(ctx, load(root), snapshot.Options{Data: true, Progress: phases()})) })
	was := sum()
	helper(ctx, "echo after > /data/marker; rm -r /data/many; echo x >> /data/one-large-file")
	changed := sum()

	for _, at := range []string{"unpack", "swap"} {
		cmd := exec.CommandContext(ctx, must(os.Executable()), "-child", at, root, first.ID)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || snapshot.Pending(root) == nil {
			log.Panicf("not killed at %s: %v %s", at, err, out)
		}
		step("killed at "+at+": bring the earlier data back", func() { must(store.Recover(ctx, false, nil)) })
		if sum() != changed {
			log.Panic("the earlier data is not as it was")
		}
		for _, s := range must(store.List()) {
			if s.Safety {
				must(0, store.Delete(s.ID))
			}
		}
	}

	step("restore", func() { must(store.Restore(ctx, load(root), first.ID, snapshot.RestoreOptions{Progress: phases()})) })
	marker("before")
	if sum() != was {
		log.Panic("the restored data is not the snapshot's")
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Printf("memory taken from the system: %d MiB\n", m.Sys>>20)
	for _, s := range must(store.List()) {
		fmt.Printf("snapshot: %.1f GB of data, %.1f GB on disk\n", float64(s.Bytes())/1e9, float64(s.Packed)/1e9)
	}
}
