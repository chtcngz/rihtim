//go:build !windows

package ownengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// distro stands for the engine's distribution: the real agent, over an engine that is a shell script
// and a web server.
type distro struct {
	t   *testing.T
	srv *agent.Server
	dir string

	mu     sync.Mutex
	conns  []net.Conn
	refuse error
	ended  int
	list   string // what /containers/json answers
	events chan string
	still  sync.RWMutex // held while nothing comes through, as when WSL stands still
}

type slowConn struct {
	net.Conn
	still *sync.RWMutex
	gone  chan struct{}
	once  sync.Once
}

func (c *slowConn) Write(b []byte) (int, error) {
	for !c.still.TryRLock() {
		select {
		case <-c.gone:
			return 0, net.ErrClosed
		case <-time.After(time.Millisecond):
		}
	}
	defer c.still.RUnlock()
	return c.Conn.Write(b)
}

func (c *slowConn) Close() error {
	c.once.Do(func() { close(c.gone) })
	return c.Conn.Close()
}

func newDistro(t *testing.T, script string) *distro {
	d := &distro{t: t, dir: t.TempDir(), list: "[]", events: make(chan string, 9)}
	sock := filepath.Join(d.dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			d.mu.Lock()
			defer d.mu.Unlock()
			io.WriteString(w, d.list)
		case "/networks":
			io.WriteString(w, `[{"IPAM":{"Config":[{"Subnet":"172.17.0.0/16"}]}},{"IPAM":{"Config":null}}]`)
		case "/events":
			w.(http.Flusher).Flush()
			for {
				select {
				case e := <-d.events:
					io.WriteString(w, e)
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		default:
			io.WriteString(w, "docker")
		}
	}))
	d.srv = &agent.Server{Socket: sock, Engine: &agent.Supervisor{
		Command: func() *exec.Cmd { c := exec.Command("sh", "-c", script); c.Dir = d.dir; return c },
		Log:     filepath.Join(d.dir, "log"),
		Ready:   func() bool { _, err := os.Stat(filepath.Join(d.dir, "up")); return err == nil },
		Pauses:  []time.Duration{time.Millisecond}, Healthy: time.Hour, StopTimeout: 5 * time.Second,
	}}
	t.Cleanup(d.srv.Engine.Stop)
	return d
}

func (d *distro) connect(context.Context) (Channel, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuse != nil {
		return Channel{}, d.refuse
	}
	x, y := net.Pipe()
	d.conns = append(d.conns, y)
	d.srv.Engine.Start()
	go d.srv.Attach(y)
	return Channel{&slowConn{Conn: x, still: &d.still, gone: make(chan struct{})}, func() string { return "" }}, nil
}

// cut is what "wsl --shutdown" does to the connection.
func (d *distro) cut(refuse error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refuse = refuse
	d.conns[len(d.conns)-1].Close()
}

func helper(t *testing.T, d *distro) *Helper {
	return helperIn(t, d, Net{Resolver: phonebook{}, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("offline") }})
}

func helperIn(t *testing.T, d *distro, n Net) *Helper {
	return helperWith(t, d, func(h *Helper) { h.Net = n })
}

func helperWith(t *testing.T, d *distro, do func(*Helper)) *Helper {
	n := Net{Resolver: phonebook{}, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("offline") }}
	h := &Helper{App: "v1", Net: n, Dir: d.dir, Events: &Events{Path: filepath.Join(d.dir, "events")}, Connect: d.connect,
		End:   func(context.Context) error { d.mu.Lock(); defer d.mu.Unlock(); d.ended++; return nil },
		Owner: func(int) string { return "" }, Busy: func(int) bool { return false },
		Pauses: []time.Duration{time.Millisecond, time.Millisecond}, Tick: 5 * time.Millisecond}
	do(h)
	h.setUp()
	h.ports.grace = time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan bool)
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; h.looking.Wait() }) // it writes into d.dir
	return h
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("not: " + what)
}

func (h *Helper) is(state string) func() bool {
	return func() bool { return h.Status().State == state }
}

func kinds(h *Helper) string {
	out := []string{}
	for _, e := range h.Events.Last(100) {
		k := e.Kind
		if e.Problem != nil {
			k += ":" + e.Code
		}
		out = append([]string{k}, out...)
	}
	return strings.Join(out, " ")
}

const good = `trap 'exit 0' TERM; touch up; while :; do sleep 0.02; done`

func TestHelperStopsAndStarts(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	front := httptest.NewServer(h.proxy)
	defer front.Close()
	// Asked while it starts: the answer waits for it.
	if code, b := call(t, "GET", front.URL+"/_ping", ""); code != 200 || b != "docker" {
		t.Fatal(code, b)
	}
	control := httptest.NewServer(h.Control(func() {}))
	defer control.Close()
	if code, b := call(t, "POST", control.URL+"/stop", ""); code != 200 {
		t.Fatal(code, b)
	}
	if d.ended != 1 || d.srv.Engine.Status().State != agent.Stopped {
		t.Error("the distribution is not ended:", d.ended, d.srv.Engine.Status())
	}
	if code, b := call(t, "GET", front.URL+"/_ping", ""); code != 503 || !strings.Contains(b, "is stopped") {
		t.Error(code, b)
	}
	call(t, "POST", control.URL+"/start", "")
	eventually(t, "it runs again", h.is(agent.Running))
	var st Status
	_, b := call(t, "GET", control.URL+"/status", "")
	if err := json.Unmarshal([]byte(b), &st); err != nil || st.App != "v1" || st.PID != os.Getpid() || st.Problem != nil {
		t.Error(b, err)
	}
	if got := kinds(h); got != "started stopped started" {
		t.Error(got)
	}
}

// Start right after Stop: that the connection ended is no news then.
func TestHelperIsRestarted(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	for range 15 {
		eventually(t, "it runs", h.is(agent.Running))
		if err := h.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		h.Start()
	}
	eventually(t, "it runs", h.is(agent.Running))
	if got := kinds(h); strings.Contains(got, "lost") {
		t.Error(got)
	}
}

// Something else shuts WSL down: it is told, and the engine comes back.
func TestHelperComesBackAfterWSLWasShutDown(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	eventually(t, "it runs", h.is(agent.Running))
	d.cut(nil)
	eventually(t, "it was told", func() bool { return strings.Contains(kinds(h), "lost:wsl-stopped") })
	eventually(t, "it runs", h.is(agent.Running))
	if p := h.Status().Problem; p != nil {
		t.Error(p)
	}
}

// WSL stands still for a while, as when the computer wakes up: that is waited for, and a docker command
// given meanwhile is answered late.
func TestHelperWaitsForWSLThatStandsStill(t *testing.T) {
	d := newDistro(t, good)
	h := helperWith(t, d, func(h *Helper) { h.Patience = 3 * time.Second })
	eventually(t, "it runs", h.is(agent.Running))
	front := httptest.NewServer(h.proxy)
	defer front.Close()
	d.still.Lock()
	go func() { time.Sleep(time.Second); d.still.Unlock() }() // ten looks of 100 ms
	if code, b := call(t, "GET", front.URL+"/_ping", ""); code != 200 || b != "docker" {
		t.Error(code, b)
	}
	if got := kinds(h); got != "started" || h.Status().State != agent.Running {
		t.Error(got, h.Status())
	}
}

// It does not come back: the engine is begun anew, and Stop does not wait for its answer.
func TestHelperGivesUpWSLThatStandsStill(t *testing.T) {
	d := newDistro(t, good)
	h := helperWith(t, d, func(h *Helper) { h.Patience = 600 * time.Millisecond })
	eventually(t, "it runs", h.is(agent.Running))
	d.still.Lock()
	eventually(t, "it was told", func() bool { return strings.Contains(kinds(h), "lost:wsl-stopped") })
	d.mu.Lock()
	if d.ended != 1 {
		t.Error("its distribution is not ended:", d.ended)
	}
	d.mu.Unlock()
	d.still.Unlock()
	eventually(t, "it runs again", h.is(agent.Running))
	d.still.Lock()
	defer d.still.Unlock()
	begun := time.Now()
	if err := h.Stop(t.Context()); err != nil || time.Since(begun) > 5*time.Second || h.Status().State != agent.Stopped {
		t.Error(err, time.Since(begun), h.Status())
	}
}

func TestHelperGivesUp(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	eventually(t, "it runs", h.is(agent.Running))
	// The distribution was deleted: trying again brings nothing.
	d.cut(errors.New("There is no distribution with the supplied name. Error code: Wsl/Service/WSL_E_DISTRO_NOT_FOUND"))
	eventually(t, "it gave up", h.is(agent.Failed))
	if got := kinds(h); got != "started lost:wsl-stopped failed:distro" {
		t.Error(got)
	}
	d.mu.Lock()
	d.refuse = errors.New("something new")
	d.mu.Unlock()
	h.Start()
	eventually(t, "it tried a few times", func() bool { return strings.HasSuffix(kinds(h), "lost:crash lost:crash failed:crash") })
	d.mu.Lock()
	d.refuse = nil
	d.mu.Unlock()
	h.Start()
	eventually(t, "it runs", h.is(agent.Running))
}

func TestHelperTellsWhyDockerdEnds(t *testing.T) {
	d := newDistro(t, `echo 'failed to start daemon: write /var/lib/docker/x: no space left on device'; exit 1`)
	h := helper(t, d)
	eventually(t, "it gave up", h.is(agent.Failed))
	p := h.Status().Problem
	if p.Code != DiskFull || len(p.Rows) != 1 {
		t.Errorf("%+v", p)
	}
	if err := h.up(t.Context()); err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Error(err)
	}
	if got := kinds(h); !strings.HasPrefix(got, "crashed:disk crashed:disk") && !strings.Contains(got, "failed:disk") {
		t.Error(got)
	}
	// Room was made, and Start tries it again though the distribution was there all along.
	d.srv.Engine.Command = func() *exec.Cmd { c := exec.Command("sh", "-c", good); c.Dir = d.dir; return c }
	h.Start()
	eventually(t, "it runs", h.is(agent.Running))
}

// dockerd is back before the helper looks again: the list still tells of it.
func TestHelperTellsOfAShortCrash(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	eventually(t, "it runs", h.is(agent.Running))
	st := d.srv.Engine.Status()
	st.Since = st.Since.Add(time.Second)
	h.take(st)
	if got := kinds(h); got != "started started" {
		t.Error(got)
	}
}

// A container's call to host.docker.internal reaches a program that listens on localhost alone.
func TestHelperBringsContainersToWindows(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	eventually(t, "it runs", h.is(agent.Running))
	ide := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ide") }))
	defer ide.Close()
	port := ide.Listener.Addr().(*net.TCPAddr).Port
	c := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return d.srv.Host(ctx, port)
	}}}
	r, err := c.Get("http://host.docker.internal/")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if b, _ := io.ReadAll(r.Body); string(b) != "ide" {
		t.Errorf("%q", b)
	}
	// Rıhtım's switch looks this way whether a service runs in the IDE.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free.Close()
	if x, err := d.srv.Host(t.Context(), free.Addr().(*net.TCPAddr).Port); err == nil {
		x.Close()
		t.Error("a port nothing listens on is open")
	}
}

func TestPortsAreBroughtWhereWSLDoesNot(t *testing.T) {
	d := newDistro(t, good)
	free := func() int {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	a, theirs := free(), free()
	d.list = fmt.Sprintf(`[{"Ports":[{"IP":"0.0.0.0","PublicPort":%d,"Type":"tcp"},{"IP":"::","PublicPort":%d,"Type":"tcp"},{"IP":"0.0.0.0","PublicPort":%d,"Type":"tcp"},{"IP":"0.0.0.0","PublicPort":9,"Type":"udp"},{"IP":"10.0.0.1","PublicPort":10,"Type":"tcp"}]}]`, a, a, theirs)
	h := helper(t, d)
	h.ports.busy = func(p int) bool { return p == theirs }
	h.ports.dial = func(p int) (net.Conn, error) {
		near, far := net.Pipe()
		go func() { fmt.Fprint(far, "port ", p); far.Close() }()
		return near, nil
	}
	open := func() int { h.ports.mu.Lock(); defer h.ports.mu.Unlock(); return len(h.ports.open) }
	eventually(t, "it listens on the one", func() bool { return open() == 1 })
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", a))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(c); string(b) != fmt.Sprint("port ", a) {
		t.Errorf("%q", b)
	}
	d.mu.Lock()
	d.list = "[]"
	d.mu.Unlock()
	d.events <- `{"Type":"container","Action":"die"}`
	eventually(t, "it let go of it", func() bool { return open() == 0 })
}

func TestDiagnose(t *testing.T) {
	for text, want := range map[string]string{
		"Error code: Wsl/Service/CreateInstance/CreateVm/HCS/HCS_E_HYPERV_NOT_INSTALLED":  NoVirtualization,
		"Error code: Wsl/Service/CreateInstance/CreateVm/HCS/HCS_E_SERVICE_NOT_AVAILABLE": NeedsRestart,
		`exec: "wsl.exe": executable file not found in %PATH%`:                            NoWSL,
		"write /x: no space left on device":                                               DiskFull,
		"unable to configure the Docker daemon with file /etc/docker/daemon.json: x":      BadConfig,
		"dial tcp: lookup dl-cdn.alpinelinux.org: no such host":                           NoNetwork,
		"it was ended from outside (signal: killed)":                                      Crashed,
	} {
		if got := diagnose(text, nil); got.Code != want || got.Error() != text {
			t.Errorf("%q: %v, want %s", text, got, want)
		}
	}
}

func TestEventsAreKeptShort(t *testing.T) {
	e := &Events{Path: filepath.Join(t.TempDir(), "a", "events")}
	if len(e.Last(5)) != 0 {
		t.Error("something before the first")
	}
	for i := range 3*keepEvents + 5 {
		e.Add("lost", &Problem{Code: fmt.Sprint(i)})
	}
	all := e.Last(1 << 20)
	if len(all) > 2*keepEvents+1 || all[0].Code != fmt.Sprint(3*keepEvents+4) || all[1].Code != fmt.Sprint(3*keepEvents+3) {
		t.Error(len(all), all[0])
	}
	if got := e.Last(2); len(got) != 2 {
		t.Error(got)
	}
}
