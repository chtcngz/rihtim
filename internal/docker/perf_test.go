package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// recorder is a fake engine that notes every request ("METHOD path?query") and answers with h.
type recorder struct {
	mu   sync.Mutex
	reqs []string
	h    func(w http.ResponseWriter, r *http.Request, body []byte)
}

func (f *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs = append(f.reqs, r.Method+" "+r.URL.RequestURI())
	f.mu.Unlock()
	f.h(w, r, body)
}

func (f *recorder) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.reqs {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

func (f *recorder) find(prefix string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.reqs {
		if strings.HasPrefix(r, prefix) {
			return r
		}
	}
	return ""
}

func TestStatsOneShotCPUFromPreviousSample(t *testing.T) {
	var total atomic.Uint64
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if strings.HasSuffix(r.URL.Path, "/stats") {
			// Each read: 0.5 s more of the container's CPU time in 10 s of the host's, 4 CPUs.
			n := total.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "c1", "name": "/web",
				"cpu_stats": map[string]any{
					"cpu_usage":        map[string]any{"total_usage": n * 500_000_000},
					"system_cpu_usage": n * 10_000_000_000, "online_cpus": 4,
				},
				"memory_stats": map[string]any{"usage": 1000, "limit": 4000},
			})
			return
		}
		http.NotFound(w, r)
	}}
	useEngine(t, f)
	sc := NewStatsCollector(DefaultManager(), time.Hour)
	cl := DefaultManager().ActiveClient()
	running := []Container{{ID: "c1", Name: "web", State: "running"}}
	ctx := context.Background()

	first, read := sc.statsFor(ctx, cl, running)
	if !read || len(first) != 1 || first[0].CPU != 0 {
		t.Fatalf("first sample: %+v read=%v; want CPU 0 (no previous sample)", first, read)
	}
	if r := f.find("GET /containers/c1/stats"); !strings.Contains(r, "one-shot=true") {
		t.Fatalf("stats read %q, want one-shot=true", r)
	}
	// Within the interval a pass reuses the last read.
	again, read := sc.statsFor(ctx, cl, running)
	if read || len(again) != 1 || f.count("GET /containers/c1/stats") != 1 {
		t.Fatalf("reused: %+v read=%v reads=%d", again, read, f.count("GET /containers/c1/stats"))
	}
	if got, _ := sc.statsFor(ctx, cl, []Container{{ID: "c1", State: "exited"}}); len(got) != 0 {
		t.Fatalf("a stopped container keeps its stats: %+v", got)
	}
	// The next read: CPU from the change since the first sample (20% of one CPU).
	second := sc.collectStats(ctx, cl, running)
	if len(second) != 1 || second[0].CPU < 19.99 || second[0].CPU > 20.01 {
		t.Fatalf("second sample: %+v, want CPU 20", second)
	}
	if second[0].MemPercent != 25 {
		t.Fatalf("memory %% = %v", second[0].MemPercent)
	}
}

func TestAPIErrorAndNotModified(t *testing.T) {
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch r.URL.Path {
		case "/containers/gone/stop":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No such container: gone"}`))
		case "/containers/up/start":
			w.WriteHeader(http.StatusNotModified)
		case "/containers/odd/start":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}}
	useEngine(t, f)
	cl := DefaultManager().ActiveClient()
	ctx := context.Background()

	err := cl.ContainerActionAPI(ctx, "stop", "gone")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 404 || err.Error() != "No such container: gone" {
		t.Fatalf("stop of a removed container: %v", err)
	}
	if err := cl.ContainerActionAPI(ctx, "start", "up"); err != nil {
		t.Fatalf("start of a running container (304): %v", err)
	}
	if err := cl.ContainerActionAPI(ctx, "start", "odd"); !errors.As(err, &apiErr) || !strings.Contains(err.Error(), "500") {
		t.Fatalf("500 without a message: %v", err)
	}
	if _, err := cl.DoRaw(ctx, http.MethodGet, "/containers/gone/stop", nil); !errors.As(err, &apiErr) {
		t.Fatalf("DoRaw: %v", err)
	}

	local := NewClient(DockerContext{Type: ContextLocal})
	if cliFallback(local, apiErr) {
		t.Error("the engine answered: the CLI would answer the same")
	}
	if !cliFallback(local, errors.New("dial: pipe not found")) {
		t.Error("the engine was not reached: the CLI is tried")
	}
	if cliFallback(cl, errors.New("dial: refused")) {
		t.Error("a remote context never falls back to the local CLI")
	}
}

func TestSweepHelpersRemovesOnlyStoppedLogSizeHelpers(t *testing.T) {
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.Method == http.MethodGet && r.URL.Path == "/containers/json" {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": "h1", "Labels": map[string]string{HelperLabel: "log-size"}},
				{"Id": "u1", "Labels": map[string]string{"app": "mine"}},
			})
		}
	}}
	useEngine(t, f)
	DefaultManager().ActiveClient().sweepHelpers(context.Background())
	list := f.find("GET /containers/json")
	for _, want := range []string{"rihtim.helper%3Dlog-size", "exited"} {
		if !strings.Contains(list, want) {
			t.Errorf("list %q lacks %q", list, want)
		}
	}
	if f.count("DELETE /containers/h1") != 1 || f.count("DELETE /containers/u1") != 0 {
		t.Fatalf("requests %v", f.reqs)
	}
}

// Docker stopped while the helper was at work: it could not be removed, so the next read does it.
func TestHelperLeftByAStopIsSweptAtTheNextRead(t *testing.T) {
	down := true
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch {
		case r.URL.Path == "/containers/create":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"h1"}`))
		case r.Method == http.MethodDelete && down, strings.HasSuffix(r.URL.Path, "/start"):
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Path == "/containers/json":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"Id": "h1", "Labels": map[string]string{HelperLabel: "log-size"}}})
		}
	}}
	useEngine(t, f)
	c := DefaultManager().ActiveClient()
	for range 2 {
		_, _ = c.LogSizesViaHelper(context.Background(), []string{"/x"})
		down = false
	}
	if n := f.count("GET /containers/json"); n != 2 {
		t.Fatalf("swept %d times: %v", n, f.reqs)
	}
	_, _ = c.LogSizesViaHelper(context.Background(), []string{"/x"})
	if n := f.count("GET /containers/json"); n != 2 {
		t.Fatalf("swept with nothing left behind: %v", f.reqs)
	}
}

func TestEventsDropInspectAndBringPassForward(t *testing.T) {
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.URL.Path == "/events" {
			_, _ = w.Write([]byte(`{"Type":"container","Action":"die","Actor":{"ID":"c1"}}` + "\n" + "not json\n"))
		}
	}}
	useEngine(t, f)
	sc := NewStatsCollector(DefaultManager(), time.Hour)
	sc.inspectCache["c1"] = cachedInspect{at: time.Now()}
	sc.inspectCache["c2"] = cachedInspect{at: time.Now()}
	if opened, _ := sc.streamEvents(context.Background()); !opened {
		t.Fatal("stream not opened")
	}
	if _, ok := sc.inspectCache["c1"]; ok {
		t.Error("c1's inspect stays cached after its event")
	}
	if _, ok := sc.inspectCache["c2"]; !ok {
		t.Error("c2's inspect dropped without an event")
	}
	select {
	case <-sc.eventCh:
	default:
		t.Error("no pass asked for")
	}
	if ev := f.find("GET /events"); !strings.Contains(ev, "health_status") || !strings.Contains(ev, "container") {
		t.Errorf("events filter %q", ev)
	}
}

func TestSessionCloseHangsUpItsProcesses(t *testing.T) {
	var running atomic.Bool
	var created struct {
		Cmd  []string
		User string
	}
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case r.URL.Path == "/exec/e1/json":
			_ = json.NewEncoder(w).Encode(map[string]any{"Running": running.Load()})
		case r.URL.Path == "/containers/box/exec":
			_ = json.Unmarshal(body, &created)
			_, _ = w.Write([]byte(`{"Id":"k1"}`))
		case r.URL.Path == "/exec/k1/start":
			if !strings.Contains(string(body), `"Detach":true`) {
				w.WriteHeader(http.StatusBadRequest)
			}
		}
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	cl := NewClient(DockerContext{Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: ContextTCP})
	e := &engine{host: cl.EffectiveHost(), client: cl.httpClient, raw: cl}
	pipe := func() *Session {
		a, b := net.Pipe()
		t.Cleanup(func() { b.Close() })
		return &Session{e: e, execID: "e1", container: "box", mark: "m4rk", conn: a, r: a}
	}

	// The shell ended by itself: nothing to hang up.
	pipe().CloseWait()
	if f.count("POST /containers/box/exec") != 0 {
		t.Fatalf("hung up an ended shell: %v", f.reqs)
	}
	running.Store(true)
	s := pipe()
	s.CloseWait()
	s.CloseWait() // once
	if f.count("POST /containers/box/exec") != 1 || f.count("POST /exec/k1/start") != 1 {
		t.Fatalf("requests %v", f.reqs)
	}
	if created.User != "0" || len(created.Cmd) != 5 || created.Cmd[4] != "m4rk" || !strings.Contains(created.Cmd[2], "kill -HUP") {
		t.Fatalf("hang-up exec %+v", created)
	}
	if m := sessionMark(); len(m) != 24 || m == sessionMark() {
		t.Fatalf("session marks %q", m)
	}
}

func TestLocalClientIsShared(t *testing.T) {
	a, b := localClient("npipe:////./pipe/x-test"), localClient("npipe:////./pipe/x-test")
	if a != b || a == localClient("npipe:////./pipe/y-test") {
		t.Fatal("one client per engine address")
	}
}

func TestDomainProxyReadsFreshOncePerSecond(t *testing.T) {
	var reads atomic.Int32
	p := NewDomainProxy(func() []Domain { return nil }, 80)
	p.Fresh = func(context.Context) []Domain {
		reads.Add(1)
		time.Sleep(20 * time.Millisecond)
		return nil
	}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			p.ServeHTTP(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("http://typo%d.localhost/", i), nil))
			if w.Code != http.StatusNotFound {
				t.Errorf("unknown host: %d", w.Code)
			}
		}()
	}
	wg.Wait()
	if n := reads.Load(); n != 1 {
		t.Fatalf("Fresh read %d times for 40 unknown hosts, want 1", n)
	}
}

func TestFollowedLogsListOnlyTheirContainers(t *testing.T) {
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.URL.Path == "/containers/json" {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": "a1", "Names": []string{"/shop-web-1"}, "State": "running",
					"Labels": map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "web"}},
			})
		}
	}}
	useEngine(t, f)
	ctx := context.Background()
	src, err := (&engineLogs{project: "shop"}).list(ctx)
	if err != nil || len(src) != 1 || src[0].Name != "web" {
		t.Fatalf("project sources %+v, %v", src, err)
	}
	if r := f.find("GET /containers/json"); !strings.Contains(r, "com.docker.compose.project%3Dshop") {
		t.Fatalf("project list %q not filtered", r)
	}
	e := &engineLogs{name: "shop-web-1"}
	if _, err := e.list(ctx); err != nil {
		t.Fatal(err)
	}
	if f.count("GET /containers/json?all=1&filters=%7B%22name") != 1 {
		t.Fatalf("name list not filtered: %v", f.reqs)
	}
}

// What the collector asks says that it only looks; what is asked for somebody does not.
func TestCollectorOnlyLooks(t *testing.T) {
	var mu sync.Mutex
	looks, uses := 0, 0
	f := &recorder{h: func(w http.ResponseWriter, r *http.Request, _ []byte) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get(run.LookHeader) == "" {
			uses++
			return
		}
		looks++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"`+run.AsleepText+`"}`)
	}}
	useEngine(t, f)
	sc := NewStatsCollector(DefaultManager(), time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go sc.Start(ctx)
	for range 100 {
		if sc.Latest().Error != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !run.Asleep(errors.New(sc.Latest().Error)) {
		t.Errorf("the snapshot says %q", sc.Latest().Error)
	}
	mu.Lock()
	if looks == 0 || uses != 0 {
		t.Errorf("%d looks, %d uses", looks, uses)
	}
	mu.Unlock()
	_, _ = Containers(t.Context())
	mu.Lock()
	defer mu.Unlock()
	if uses == 0 {
		t.Error("a list somebody asked for only looks")
	}
}
