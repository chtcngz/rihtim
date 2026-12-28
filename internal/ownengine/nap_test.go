//go:build !windows

package ownengine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/run"
)

func napper(t *testing.T, d *distro, after time.Duration) *Helper {
	return helperWith(t, d, func(h *Helper) { h.NapAfter = &after })
}

func request1(h *Helper, method, path string, look bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	if look {
		r.Header.Set(run.LookHeader, "1")
	}
	w := httptest.NewRecorder()
	h.proxy.ServeHTTP(w, r)
	return w
}

func TestNapAndWake(t *testing.T) {
	d := newDistro(t, good)
	h := napper(t, d, 50*time.Millisecond)
	eventually(t, "it sleeps", h.is(Asleep))
	eventually(t, "its distribution is ended", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.ended == 1 })
	if s := d.srv.Engine.Status().State; s != agent.Stopped {
		t.Errorf("the engine was %s when its distribution was ended", s)
	}
	// Who only looks is told, and it sleeps on.
	if w := request1(h, http.MethodGet, "/info", true); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "asleep") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if s := h.Status().State; s != Asleep {
		t.Errorf("a look made it %s", s)
	}
	// Several at once: it is opened once, and answers all.
	var all sync.WaitGroup
	for range 5 {
		all.Go(func() {
			if w := request1(h, http.MethodGet, "/info", false); w.Code != http.StatusOK || w.Body.String() != "docker" {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	all.Wait()
	if n := len(d.conns); n != 2 {
		t.Errorf("%d connections", n)
	}
	eventually(t, "it sleeps again", h.is(Asleep))
	kinds := []string{}
	for _, e := range h.Events.Last(9) {
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, " "); got != "asleep started asleep started" {
		t.Error(got)
	}
}

func TestNoNapWhileInUse(t *testing.T) {
	awake := func(t *testing.T, h *Helper) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		if s := h.Status().State; s != agent.Running {
			t.Errorf("it is %s", s)
		}
	}
	t.Run("a container runs", func(t *testing.T) {
		d := newDistro(t, good)
		d.list = `[{"Id":"web"}]`
		h := napper(t, d, 20*time.Millisecond)
		eventually(t, "it runs", h.is(agent.Running))
		awake(t, h)
		if st := h.Status(); st.LastUse != "a container runs" {
			t.Errorf("what keeps it open: %+v", st)
		}
		d.mu.Lock()
		d.list = "[]"
		d.mu.Unlock()
		eventually(t, "it sleeps", h.is(Asleep))
	})
	t.Run("a request goes on", func(t *testing.T) {
		h := napper(t, newDistro(t, good), 60*time.Millisecond)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan bool)
		go func() {
			h.proxy.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/events", nil).WithContext(ctx))
			close(done)
		}()
		eventually(t, "it runs", h.is(agent.Running))
		awake(t, h)
		if st := h.Status(); !strings.HasPrefix(st.LastUse, "GET /events") || len(st.InUse) != 1 {
			t.Errorf("what keeps it open: %+v", st)
		}
		cancel()
		<-done
		eventually(t, "it sleeps", h.is(Asleep))
	})
	t.Run("only looked at", func(t *testing.T) {
		h := napper(t, newDistro(t, good), 60*time.Millisecond)
		eventually(t, "it sleeps", func() bool {
			request1(h, http.MethodGet, "/info", true)
			return h.Status().State == Asleep
		})
	})
	t.Run("looked at almost without a break", func(t *testing.T) {
		h := napper(t, newDistro(t, good), 60*time.Millisecond)
		look := httptest.NewRequest(http.MethodGet, "/info", nil)
		look.Header.Set(run.LookHeader, "1")
		stop := make(chan bool)
		defer close(stop)
		go func() {
			for { // 15 ms of each half second are free: longer than what is waited between two looks for it
				done, err := h.use(look)
				if err != nil {
					return
				}
				select {
				case <-stop:
				case <-time.After(485 * time.Millisecond):
				}
				done()
				time.Sleep(15 * time.Millisecond)
			}
		}()
		began := time.Now()
		eventually(t, "it sleeps", h.is(Asleep))
		t.Log(time.Since(began))
	})
	t.Run("a look at the logs' sizes", func(t *testing.T) {
		d := newDistro(t, good)
		d.list = `[{"Id":"x","Labels":{"rihtim.helper":"log-size"}}]`
		eventually(t, "it sleeps", napper(t, d, 20*time.Millisecond).is(Asleep))
	})
	t.Run("never", func(t *testing.T) {
		h := napper(t, newDistro(t, good), 0)
		eventually(t, "it runs", h.is(agent.Running))
		awake(t, h)
	})
}

// What is told of a request has no name of the person's in it.
func TestNamed(t *testing.T) {
	for in, want := range map[string]string{
		"/v1.57/containers/shop-db/json": "GET /containers/…/json docker/29", "/v1.57/containers/json?all=1": "GET /containers/json docker/29",
		"/images/company/secret:1/json": "GET /images/…/json docker/29", "/volumes/secret": "GET /volumes docker/29", "/_ping": "GET /_ping docker/29",
	} {
		r := httptest.NewRequest(http.MethodGet, in, nil)
		r.Header.Set("User-Agent", "docker/29 (windows)")
		if got := named(r); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// Stop and Start are the person's, whether it sleeps or not.
func TestStopOfOneThatSleeps(t *testing.T) {
	h := napper(t, newDistro(t, good), 30*time.Millisecond)
	eventually(t, "it sleeps", h.is(Asleep))
	if err := h.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w := request1(h, http.MethodGet, "/info", false); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "stopped") {
		t.Errorf("a request started what was stopped: %d %s", w.Code, w.Body)
	}
	h.Start()
	eventually(t, "it runs", h.is(agent.Running))
}

func TestChooseNap(t *testing.T) {
	d := newDistro(t, good)
	h := helper(t, d)
	if n := h.Status().NapAfter; n != 15 {
		t.Errorf("%d minutes where nothing was chosen", n)
	}
	c := h.Control(func() {})
	ask := func(after string) int {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/nap?after="+after, nil))
		return w.Code
	}
	for after, want := range map[string]int{"": 400, "x": 400, "-1": 400, "99999": 400, "60": 200} {
		if got := ask(after); got != want {
			t.Errorf("%q: %d, want %d", after, got, want)
		}
	}
	if n := h.Status().NapAfter; n != 60 || h.readNap() != time.Hour {
		t.Errorf("%d minutes", n)
	}
	if ask("0"); h.Status().NapAfter != 0 || h.readNap() != 0 {
		t.Error("never is not kept")
	}
	if err := os.WriteFile(filepath.Join(d.dir, "nap-after"), []byte("soon"), 0o600); err != nil {
		t.Fatal(err)
	}
	if h.readNap() != napAfter {
		t.Error("nonsense in the file")
	}
}
