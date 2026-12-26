// Command activity is the load test of the Performance screen's reading (internal/perf): how much slower
// a busy PostgreSQL answers while it is read every two seconds, as the open screen does, and how long one
// read takes with few and with many connections. It makes a container of its own and deletes it at the end.
//
//	go run ./scripts/perf/activity
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	rdocker "github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/perf"
)

const name = "rihtim-perf-activity"

func docker(args ...string) string {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		log.Panicf("docker %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

var tpsLine = regexp.MustCompile(`(?m)^tps = ([\d.]+)`)

// bench gives pgbench's transactions a second, small selects: the most a second there can be.
func bench(clients, seconds int) float64 {
	out := docker("exec", name, "pgbench", "-U", "postgres", "-n", "-S", "-c", strconv.Itoa(clients), "-j", "2", "-T", strconv.Itoa(seconds), "postgres")
	tps, err := strconv.ParseFloat(tpsLine.FindStringSubmatch(out)[1], 64)
	if err != nil {
		log.Panic(err)
	}
	return tps
}

func median(v []float64) float64 {
	v = slices.Sorted(slices.Values(v))
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

func main() {
	clients := flag.Int("clients", 8, "pgbench's connections")
	seconds := flag.Int("seconds", 6, "how long each measurement is")
	rounds := flag.Int("rounds", 4, "how often each is measured, by turns")
	every := flag.Duration("every", 2*time.Second, "the pause between two reads")
	image := flag.String("image", "postgres:17-alpine", "")
	flag.Parse()
	docker("run", "-d", "--name", name, "-e", "POSTGRES_PASSWORD=x", *image)
	defer docker("rm", "-fv", name)
	for exec.Command("docker", "exec", name, "pg_isready", "-h", "127.0.0.1").Run() != nil {
		time.Sleep(300 * time.Millisecond)
	}
	docker("exec", name, "pgbench", "-U", "postgres", "-i", "-q", "-s", "10", "postgres")
	cl := rdocker.DefaultManager().ActiveClient()
	if cl == nil {
		log.Panic("no Docker engine")
	}
	login := perf.Login{Container: name, User: "postgres"}
	read := func() (time.Duration, int) {
		start := time.Now()
		a, err := perf.Read(context.Background(), cl.ExecOutputAPI, login)
		if err != nil {
			log.Panic(err)
		}
		return time.Since(start), len(a.Rows)
	}
	times := func(what string) {
		var ms []float64
		rows := 0
		for range 15 {
			took, n := read()
			ms, rows = append(ms, float64(took.Microseconds())/1000), n
		}
		fmt.Printf("one read, %-28s median %.0f ms, slowest %.0f ms, %d connections told\n", what+":", median(ms), slices.Max(ms), rows)
	}
	times("nothing beside it")

	var alone, beside []float64
	bench(*clients, 3) // warm
	for i := range 2 * *rounds {
		// One after the other, and the first of each pair by turns: what drifts hits both.
		if i%4 == 0 || i%4 == 3 {
			alone = append(alone, bench(*clients, *seconds))
			continue
		}
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				read()
				select {
				case <-stop:
					return
				case <-time.After(*every):
				}
			}
		}()
		beside = append(beside, bench(*clients, *seconds))
		close(stop)
		<-done
	}
	a, b := median(alone), median(beside)
	fmt.Printf("transactions a second, alone:     %.0f %.0f\n", a, alone)
	fmt.Printf("while read every %v:             %.0f %.0f (%+.1f%%)\n", *every, b, beside, 100*(b-a)/a)

	busy := exec.Command("docker", "exec", name, "pgbench", "-U", "postgres", "-n", "-c", "90", "-j", "2", "-T", "8", "postgres")
	if err := busy.Start(); err != nil {
		log.Panic(err)
	}
	time.Sleep(2 * time.Second)
	times("90 connections that write")
	if err := busy.Wait(); err != nil {
		log.Panic(err)
	}
}
