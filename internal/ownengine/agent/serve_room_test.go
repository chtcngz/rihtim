package agent

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

type toldDisk struct{ runs []bool }

func (d *toldDisk) Leave(_, _ int64, runs bool) error { d.runs = append(d.runs, runs); return nil }
func (d *toldDisk) ReadOnly() bool                    { return false }
func (d *toldDisk) Used() int64                       { return 7 << 30 }

// What is kept from the containers is there for the engine while it starts, and it is not reckoned anew
// from what was free a while ago each time somebody asks how it is.
func TestRoomGoesByWhetherTheEngineRuns(t *testing.T) {
	disk := &toldDisk{}
	e := &Supervisor{}
	h := (&Server{Engine: e, Disk: disk}).Handler()
	ask := func(method, path string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code >= 300 {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	is := func(s string, since time.Duration) {
		e.mu.Lock()
		e.status.State, e.status.Since = s, time.Now().Add(-since)
		e.mu.Unlock()
	}
	is(Running, time.Hour)
	ask(http.MethodGet, "/status") // nothing is known of Windows yet
	ask(http.MethodPost, "/room?free=5&file=7")
	ask(http.MethodGet, "/status")
	is(Starting, 0)
	ask(http.MethodGet, "/status")
	ask(http.MethodGet, "/status")
	is(Running, time.Second) // its containers start now
	ask(http.MethodGet, "/status")
	if want := []bool{true, false}; !slices.Equal(disk.runs, want) {
		t.Errorf("%v, want %v", disk.runs, want)
	}
	is(Running, time.Hour)
	ask(http.MethodGet, "/status")
	if want := []bool{true, false, true}; !slices.Equal(disk.runs, want) {
		t.Errorf("%v, want %v", disk.runs, want)
	}
}
