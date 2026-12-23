//go:build windows && production && redisui

package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	winopts "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/stack"
)

// Bound separately from App, so the page can report but not change anything.
type RedisSoak struct {
	start  time.Time
	redis  func(...string) string
	execs  func() int
	file   *os.File
	csv    *csv.Writer
	points []soakPoint
	err    error
}

type soakPoint struct {
	Label                                               string
	Minutes, GoHeap, GoPrivate, WebPrivate, JSHeap, CPU float64
	Goroutines, Handles, Processes, Nodes, Cycles       int
	Clients, Execs, Threads                             int
	RedisMemory                                         float64
}

const mib = 1 << 20

// Checkpoint runs with the view closed, always in the same idle state.
func (s *RedisSoak) Checkpoint(label string, cycles, nodes int, jsHeap float64) {
	p := soakPoint{Label: label, Minutes: time.Since(s.start).Minutes(), Cycles: cycles, Nodes: nodes, JSHeap: jsHeap / mib}
	goruntime.GC()
	goruntime.GC()
	var m goruntime.MemStats
	goruntime.ReadMemStats(&m)
	p.GoHeap, p.Goroutines = float64(m.HeapAlloc)/mib, goruntime.NumGoroutine()
	var visit func(*process.Process, bool)
	visit = func(pr *process.Process, self bool) {
		p.Processes++
		if m, err := pr.MemoryInfo(); err == nil {
			if self {
				p.GoPrivate += float64(m.VMS) / mib // private commit on Windows
			} else {
				p.WebPrivate += float64(m.VMS) / mib
			}
		}
		if t, err := pr.Times(); err == nil {
			p.CPU += t.User + t.System
		}
		if self {
			if n, err := pr.NumFDs(); err == nil {
				p.Handles = int(n)
			}
			if n, err := pr.NumThreads(); err == nil {
				p.Threads = int(n)
			}
		}
		children, _ := pr.Children()
		for _, c := range children {
			// docker CLI calls of the test itself are not part of the app.
			if name, _ := c.Name(); strings.HasPrefix(strings.ToLower(name), "msedgewebview2") {
				visit(c, false)
			}
		}
	}
	if self, err := process.NewProcess(int32(os.Getpid())); err == nil {
		visit(self, true)
	}
	for _, line := range strings.Split(s.redis("INFO"), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), ":")
		n, _ := strconv.ParseFloat(v, 64)
		switch k {
		case "connected_clients":
			p.Clients = int(n)
		case "used_memory":
			p.RedisMemory = n / mib
		}
	}
	p.Execs = s.execs()
	s.points = append(s.points, p)
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	row := []string{label, f(p.Minutes), strconv.Itoa(p.Cycles), f(p.GoHeap), f(p.GoPrivate), f(p.WebPrivate), f(p.JSHeap), f(p.CPU), strconv.Itoa(p.Goroutines), strconv.Itoa(p.Handles), strconv.Itoa(p.Processes), strconv.Itoa(p.Nodes), strconv.Itoa(p.Clients), strconv.Itoa(p.Execs), f(p.RedisMemory), strconv.Itoa(p.Threads)}
	if err := s.csv.Write(row); err != nil && s.err == nil {
		s.err = err
	}
	s.csv.Flush()
}

// slope is the least squares growth per hour.
func slope(points []soakPoint, value func(soakPoint) float64) float64 {
	var sx, sy, sxx, sxy float64
	n := float64(len(points))
	for _, p := range points {
		x, y := p.Minutes/60, value(p)
		sx, sy, sxx, sxy = sx+x, sy+y, sxx+x*x, sxy+x*y
	}
	if d := n*sxx - sx*sx; d != 0 {
		return (n*sxy - sx*sy) / d
	}
	return 0
}

// TestRedisSoak opens, scans, reads, subscribes and closes in a loop, over both
// Docker and a direct connection. RIHTIM_REDIS_SOAK is its duration (20m) and
// RIHTIM_REDIS_SOAK_CSV an optional file for the samples.
func TestRedisSoak(t *testing.T) {
	length, err := time.ParseDuration(os.Getenv("RIHTIM_REDIS_SOAK"))
	if err != nil {
		t.Skip("set RIHTIM_REDIS_SOAK=20m to run")
	}
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	root := t.TempDir()
	project := fmt.Sprintf("redissoak%d", time.Now().UnixNano())
	for name, data := range map[string]string{
		"rihtim.yaml":  "project: " + project + "\ncompose:\n  files: [compose.yaml]\n",
		"compose.yaml": "services:\n  cache:\n    image: redis:7-alpine\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cli := func(args ...string) string {
		b, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Errorf("docker %s: %v %s", args[0], err, b)
		}
		return strings.TrimSpace(string(b))
	}
	name := project + "-cache-1"
	defer exec.Command("docker", "rm", "-fv", name).Run()
	id := cli("run", "--pull=never", "-p", "127.0.0.1::6379", "-d", "--name", name, "--label", "com.docker.compose.project="+project, "--label", "com.docker.compose.service=cache", "redis:7-alpine", "redis-server", "--save", "")
	time.Sleep(500 * time.Millisecond)
	cli("exec", id, "redis-cli", "EVAL", `for i=1,2000 do
redis.call('SET','text:'..i,string.rep('v',1000)) redis.call('HSET','hash:'..i,'a',i,'b',string.rep('w',200))
redis.call('RPUSH','list:'..i,i,i+1) redis.call('ZADD','zset:'..i,i,'m') end return 1`, "0")
	// One steady connection publishes five messages a second.
	cli("exec", "-d", id, "sh", "-c", `while :; do echo "PUBLISH test 0123456789012345678901234567890123456789"; sleep 0.2; done | redis-cli >/dev/null`)
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{contexts: docker.DefaultManager(), stack: s}
	out := os.Getenv("RIHTIM_REDIS_SOAK_CSV")
	if out == "" {
		out = filepath.Join(root, "soak.csv")
	}
	file, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	soak := &RedisSoak{start: time.Now(), file: file, csv: csv.NewWriter(file)}
	soak.redis = func(args ...string) string { return cli(append([]string{"exec", id, "redis-cli"}, args...)...) }
	// Subscriptions left behind in the container, not the publisher's shell.
	soak.execs = func() int { return strings.Count(cli("top", id), "SUBSCRIBE") }
	soak.csv.Write(strings.Split("label,minutes,cycles,go_heap,go_private,web_private,js_heap,cpu_s,goroutines,handles,processes,nodes,redis_clients,subscribers,redis_mib,threads", ","))

	cfg, _ := json.Marshal(map[string]any{"root": root, "id": id, "address": cli("port", id, "6379/tcp"), "ms": length.Milliseconds(), "every": min(max(length/20, 7*time.Second), time.Minute).Milliseconds()})
	html := `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="/redis.css"></head><body>
<script src="/redis.js"></script><script src="/redis-tools.js"></script><script>
const state={workspace:` + string(cfg) + `}, cfg=state.workspace;
const __=(s,...a)=>s.replace(/\{(\d)\}/g,(_,n)=>a[n]),esc=s=>String(s).replaceAll("<","&lt;");
const api=()=>window.go.main.App;
const on=(name,fn)=>window.runtime.EventsOn(name,fn);
const get=s=>document.querySelector(s), sleep=ms=>new Promise(r=>setTimeout(r,ms));
let step="";
const wait=async(what,f)=>{step=what;for(let n=0;n<250;n++){if(f())return;await sleep(40);}throw Error("timeout: "+what);};
let cycles=0;
async function cycle(){
  const direct=cycles%2===1;
  await openRedisView(direct?"":cfg.id,direct?"":"cache",direct?{mode:"standalone",address:cfg.address}:null);
  await wait("keys",()=>get(".rv-keys button"));
  const list=[...document.querySelectorAll(".rv-keys button")];
  for(let n=0;n<4;n++){
    list[(cycles*7+n*11)%list.length].click();
    await wait("value",()=>!redisView.loading&&redisView.page?.ticket);
    redisView.page.ticket="";
  }
  const tool=["stats","memory","slow","console"][cycles%4];
  get('[data-tool="'+tool+'"]').click();
  if(tool==="console")get(".rv-extra form").requestSubmit();
  await wait(tool,()=>get(".rv-report")?.childElementCount);
  get(".rv-extra").close();
  await wait("tool closed",()=>!get(".rv-extra"));
  get('[data-tool="sub"]').click();
  get('.rv-extra [name="channel"]').value="test";
  get(".rv-extra form").requestSubmit();
  await wait("messages",()=>document.querySelectorAll(".rv-extra .rv-report pre").length>=3);
  // Leave by each of the ways a user can: stop, close the tool, close all.
  if(cycles%3===0)get(".rv-extra [data-stop]").click();
  if(cycles%3!==2)get(".rv-extra").close();
  closeRedisView();
  document.querySelectorAll(".rv-extra").forEach(e=>e.remove());
  cycles++;
}
async function checkpoint(label){
  await sleep(4000);
  await window.go.main.RedisSoak.Checkpoint(label,cycles,document.querySelectorAll("*").length,performance.memory?.usedJSHeapSize||0);
}
async function check(){
  // Samples without any load show what measuring itself costs.
  for(let n=0;n<8;n++)await checkpoint("control");
  const start=performance.now();
  let next=start+cfg.every;
  while(performance.now()-start<cfg.ms){
    await cycle();
    if(performance.now()>=next){await checkpoint("load");next+=cfg.every;}
  }
  await checkpoint("end");
  await openRedisView(cfg.id,"cache");
  await wait("keys",()=>get(".rv-keys button"));
  await checkpoint("open");
  await sleep(30000);
  await checkpoint("open-idle-30s");
  closeRedisView();
  await checkpoint("closed");
  await sleep(30000);
  await checkpoint("closed-idle-30s");
  return "ok";
}
</script></body></html>`
	files := fstest.MapFS{"index.html": {Data: []byte(html)}}
	for _, name := range []string{"redis.js", "redis-tools.js", "redis.css"} {
		b, e := assets.ReadFile("frontend/" + name)
		if e != nil {
			t.Fatal(e)
		}
		files[name] = &fstest.MapFile{Data: b}
	}
	result := make(chan string, 1)
	err = wails.Run(&options.App{Title: "Redis soak test", StartHidden: true, Width: 1080, Height: 720,
		Windows:     &winopts.Options{WebviewUserDataPath: filepath.Join(root, "webview")},
		AssetServer: &assetserver.Options{Assets: files}, Bind: []any{a, soak},
		OnStartup: func(ctx context.Context) {
			a.ctx = ctx
			runtime.EventsOnce(ctx, "redis-test", func(data ...interface{}) { result <- fmt.Sprint(data[0]); runtime.Quit(ctx) })
			go func() {
				select {
				case <-time.After(length + 3*time.Minute):
					runtime.Quit(ctx)
				case <-ctx.Done():
				}
			}()
		},
		OnDomReady: func(ctx context.Context) {
			runtime.WindowExecJS(ctx, `check().then(r=>window.runtime.EventsEmit("redis-test",r)).catch(e=>window.runtime.EventsEmit("redis-test","cycle "+cycles+" at "+step+": "+String(e.stack||e)+" "+document.body.innerText.slice(0,300)))`)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-result:
		if r != "ok" {
			t.Error(r)
		}
	default:
		t.Error("WebView timed out")
	}
	if soak.err != nil {
		t.Error(soak.err)
	}
	// Caches fill during the first quarter. Memory is reported, not judged:
	// counts must not grow at all.
	var load []soakPoint
	for _, p := range soak.points {
		if p.Label == "load" || p.Label == "end" {
			load = append(load, p)
		}
	}
	if len(load) < 8 {
		t.Fatal("too few samples under load:", len(load))
	}
	steady := load[len(load)/4:]
	first, last := steady[0], steady[len(steady)-1]
	t.Logf("%d cycles in %.1f min, %.1f%% of one core", last.Cycles, last.Minutes, (last.CPU-first.CPU)/((last.Minutes-first.Minutes)*60)*100)
	for _, m := range []struct {
		name  string
		value func(soakPoint) float64
	}{
		{"Go heap", func(p soakPoint) float64 { return p.GoHeap }}, {"Go private", func(p soakPoint) float64 { return p.GoPrivate }},
		{"WebView2 private", func(p soakPoint) float64 { return p.WebPrivate }}, {"JS heap", func(p soakPoint) float64 { return p.JSHeap }},
		{"Redis memory", func(p soakPoint) float64 { return p.RedisMemory }},
	} {
		t.Logf("%-17s %7.1f -> %7.1f MiB, %+.1f MiB/h", m.name, m.value(first), m.value(last), slope(steady, m.value))
	}
	for _, m := range []struct {
		name        string
		first, last int
		slack       int
	}{
		{"goroutines", first.Goroutines, last.Goroutines, 3}, {"handles", first.Handles, last.Handles, 25}, {"threads", first.Threads, last.Threads, 5}, {"processes", first.Processes, last.Processes, 0},
		{"DOM nodes", first.Nodes, last.Nodes, 0}, {"Redis clients", first.Clients, last.Clients, 0}, {"subscribers", 0, last.Execs, 0},
	} {
		t.Logf("%-17s %d -> %d", m.name, m.first, m.last)
		if m.last > m.first+m.slack {
			t.Errorf("%s grew from %d to %d", m.name, m.first, m.last)
		}
	}
}
