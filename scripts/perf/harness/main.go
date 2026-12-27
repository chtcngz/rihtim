// harness drives Rıhtım's Docker back end (internal/docker: the collector the desktop app runs, log
// following, container actions, exec, the local-domain proxy) against the workspace that
// scripts/perf-setup.sh builds, and measures it: latencies, Engine API calls by endpoint,
// connections dialled, goroutines, heap, RSS and CPU, with pprof profiles.
//
// It is test tooling only: it imports the app's packages as they are and changes nothing in them.
// The Engine API is reached through a counting TCP relay (DOCKER_HOST=tcp://127.0.0.1:<port>) that
// forwards every connection to the real engine, so each request the code makes is seen.
//
//	go run ./scripts/perf/harness -out perf-out -scenario all
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/chtcngz/rihtim/internal/docker"
)

var (
	outDir   = flag.String("out", "perf-out", "where results and profiles go")
	scenario = flag.String("scenario", "all", "startup,api,logs,bulk,cancel,proxy,soak or all")
	upstream = flag.String("upstream", "", "the real engine (default: the docker CLI's current context)")
	soakFor  = flag.Duration("soak", 6*time.Minute, "soak duration")
	logsFor  = flag.Duration("logs", 3*time.Minute, "how long the heavy log stays followed")
	label    = "rihtim-perf-test=true"
)

// --- the counting relay ------------------------------------------------------------------------------

type relay struct {
	addr    string
	dials   atomic.Int64
	active  atomic.Int64
	mu      sync.Mutex
	byPath  map[string]int
	total   int
	dialUp  func() (net.Conn, error)
	reqLine *regexp.Regexp
}

var idRe = regexp.MustCompile(`^/(v[0-9.]+/)?(containers|exec|images|volumes|networks)/([^/?]+)`)

func normalize(path string) string {
	p, q, _ := strings.Cut(path, "?")
	p = idRe.ReplaceAllString(p, "/$2/{id}")
	keep := []string{}
	for _, kv := range strings.Split(q, "&") {
		switch {
		case kv == "size=1", kv == "stream=false", kv == "follow=1", strings.HasPrefix(kv, "one-shot"):
			keep = append(keep, kv)
		}
	}
	if len(keep) > 0 {
		p += "?" + strings.Join(keep, "&")
	}
	return p
}

func newRelay(dialUp func() (net.Conn, error)) *relay {
	r := &relay{byPath: map[string]int{}, dialUp: dialUp, reqLine: regexp.MustCompile(`^(GET|POST|DELETE|PUT|HEAD) (\S+) HTTP/1\.[01]$`)}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	r.addr = l.Addr().String()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go r.serve(c)
		}
	}()
	return r
}

func (r *relay) serve(c net.Conn) {
	r.dials.Add(1)
	r.active.Add(1)
	defer r.active.Add(-1)
	up, err := r.dialUp()
	if err != nil {
		c.Close()
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	go func() {
		pr, pw := io.Pipe()
		go func() {
			sc := bufio.NewScanner(pr)
			sc.Buffer(make([]byte, 64<<10), 1<<20)
			for sc.Scan() {
				if m := r.reqLine.FindStringSubmatch(strings.TrimRight(sc.Text(), "\r")); m != nil {
					r.mu.Lock()
					r.byPath[m[1]+" "+normalize(m[2])]++
					r.total++
					r.mu.Unlock()
				}
			}
			_, _ = io.Copy(io.Discard, pr)
		}()
		_, _ = io.Copy(io.MultiWriter(up, pw), c)
		pw.Close()
		done <- struct{}{}
	}()
	<-done
	c.Close()
	up.Close()
	<-done
}

type relayMark struct {
	at     time.Time
	dials  int64
	total  int
	byPath map[string]int
}

func (r *relay) mark() relayMark {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := relayMark{at: time.Now(), dials: r.dials.Load(), total: r.total, byPath: map[string]int{}}
	for k, v := range r.byPath {
		m.byPath[k] = v
	}
	return m
}

func (r *relay) since(m relayMark) map[string]any {
	now := r.mark()
	diff := map[string]int{}
	for k, v := range now.byPath {
		if d := v - m.byPath[k]; d > 0 {
			diff[k] = d
		}
	}
	return map[string]any{"seconds": now.at.Sub(m.at).Seconds(), "requests": now.total - m.total, "dials": now.dials - m.dials, "byEndpoint": diff, "activeConns": r.active.Load()}
}

// --- results -------------------------------------------------------------------------------------------

var (
	results   = map[string]any{}
	resultsMu sync.Mutex
)

func record(k string, v any) {
	resultsMu.Lock()
	results[k] = v
	resultsMu.Unlock()
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Printf("== %s\n%s\n", k, b)
	save()
}

func save() {
	resultsMu.Lock()
	defer resultsMu.Unlock()
	b, _ := json.MarshalIndent(results, "", "  ")
	_ = os.WriteFile(filepath.Join(*outDir, "results.json"), b, 0o644)
}

type dist struct {
	N                  int
	Min, P50, P95, P99 float64
	Max, Mean          float64
	Errors             int `json:",omitempty"`
}

func distOf(ms []float64, errs int) dist {
	if len(ms) == 0 {
		return dist{Errors: errs}
	}
	s := append([]float64(nil), ms...)
	sort.Float64s(s)
	q := func(p float64) float64 { return round(s[min(len(s)-1, int(p*float64(len(s))))]) }
	var sum float64
	for _, v := range s {
		sum += v
	}
	return dist{N: len(s), Min: round(s[0]), P50: q(.5), P95: q(.95), P99: q(.99), Max: round(s[len(s)-1]), Mean: round(sum / float64(len(s))), Errors: errs}
}

func round(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// time n calls of fn, conc at a time.
func timeIt(n, conc int, fn func(i int) error) dist {
	var mu sync.Mutex
	var out []float64
	errs := 0
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			t := time.Now()
			err := fn(i)
			d := ms(time.Since(t))
			mu.Lock()
			if err != nil {
				errs++
			} else {
				out = append(out, d)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return distOf(out, errs)
}

type procSample struct {
	T          float64 `json:"t"`
	Goroutines int     `json:"goroutines"`
	HeapMB     float64 `json:"heapAllocMB"`
	HeapSysMB  float64 `json:"heapSysMB"`
	RSSMB      float64 `json:"rssMB"`
	CPU        float64 `json:"cpuPct"`
	Conns      int64   `json:"engineConns"`
}

var self *process.Process

func sample(t0 time.Time, r *relay) procSample {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s := procSample{T: round(time.Since(t0).Seconds()), Goroutines: runtime.NumGoroutine(), HeapMB: round(float64(m.HeapAlloc) / 1e6), HeapSysMB: round(float64(m.HeapSys) / 1e6), Conns: r.active.Load()}
	if self != nil {
		if mi, err := self.MemoryInfo(); err == nil {
			s.RSSMB = round(float64(mi.RSS) / 1e6)
		}
		if c, err := self.Percent(0); err == nil {
			s.CPU = round(c)
		}
	}
	return s
}

func profile(name string) {
	for _, p := range []string{"goroutine", "heap"} {
		f, err := os.Create(filepath.Join(*outDir, name+"-"+p+".pb.gz"))
		if err != nil {
			continue
		}
		_ = pprof.Lookup(p).WriteTo(f, 0)
		f.Close()
	}
	f, err := os.Create(filepath.Join(*outDir, name+"-goroutine.txt"))
	if err == nil {
		_ = pprof.Lookup("goroutine").WriteTo(f, 1)
		f.Close()
	}
}

func cpuProfile(name string, d time.Duration) {
	f, err := os.Create(filepath.Join(*outDir, name+"-cpu.pb.gz"))
	if err != nil {
		return
	}
	defer f.Close()
	if pprof.StartCPUProfile(f) == nil {
		time.Sleep(d)
		pprof.StopCPUProfile()
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// --- helpers on the engine -----------------------------------------------------------------------------

// truth reads the containers straight from the real engine (docker CLI, not the relay): id -> state.
func truth(realHost string) map[string]string {
	cmd := exec.Command("docker", "ps", "-a", "--no-trunc", "--filter", "label="+label, "--format", "{{.ID}} {{.State}}")
	cmd.Env = append(os.Environ(), "DOCKER_HOST="+realHost)
	out, err := cmd.Output()
	must(err)
	m := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if id, st, ok := strings.Cut(l, " "); ok {
			m[id] = st
		}
	}
	return m
}

func dockerCLI(realHost string, args ...string) error {
	cmd := exec.Command("docker", args...)
	cmd.Env = append(os.Environ(), "DOCKER_HOST="+realHost)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

func perfContainers(ctx context.Context, pred func(docker.Container) bool) []docker.Container {
	all, err := docker.Containers(ctx)
	must(err)
	var out []docker.Container
	for _, c := range all {
		if c.Labels["rihtim-perf-test"] == "true" && pred(c) {
			out = append(out, c)
		}
	}
	return out
}

// --- main ------------------------------------------------------------------------------------------------

func main() {
	flag.Parse()
	must(os.MkdirAll(*outDir, 0o755))
	// Results of earlier runs stay: a run of one scenario replaces only its own.
	if b, err := os.ReadFile(filepath.Join(*outDir, "results.json")); err == nil {
		_ = json.Unmarshal(b, &results)
	}
	self, _ = process.NewProcess(int32(os.Getpid()))
	go func() { _ = http.ListenAndServe("127.0.0.1:6061", nil) }()

	real := *upstream
	if real == "" {
		out, err := exec.Command("docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		must(err)
		real = strings.TrimSpace(string(out))
	}
	up := docker.NewClient(docker.DockerContext{Host: real, Type: inferType(real)})
	r := newRelay(func() (net.Conn, error) { return up.Dial(context.Background()) })
	os.Setenv("DOCKER_HOST", "tcp://"+r.addr)
	// Contexts of its own, not the developer's file.
	mgr := docker.NewContextManager(filepath.Join(*outDir, "contexts.json"))
	docker.SetDefaultManager(mgr)
	fmt.Printf("relay %s -> %s\n", r.addr, real)
	record("env", map[string]any{"goos": runtime.GOOS, "cpus": runtime.NumCPU(), "upstream": real, "start": time.Now().Format(time.RFC3339)})

	run := func(name string, fn func()) {
		if *scenario == "all" || strings.Contains(","+*scenario+",", ","+name+",") {
			fmt.Printf("\n######## %s\n", name)
			fn()
		}
	}
	run("startup", func() { scenarioStartup(mgr, r) })
	run("api", func() { scenarioAPI(r) })
	run("logs", func() { scenarioLogs(r) })
	run("bulk", func() { scenarioBulk(mgr, r, real) })
	run("cancel", func() { scenarioCancel(r, real) })
	run("proxy", func() { scenarioProxy(mgr, r) })
	run("soak", func() { scenarioSoak(mgr, r) })
	run("execlife", func() { scenarioExecLife(r, real) })
	run("capture", func() { scenarioCapture(mgr) })
	fmt.Println("done")
}

func inferType(h string) string {
	switch {
	case strings.HasPrefix(h, "npipe:"):
		return docker.ContextNpipe
	case strings.HasPrefix(h, "unix:"):
		return docker.ContextUnix
	}
	return docker.ContextTCP
}

// --- 1. start and listing ------------------------------------------------------------------------------

func scenarioStartup(mgr *docker.ContextManager, r *relay) {
	t0 := time.Now()
	m0 := r.mark()
	col := docker.NewStatsCollector(mgr, 2500*time.Millisecond)
	ch, unsub := col.Subscribe()
	ctx, cancel := context.WithCancel(context.Background())
	go col.Start(ctx)
	var passes []map[string]any
	var first time.Duration
	var durs []float64
	mk := r.mark()
	var lastAt time.Time
	var gaps []float64
	var jsonMs []float64
	var jsonKB float64
	deadline := time.After(75 * time.Second)
loop:
	for {
		select {
		case snap := <-ch:
			now := time.Now()
			if len(snap.Containers) == 0 {
				continue
			}
			d := now.Sub(snap.Timestamp)
			if first == 0 {
				first = now.Sub(t0)
			}
			durs = append(durs, ms(d))
			if !lastAt.IsZero() {
				gaps = append(gaps, ms(now.Sub(lastAt)))
			}
			lastAt = now
			// What the app does with each: EventsEmit marshals it to JSON for the window.
			tj := time.Now()
			b, _ := json.Marshal(snap)
			jsonMs = append(jsonMs, ms(time.Since(tj)))
			jsonKB = float64(len(b)) / 1024
			p := r.since(mk)
			p["passMs"] = round(ms(d))
			p["containers"] = len(snap.Containers)
			p["stats"] = len(snap.Stats)
			passes = append(passes, p)
			mk = r.mark()
			if len(passes) >= 20 {
				break loop
			}
		case <-deadline:
			break loop
		}
	}
	// Idle (window in the tray): what a pass costs then.
	col.SetIdle(true)
	time.Sleep(1 * time.Second)
	mi := r.mark()
	time.Sleep(31 * time.Second)
	idle := r.since(mi)
	col.SetIdle(false)
	cancel()
	col.Stop()
	unsub()
	all := r.since(m0)
	record("startup", map[string]any{
		"firstSnapshotMs":        round(ms(first)),
		"passDurationMs":         distOf(durs, 0),
		"snapshotIntervalMs":     distOf(gaps, 0),
		"snapshotJSONKB":         round(jsonKB),
		"snapshotMarshalMs":      distOf(jsonMs, 0),
		"firstPass":              passes[0],
		"passes":                 passes,
		"idle31s":                idle,
		"totalDuringActivePhase": all,
	})
}

// --- 2. API latencies ---------------------------------------------------------------------------------

func scenarioAPI(r *relay) {
	ctx := context.Background()
	cl := docker.DefaultManager().ActiveClient()
	running := perfContainers(ctx, func(c docker.Container) bool { return c.State == "running" })
	out := map[string]any{}
	mk := r.mark()
	out["containers (list, size=0)"] = timeIt(60, 1, func(int) error { _, err := docker.Containers(ctx); return err })
	out["containers (list, size=1)"] = timeIt(10, 1, func(int) error { _, err := cl.ContainersAPI(ctx, true); return err })
	out["networks"] = timeIt(60, 1, func(int) error { _, err := docker.Networks(ctx); return err })
	out["objects (images+volumes, /system/df)"] = timeIt(10, 1, func(int) error { _, err := docker.GetObjects(ctx); return err })
	out["info"] = timeIt(30, 1, func(int) error { _, err := docker.GetInfo(ctx); return err })
	out["inspect (container)"] = timeIt(60, 1, func(i int) error {
		_, err := cl.ContainerInspectAPI(ctx, running[i%len(running)].ID)
		return err
	})
	out["stats one container (stream=false)"] = timeIt(20, 1, func(i int) error {
		_, _, err := cl.ContainerStatsAPI(ctx, running[i%len(running)].ID, "")
		return err
	})
	// What the collector does each pass: every running container's stats, 8 at a time.
	out["stats all running, 8 workers (one pass)"] = func() dist {
		var d []float64
		for k := 0; k < 3; k++ {
			t := time.Now()
			_ = timeIt(len(running), 8, func(i int) error { _, _, err := cl.ContainerStatsAPI(ctx, running[i].ID, ""); return err })
			d = append(d, ms(time.Since(t)))
		}
		return distOf(d, 0)
	}()
	out["requests"] = r.since(mk)
	// Concurrent listing, as several views and the collector at once: 16 at a time.
	mk = r.mark()
	out["containers (list) x16 concurrent"] = timeIt(160, 16, func(int) error { _, err := docker.Containers(ctx); return err })
	out["concurrentRequests"] = r.since(mk)
	out["runningPerfContainers"] = len(running)
	record("api", out)
}

// --- 3. streams and backpressure -----------------------------------------------------------------------

type followStats struct {
	batches, lines, notes, skipped atomic.Int64
	maxBatch, maxJSON              atomic.Int64
	marshalNs                      atomic.Int64
}

func follow(ctx context.Context, id, project string, fs *followStats) chan error {
	done := make(chan error, 1)
	go func() {
		done <- docker.FollowLogs(ctx, id, project, 500, func(b docker.LogBatch) {
			fs.batches.Add(1)
			n := 0
			for _, l := range b.Lines {
				if l.Note == "" {
					n++
				} else {
					fs.notes.Add(1)
					fs.skipped.Add(int64(l.Skipped))
				}
			}
			fs.lines.Add(int64(n))
			if int64(len(b.Lines)) > fs.maxBatch.Load() {
				fs.maxBatch.Store(int64(len(b.Lines)))
			}
			// As EventsEmit does.
			t := time.Now()
			j, _ := json.Marshal(map[string]any{"id": "x", "lines": b.Lines, "sources": b.Sources})
			fs.marshalNs.Add(int64(time.Since(t)))
			if int64(len(j)) > fs.maxJSON.Load() {
				fs.maxJSON.Store(int64(len(j)))
			}
		})
	}()
	return done
}

func scenarioLogs(r *relay) {
	t0 := time.Now()
	runtime.GC()
	base := sample(t0, r)
	ctx, cancel := context.WithCancel(context.Background())
	var single, merged followStats
	m0 := r.mark()
	d1 := follow(ctx, "rihtim-perf-noisy-logger1-1", "", &single)
	d2 := follow(ctx, "", "rihtim-perf-noisy", &merged)
	var samples []procSample
	tick := time.NewTicker(10 * time.Second)
	end := time.After(*logsFor)
loop:
	for {
		select {
		case <-tick.C:
			samples = append(samples, sample(t0, r))
		case <-end:
			break loop
		}
	}
	tick.Stop()
	during := sample(t0, r)
	reqs := r.since(m0)
	profile("logs-during")
	cancel()
	<-d1
	<-d2
	time.Sleep(2 * time.Second)
	after := sample(t0, r)
	secs := time.Since(t0).Seconds()
	per := func(fs *followStats) map[string]any {
		b := fs.batches.Load()
		return map[string]any{
			"batches": b, "lines": fs.lines.Load(), "linesPerSec": round(float64(fs.lines.Load()) / secs),
			"notes": fs.notes.Load(), "skippedLines": fs.skipped.Load(), "maxLinesInBatch": fs.maxBatch.Load(),
			"maxBatchJSONKB": round(float64(fs.maxJSON.Load()) / 1024), "avgMarshalMs": round(float64(fs.marshalNs.Load()) / float64(max(b, 1)) / 1e6),
		}
	}
	// Open and close quickly, as a developer clicking through containers' logs.
	m1 := r.mark()
	beforeChurn := sample(t0, r)
	for i := 0; i < 30; i++ {
		c, cc := context.WithCancel(context.Background())
		var fs followStats
		d := follow(c, fmt.Sprintf("rihtim-perf-noisy-logger%d-1", i%6+1), "", &fs)
		time.Sleep(time.Duration(200+rand.IntN(800)) * time.Millisecond)
		cc()
		<-d
	}
	time.Sleep(3 * time.Second)
	afterChurn := sample(t0, r)
	profile("logs-after-churn")
	record("logs", map[string]any{
		"followedForSec": round(logsFor.Seconds()), "single (logger1)": per(&single), "merged (noisy project, 12 containers)": per(&merged),
		"baseline": base, "during": during, "afterClose": after, "samples": samples, "requestsWhileFollowing": reqs,
		"churn30": map[string]any{"before": beforeChurn, "after": afterChurn, "requests": r.since(m1)},
	})
}

// --- 4. bulk and concurrent actions ---------------------------------------------------------------------

func scenarioBulk(mgr *docker.ContextManager, r *relay, real string) {
	ctx := context.Background()
	col := docker.NewStatsCollector(mgr, 2500*time.Millisecond)
	ch, unsub := col.Subscribe()
	defer unsub()
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go col.Start(cctx)
	var latest atomic.Pointer[docker.Snapshot]
	go func() {
		for s := range ch {
			latest.Store(&s)
		}
	}()
	time.Sleep(6 * time.Second)

	targets := perfContainers(ctx, func(c docker.Container) bool {
		return c.State == "running" && (strings.Contains(c.Service, "sleeper") || strings.Contains(c.Service, "worker") || strings.Contains(c.Service, "web"))
	})
	if len(targets) > 20 {
		targets = targets[:20]
	}
	ids := make([]string, len(targets))
	for i, c := range targets {
		ids[i] = c.ID
	}
	// converge waits until the collector's snapshot shows every id in want (or gone, when want ""): how
	// long the window would show a stale state.
	converge := func(want string, gone map[string]bool, limit time.Duration) (float64, []string) {
		t := time.Now()
		for time.Since(t) < limit {
			s := latest.Load()
			if s != nil {
				byID := map[string]string{}
				for _, c := range s.Containers {
					byID[c.ID] = c.State
				}
				var wrong []string
				for _, id := range ids {
					st, ok := byID[id]
					if gone[id] {
						if ok {
							wrong = append(wrong, id[:12]+"=still listed")
						}
						continue
					}
					if !ok || st != want {
						wrong = append(wrong, id[:12]+"="+st)
					}
				}
				if len(wrong) == 0 {
					return round(ms(time.Since(t))), nil
				}
				if time.Since(t) > limit-200*time.Millisecond {
					return -1, wrong
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		return -1, []string{"timeout"}
	}
	act := func(action string) (dist, float64, []string, map[string]any) {
		mk := r.mark()
		d := timeIt(len(ids), len(ids), func(i int) error {
			// As DockerContainerAction does: the action, then TriggerNow.
			c, cc := context.WithTimeout(ctx, 2*time.Minute)
			defer cc()
			err := docker.ContainerAction(c, action, ids[i])
			col.TriggerNow()
			return err
		})
		want := map[string]string{"stop": "exited", "start": "running", "restart": "running"}[action]
		conv, wrong := converge(want, nil, 30*time.Second)
		return d, conv, wrong, r.since(mk)
	}
	out := map[string]any{"targets": len(ids)}
	for _, a := range []string{"stop", "start", "restart"} {
		d, conv, wrong, reqs := act(a)
		tr := truth(real)
		mismatch := 0
		if s := latest.Load(); s != nil {
			for _, c := range s.Containers {
				if st, ok := tr[c.ID]; ok && st != c.State && !strings.Contains(c.Name, "crash") {
					mismatch++
				}
			}
		}
		out[a] = map[string]any{"actionLatencyMs": d, "uiConvergeMs": conv, "stillWrong": wrong, "snapshotVsEngineMismatches": mismatch, "requests": reqs}
	}
	// Restart all while two of them are removed from outside (docker rm -f) mid-flight.
	gone := map[string]bool{ids[0]: true, ids[1]: true}
	var errMu sync.Mutex
	var errs []string
	mk := r.mark()
	start := time.Now()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(150 * time.Millisecond)
		_ = dockerCLI(real, "rm", "-f", ids[0], ids[1])
	}()
	d := timeIt(len(ids), len(ids), func(i int) error {
		c, cc := context.WithTimeout(ctx, 2*time.Minute)
		defer cc()
		err := docker.ContainerAction(c, "restart", ids[i])
		col.TriggerNow()
		if err != nil {
			errMu.Lock()
			errs = append(errs, ids[i][:12]+": "+err.Error())
			errMu.Unlock()
		}
		return err
	})
	wg.Wait()
	conv, wrong := converge("running", gone, 30*time.Second)
	out["restart with 2 removed externally"] = map[string]any{
		"wallMs": round(ms(time.Since(start))), "actionLatencyMs": d, "errors": errs, "uiConvergeMs": conv, "stillWrong": wrong, "requests": r.since(mk),
	}
	// Stop + start in quick succession on the same containers (a double click): the last one wins?
	mk = r.mark()
	live := ids[2:]
	var wg2 sync.WaitGroup
	for _, id := range live {
		wg2.Add(2)
		go func() { defer wg2.Done(); _ = docker.ContainerAction(ctx, "stop", id) }()
		go func() {
			defer wg2.Done()
			time.Sleep(30 * time.Millisecond)
			_ = docker.ContainerAction(ctx, "start", id)
		}()
	}
	wg2.Wait()
	col.TriggerNow()
	time.Sleep(6 * time.Second)
	tr := truth(real)
	mismatch := []string{}
	if s := latest.Load(); s != nil {
		for _, c := range s.Containers {
			if st, ok := tr[c.ID]; ok && st != c.State && !strings.Contains(c.Name, "crash") {
				mismatch = append(mismatch, c.Name+": ui="+c.State+" engine="+st)
			}
		}
	}
	states := map[string]int{}
	for _, id := range live {
		states[tr[id]]++
	}
	out["stop+start race"] = map[string]any{"engineStates": states, "snapshotMismatchAfter6s": mismatch, "requests": r.since(mk)}
	// Bring every stopped test container back.
	for _, id := range live {
		_ = docker.ContainerAction(ctx, "start", id)
	}
	record("bulk", out)
}

// --- 5. cancellation, as a quick switch between views --------------------------------------------------

func scenarioCancel(r *relay, real string) {
	t0 := time.Now()
	ctx := context.Background()
	running := perfContainers(ctx, func(c docker.Container) bool {
		return c.State == "running" && strings.Contains(c.Service, "sleeper")
	})
	execsBefore := countExecProcs(real, running[0].Name)
	base := sample(t0, r)
	mk := r.mark()
	var execOpened, execErr, objCancelled, objDone atomic.Int64
	var waits []float64
	var wmu sync.Mutex
	for i := 0; i < 40; i++ {
		c, cc := context.WithCancel(ctx)
		var wg sync.WaitGroup
		// Logs view.
		var fs followStats
		d := follow(c, fmt.Sprintf("rihtim-perf-noisy-logger%d-1", i%6+1), "", &fs)
		// Terminal view: a shell, closed when the view goes (as the app's terminal does on close).
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := docker.Exec(c, running[0].ID, docker.ExecOptions{Shell: "sh", Cols: 80, Rows: 24, Plain: true})
			if err != nil {
				execErr.Add(1)
				return
			}
			execOpened.Add(1)
			go func() { _, _ = io.Copy(io.Discard, s) }()
			<-c.Done()
			s.Close()
		}()
		// Images view: /system/df, often slow.
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := docker.GetObjects(c)
			if err != nil {
				objCancelled.Add(1)
			} else {
				objDone.Add(1)
			}
		}()
		// Stats/inspect.
		wg.Add(1)
		go func() {
			defer wg.Done()
			cl := docker.DefaultManager().ActiveClient()
			_, _, _ = cl.ContainerStatsAPI(c, running[i%len(running)].ID, "")
			_, _ = docker.Inspect(c, "container", running[i%len(running)].ID)
		}()
		time.Sleep(time.Duration(80+rand.IntN(320)) * time.Millisecond)
		tc := time.Now()
		cc()
		<-d
		wg.Wait()
		wmu.Lock()
		waits = append(waits, ms(time.Since(tc)))
		wmu.Unlock()
	}
	time.Sleep(3 * time.Second)
	after := sample(t0, r)
	time.Sleep(5 * time.Second)
	after2 := sample(t0, r)
	profile("cancel-after")
	record("cancel", map[string]any{
		"rounds": 40, "teardownAfterCancelMs": distOf(waits, 0), "execOpened": execOpened.Load(), "execErrors": execErr.Load(),
		"objectsCancelled": objCancelled.Load(), "objectsCompleted": objDone.Load(),
		"baseline": base, "after3s": after, "after8s": after2,
		"shellProcsInContainerBefore": execsBefore, "shellProcsInContainerAfter": countExecProcs(real, running[0].Name),
		"requests": r.since(mk),
	})
}

func countExecProcs(real, name string) int {
	cmd := exec.Command("docker", "top", name, "-o", "pid,args")
	cmd.Env = append(os.Environ(), "DOCKER_HOST="+real)
	out, err := cmd.Output()
	if err != nil {
		return -1
	}
	n := 0
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && (f[1] == "sh" || f[1] == "/bin/sh") && !strings.Contains(l, "sleep") {
			n++
		}
	}
	return n
}

// --- 6. local-domain proxy ------------------------------------------------------------------------------

func scenarioProxy(mgr *docker.ContextManager, r *relay) {
	col := docker.NewStatsCollector(mgr, 2500*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go col.Start(ctx)
	// The collector's first pass, before which the table is empty.
	t0 := time.Now()
	for len(col.Latest().Containers) == 0 && time.Since(t0) < time.Minute {
		time.Sleep(100 * time.Millisecond)
	}
	firstTable := time.Since(t0)
	table := col.Latest().Domains
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	port := l.Addr().(*net.TCPAddr).Port
	p := docker.NewDomainProxy(func() []docker.Domain { return col.Latest().Domains }, port)
	p.Fresh = func(c context.Context) []docker.Domain {
		snap := col.Latest()
		cs, err := docker.Containers(c)
		if err != nil {
			return snap.Domains
		}
		return docker.DomainTable(cs, snap.HostAddress, snap.Local, snap.DomainsDirect)
	}
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()

	var hosts []string
	for _, d := range table {
		if strings.HasPrefix(d.Host, "web") && strings.Contains(d.Host, "rihtim-perf-s") {
			hosts = append(hosts, d.Host)
		}
	}
	sort.Strings(hosts)
	// Clients that keep their connections (as a browser does), many hosts at once.
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64, MaxConnsPerHost: 0}, Timeout: 30 * time.Second}
	get := func(host string) error {
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
		req.Host = host
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	}
	out := map[string]any{"domains": len(table), "webHosts": len(hosts), "tableReadyAfterMs": round(ms(firstTable))}
	if len(hosts) == 0 {
		record("proxy", out)
		return
	}
	_ = get(hosts[0])
	tw0 := timeWait()
	for _, conc := range []int{1, 16, 64} {
		t := time.Now()
		n := 2000
		d := timeIt(n, conc, func(i int) error { return get(hosts[i%len(hosts)]) })
		out[fmt.Sprintf("conc%d", conc)] = map[string]any{"latencyMs": d, "rps": round(float64(n) / time.Since(t).Seconds()), "timeWaitAfter": timeWait() - tw0}
	}
	// Names no container has: each one makes the proxy read every container again (Fresh).
	mk := r.mark()
	t := time.Now()
	d := timeIt(200, 20, func(i int) error {
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
		req.Host = fmt.Sprintf("nope%d.localhost", i)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return nil
	})
	out["unknownHost x200 (conc 20)"] = map[string]any{"latencyMs": d, "wallMs": round(ms(time.Since(t))), "engineRequests": r.since(mk)}
	record("proxy", out)
}

// timeWait counts this machine's TCP connections in TIME_WAIT: closed ones, not kept.
func timeWait() int {
	out, err := exec.Command("netstat", "-an", "-p", "tcp").Output()
	if err != nil {
		return -1
	}
	return strings.Count(string(out), "TIME_WAIT")
}

// --- 7. soak ----------------------------------------------------------------------------------------------

func scenarioSoak(mgr *docker.ContextManager, r *relay) {
	t0 := time.Now()
	col := docker.NewStatsCollector(mgr, 2500*time.Millisecond)
	ch, unsub := col.Subscribe()
	ctx, cancel := context.WithCancel(context.Background())
	go col.Start(ctx)
	var snaps, bytes atomic.Int64
	var passMs []float64
	var pmu sync.Mutex
	// As forwardSnapshots + EventsEmit: each snapshot to JSON.
	go func() {
		for s := range ch {
			b, _ := json.Marshal(s)
			snaps.Add(1)
			bytes.Add(int64(len(b)))
			pmu.Lock()
			passMs = append(passMs, ms(time.Since(s.Timestamp)))
			pmu.Unlock()
		}
	}()
	time.Sleep(5 * time.Second)
	start := sample(t0, r)
	profile("soak-start")
	mk := r.mark()
	// Active monitoring: a merged project log and a heavy single log open the whole time.
	var f1, f2 followStats
	d1 := follow(ctx, "", "rihtim-perf-noisy", &f1)
	d2 := follow(ctx, "rihtim-perf-noisy-logger2-1", "", &f2)
	var samples []procSample
	half := *soakFor / 2
	go func() {
		time.Sleep(half)
		cpuProfile("soak-mid", 30*time.Second)
	}()
	tick := time.NewTicker(15 * time.Second)
	end := time.After(*soakFor)
loop:
	for {
		select {
		case <-tick.C:
			s := sample(t0, r)
			samples = append(samples, s)
			fmt.Printf("  soak t=%.0fs goroutines=%d heap=%.1fMB rss=%.1fMB cpu=%.1f%% conns=%d\n", s.T, s.Goroutines, s.HeapMB, s.RSSMB, s.CPU, s.Conns)
		case <-end:
			break loop
		}
	}
	tick.Stop()
	endS := sample(t0, r)
	profile("soak-end")
	reqs := r.since(mk)
	cancel()
	col.Stop()
	<-d1
	<-d2
	unsub()
	time.Sleep(3 * time.Second)
	afterStop := sample(t0, r)
	pmu.Lock()
	pd := distOf(passMs, 0)
	pmu.Unlock()
	record("soak", map[string]any{
		"durationSec": round(soakFor.Seconds()), "start": start, "end": endS, "afterStop": afterStop, "samples": samples,
		"snapshots": snaps.Load(), "snapshotMBTotal": round(float64(bytes.Load()) / 1e6), "passDurationMs": pd,
		"logLinesMerged": f1.lines.Load(), "logLinesSingle": f2.lines.Load(), "skippedMerged": f1.skipped.Load(), "skippedSingle": f2.skipped.Load(),
		"requests": reqs,
	})
}

// --- 8. a closed terminal's shell: does it end? ------------------------------------------------------------

func scenarioExecLife(r *relay, real string) {
	ctx := context.Background()
	target := perfContainers(ctx, func(c docker.Container) bool { return c.State == "running" && strings.Contains(c.Service, "sleeper") })[0]
	t0 := time.Now()
	base := sample(t0, r)
	before := countExecProcs(real, target.Name)
	var sessions []*docker.Session
	for i := 0; i < 10; i++ {
		s, err := docker.Exec(ctx, target.ID, docker.ExecOptions{Shell: "sh", Cols: 80, Rows: 24, Plain: true})
		must(err)
		go func() { _, _ = io.Copy(io.Discard, s) }()
		sessions = append(sessions, s)
	}
	time.Sleep(time.Second)
	open := countExecProcs(real, target.Name)
	openS := sample(t0, r)
	// As TerminalClose does.
	for _, s := range sessions {
		s.Close()
	}
	closed := time.Now()
	var life []map[string]any
	for _, at := range []time.Duration{time.Second, 10 * time.Second, 30 * time.Second, 65 * time.Second, 90 * time.Second} {
		time.Sleep(time.Until(closed.Add(at)))
		s := sample(t0, r)
		life = append(life, map[string]any{"afterSec": at.Seconds(), "shells": countExecProcs(real, target.Name), "goroutines": s.Goroutines, "engineConns": s.Conns})
	}
	record("execlife", map[string]any{"container": target.Name, "shellsBefore": before, "shellsOpen": open, "baseline": base, "whileOpen": openS, "afterClose": life})
}

// --- capture: the real data the window gets, for the UI measurement (ui-bench.mjs) -----------------------

func scenarioCapture(mgr *docker.ContextManager) {
	col := docker.NewStatsCollector(mgr, 2500*time.Millisecond)
	ch, unsub := col.Subscribe()
	ctx, cancel := context.WithCancel(context.Background())
	go col.Start(ctx)
	var snap docker.Snapshot
	for s := range ch {
		if len(s.Containers) > 0 && len(s.Stats) > 0 {
			snap = s
			break
		}
	}
	cancel()
	col.Stop()
	unsub()
	objs, err := docker.GetObjects(context.Background())
	must(err)
	nets, err := docker.Networks(context.Background())
	must(err)
	logs, err := docker.Logs(context.Background(), "rihtim-perf-noisy-logger1-1", 3000)
	must(err)
	dump := func(name string, v any) {
		b, _ := json.Marshal(v)
		must(os.WriteFile(filepath.Join(*outDir, name), b, 0o644))
	}
	dump("capture-snapshot.json", snap)
	dump("capture-objects.json", objs)
	dump("capture-networks.json", nets)
	must(os.WriteFile(filepath.Join(*outDir, "capture-logger.txt"), []byte(logs), 0o644))
	record("capture", map[string]any{"containers": len(snap.Containers), "stats": len(snap.Stats), "images": len(objs.Images), "volumes": len(objs.Volumes), "networks": len(nets)})
}
