package main

import (
	"context"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/stack"
)

func TestPauseNotifications(t *testing.T) {
	status := func(where string) map[string]stack.ServiceStatus {
		return map[string]stack.ServiceStatus{"worker": {Name: "worker", Label: "worker", Where: where}}
	}
	running, paused := status(stack.WhereDocker), status(stack.WherePaused)
	for want, got := range map[string][]change{
		"worker paused":  changes(running, paused),
		"worker resumed": changes(paused, running),
	} {
		if len(got) != 1 || got[0].title != want {
			t.Errorf("want %q, got %+v", want, got)
		}
	}
	if got := changes(paused, paused); len(got) != 0 {
		t.Errorf("duplicate notification: %+v", got)
	}
}

// A start that failed because of mig says so itself; that mig went down is no second notice. Any
// other service that went down is told, and so is one no failure names.
func TestAServiceAFailureNamesIsToldOnce(t *testing.T) {
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	for name, c := range map[string]struct {
		task   task
		since  time.Duration
		notice bool
		waits  bool
	}{
		"the failure names it":          {task{Service: "*", Error: `service "mig" didn't complete successfully: exit 4`, Ended: time.Now()}, 0, false, false},
		"the failure names another":     {task{Service: "*", Error: `service "migrate" didn't complete successfully: exit 4`, Ended: time.Now()}, 0, true, false},
		"the start still runs":          {task{Service: "*", Running: true}, 0, false, true},
		"the start goes on without end": {task{Service: "*", Running: true}, time.Minute, true, false},
		"a task of another service":     {task{Service: "web", Running: true}, 0, true, false},
		"the failure is long past":      {task{Service: "*", Error: `service "mig" failed`, Ended: time.Now().Add(-time.Hour)}, 0, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			notices := 0
			eventsEmit = func(context.Context, string, ...any) { notices++ }
			a := stopStartApp(t)
			a.ctx = context.WithValue(context.Background(), "events", true) //nolint:staticcheck // Wails' own key
			a.tasks["t1"] = &c.task
			w := newWatcher(a)
			w.waiting = []waitingChange{{change{"1", "mig stopped", "", "mig"}, time.Now().Add(-c.since)}}
			w.tellWaiting()
			if (notices == 1) != c.notice || (len(w.waiting) == 1) != c.waits {
				t.Fatalf("notices %d, waiting %d", notices, len(w.waiting))
			}
		})
	}
}
