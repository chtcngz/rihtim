// logsearch measures the search of a whole container log and the jump to a line of it, as the log
// view's filter does them: on a container of its own that logs -lines lines (removed at the end).
//
//	go run ./scripts/perf/logsearch -lines 2000000
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

const name = "rihtim-perf-logsearch"

func main() {
	lines := flag.Int("lines", 2000000, "lines of the log")
	flag.Parse()
	if err := measure(*lines); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func measure(lines int) error {
	remove := func() { _ = exec.Command("docker", "rm", "-f", name).Run() }
	remove()
	defer remove()
	script := fmt.Sprintf(`BEGIN { print "payment.timeout=4711ms"; for (i = 1; i <= %d; i++) printf "2026-12-27T10:00:00.123Z  INFO 1 --- [app] [nio-8080-exec-%%d] c.e.shop.OrderController : order %%d handled in %%d ms, customer=%%d status=OK\n", i %% 200, i, i %% 97, i %% 5000 }`, lines)
	if out, err := exec.Command("docker", "run", "--log-driver", "json-file", "--name", name, "alpine:3.20", "awk", script).Output(); err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	ctx := context.Background()
	searches := []struct {
		what string
		q    docker.LogQuery
	}{
		{"the last 50,000 lines", docker.LogQuery{Text: "payment.timeout", Tail: 50000}},
		{"the last 100,000 lines", docker.LogQuery{Text: "payment.timeout", Tail: 100000}},
		{"the last 200,000 lines", docker.LogQuery{Text: "payment.timeout", Tail: 200000}},
		{"the whole log, one match", docker.LogQuery{Text: "payment.timeout"}},
		{"the whole log, all match", docker.LogQuery{Text: "order"}},
		{"the whole log, a regex", docker.LogQuery{Text: `timeout=\d+ms`, Regex: true}},
	}
	first := ""
	for _, s := range searches {
		var got docker.LogMatches
		err := timed(s.what, func() (err error) { got, err = docker.SearchLog(ctx, name, s.q, func(int) {}); return })
		if err != nil {
			return err
		}
		fmt.Printf("    %d lines read, %d given, %d more\n", got.Read, len(got.Lines), got.Omitted)
		if len(got.Lines) > 0 {
			first, _, _ = strings.Cut(got.Lines[0], " ")
		}
	}
	if err := timed("the jump to the first line", func() error { _, err := docker.LogAround(ctx, name, first, 2000, 2000); return err }); err != nil {
		return err
	}
	return timed("the first lines", func() error { _, err := docker.LogAround(ctx, name, "", 0, 2000); return err })
}

// timed prints how long f takes, this process's CPU time and the most memory it held.
func timed(what string, f func() error) error {
	runtime.GC()
	stop, peak := make(chan struct{}), make(chan uint64)
	go func() {
		var most uint64
		for tick := time.NewTicker(20 * time.Millisecond); ; {
			select {
			case <-stop:
				peak <- most
				return
			case <-tick.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				most = max(most, m.HeapInuse)
			}
		}
	}()
	cpu, started := cpuTime(), time.Now()
	err := f()
	took, used := time.Since(started), cpuTime()-cpu
	close(stop)
	fmt.Printf("%-28s %7.2f s   CPU %6.2f s   heap at most %3d MB\n", what, took.Seconds(), used.Seconds(), <-peak>>20)
	return err
}
