package main

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/stack"
)

// watcher sends the stack's status to the frontend every couple of seconds (status events) and
// announces what changed by itself: a service moving between Docker and the developer's machine,
// a container that died.
type watcher struct {
	app   *App
	pokes chan struct{}
	last  map[string]stack.ServiceStatus
	// Status reads that failed in a row: one is Docker busy for a moment, not worth a banner.
	failed int
}

func newWatcher(a *App) *watcher {
	return &watcher{app: a, pokes: make(chan struct{}, 1)}
}

// poke asks for a status now, after an operation.
func (w *watcher) poke() {
	if w == nil {
		return
	}
	select {
	case w.pokes <- struct{}{}:
	default:
	}
}

func (w *watcher) run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		w.tick()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.pokes:
		}
	}
}

func (w *watcher) tick() {
	s, err := w.app.current()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(w.app.ctx, 15*time.Second)
	defer cancel()
	services, err := s.Status(ctx)
	if err != nil {
		if w.failed++; w.failed >= 2 {
			runtime.EventsEmit(w.app.ctx, "status:error", err.Error())
		}
		return
	}
	if w.failed >= 2 {
		// Docker answers again: the banner goes.
		runtime.EventsEmit(w.app.ctx, "status:ok")
	}
	w.failed = 0
	runtime.EventsEmit(w.app.ctx, "status", services)
	current := map[string]stack.ServiceStatus{}
	for _, ss := range services {
		current[ss.Name] = ss
	}
	if w.last != nil {
		for _, change := range changes(w.last, current) {
			w.app.notify(change.id, change.title, change.body)
		}
	}
	w.last = current
}

type change struct{ id, title, body string }

// changes are the transitions worth a notification. Ones the developer caused from the app or the
// CLI (stop, pin, turn off) are left out: they know.
func changes(before, after map[string]stack.ServiceStatus) []change {
	var out []change
	names := make([]string, 0, len(after))
	for name := range after {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		now, was := after[name], before[name]
		if was.Name == "" || now.Where == was.Where {
			continue
		}
		id := fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
		switch {
		case now.Where == stack.WhereHost && was.Where != stack.WhereHost:
			body := fmt.Sprintf("The gateway sends %s to your process on port %d", orRoute(now), now.LocalPort)
			if now.Switch {
				body += "; its container is stopped."
			}
			out = append(out, change{id, now.Label + " → your machine", body})
		case was.Where == stack.WhereHost && now.Where == stack.WhereDocker:
			out = append(out, change{id, now.Label + " → Docker", "Your process stopped; its container runs again."})
		case was.Where == stack.WhereHost && now.Where == stack.WherePinned:
			out = append(out, change{id, now.Label + " is nowhere", "Your process stopped and the service is pinned to your machine."})
		case now.Where == stack.WhereDone && was.Where == stack.WhereDocker:
			out = append(out, change{id, now.Label + " finished", "Its job ran and exited with 0."})
		case now.Where == stack.WhereDown && was.Where == stack.WhereDocker && now.Container != nil:
			out = append(out, change{id, now.Label + " stopped", fmt.Sprintf("Its container exited (code %d). See its logs.", now.Container.ExitCode)})
		}
	}
	return out
}

func orRoute(s stack.ServiceStatus) string {
	if s.Route != "" {
		return s.Route
	}
	return "its requests"
}

func sortTasks(tasks []task) {
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Started.After(tasks[j].Started) })
}
