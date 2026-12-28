package main

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
)

// watcher sends the stack's status to the frontend every couple of seconds (status events) and
// announces what changed by itself: a service moving between Docker and the developer's machine,
// a container that died.
type watcher struct {
	app   *App
	pokes chan struct{}
	// How a stack's services are read; replaced in tests.
	status func(context.Context, *stack.Stack) ([]stack.ServiceStatus, error)
	of     string // the workspace last and beforeOutage are of
	last   map[string]stack.ServiceStatus
	// Status reads that failed in a row: one is Docker busy for a moment, not worth a banner.
	failed int
	// What ran in Docker when its status reads started failing (Docker Desktop restarting, after a
	// file share was added, say): brought back once Docker answers again.
	beforeOutage map[string]stack.ServiceStatus
	// rihtim.yaml as last seen (its stamp, the switch settings it gives), of the workspace root.
	root     string
	stamp    string
	switches map[string]string // as last applied
	pending  bool              // a change not applied yet: its task could not start
	// When the compose configuration was last read for what containers do not see yet (facts
	// events): every factsEvery, and at once after an operation.
	factsAt  time.Time
	factsDue bool
	awayAt   time.Time
	held     bool // a snapshot held the app at the last tick
	waiting  []waitingChange
}

type waitingChange struct {
	change
	since time.Time
}

// How long a service that went down during a task waits for the task to end: compose gives up
// moments after the service it waits for.
const downWait = 6 * time.Second

const factsEvery = 10 * time.Second

// How often the services of a workspace left for Docker's own view are read.
const awayEvery = 6 * time.Second

func newWatcher(a *App) *watcher {
	return &watcher{app: a, pokes: make(chan struct{}, 1),
		status: func(ctx context.Context, s *stack.Stack) ([]stack.ServiceStatus, error) { return s.Status(ctx) }}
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
			w.factsDue = true
		}
	}
}

func (w *watcher) tick() {
	s, away := w.app.watched()
	if s == nil || s.Root != w.of {
		// Another workspace's services, or none: what they were is nothing to compare with.
		w.of, w.last, w.beforeOutage, w.waiting, w.failed = "", nil, nil, nil, 0
	}
	if s == nil {
		w.root = ""
		return
	}
	w.of = s.Root
	if away {
		// Nothing of it is on the screen: read less often, and its configuration is left alone.
		w.root = ""
		if time.Since(w.awayAt) < awayEvery {
			return
		}
		w.awayAt = time.Now()
	} else {
		w.configChanged(s)
	}
	ctx, cancel := context.WithTimeout(w.app.ctx, 15*time.Second)
	defer cancel()
	if w.last != nil { // the first read is a workspace being opened, the others only look
		ctx = run.Look(ctx)
	}
	services, err := w.app.statuses.read(s.Root, func() ([]stack.ServiceStatus, error) { return w.status(ctx, s) })
	if run.Asleep(err) && w.last != nil {
		return // nothing runs, as it was seen last
	}
	if err != nil {
		if w.failed == 0 && w.last != nil {
			w.beforeOutage = w.last
		}
		if w.failed++; w.failed >= 2 && !away {
			emit(w.app.ctx, "status:error", i18n.Error(err.Error()))
			if w.failed == 2 {
				dockerLog.Warn("the services cannot be read", "err", err)
			}
		}
		return
	}
	if w.failed >= 2 && !away {
		// Docker answers again: the banner goes.
		emit(w.app.ctx, "status:ok")
		dockerLog.Info("the services can be read again", "failed", w.failed)
	}
	w.failed = 0
	if !away {
		emit(w.app.ctx, "status", services, s.Root)
		if w.factsDue || time.Since(w.factsAt) >= factsEvery {
			w.factsDue = false
			w.factsAt = time.Now()
			emit(w.app.ctx, "facts", s.Facts(ctx))
		}
		w.app.trayServices(s.Root, services)
	}
	w.seen(s.Root, services, away)
}

// seen tells what changed since the last read of root's services. Away (Docker's own view is shown)
// only what went down by itself is told, by the workspace's name, and nothing is started again.
func (w *watcher) seen(root string, services []stack.ServiceStatus, away bool) {
	current := map[string]stack.ServiceStatus{}
	for _, ss := range services {
		current[ss.Name] = ss
	}
	if w.beforeOutage != nil {
		before := w.beforeOutage
		w.beforeOutage = nil
		if names := downSince(before, current); len(names) > 0 {
			// Their going down is told by the recovery, not one notification each.
			w.last = current
			if away {
				w.app.notify(fmt.Sprintf("down-%d", time.Now().UnixNano()), workspaceName(root)+": "+i18n.T("Docker restarted"),
					i18n.F("Not running now: %s", strings.Join(names, ", ")))
				return
			}
			w.recover(names)
			return
		}
	}
	// Services a snapshot stopped, and started again, are no news.
	held := w.app.held() != nil
	quiet := held || w.held
	w.held = held
	if w.last != nil && !quiet {
		for _, change := range changes(w.last, current) {
			if away {
				if change.down == "" || w.app.stoppedHere(current[change.down]) {
					continue
				}
				change.title = workspaceName(root) + ": " + change.title
			}
			w.waiting = append(w.waiting, waitingChange{change, time.Now()})
		}
	}
	w.tellWaiting()
	w.last = current
}

// stoppedHere: the developer just stopped the service's container by its button in Docker's view. A
// program that ends with an error when it is asked to stop looks like one that crashed.
func (a *App) stoppedHere(s stack.ServiceStatus) bool {
	return a.guardrails != nil && s.Container != nil && a.guardrails.UserStopped(s.Container.ID)
}

// tellWaiting tells the changes seen. A service that went down while a task was at work on it waits
// for the task's end first: a failure that names the service tells it already.
func (w *watcher) tellWaiting() {
	var later []waitingChange
	for _, c := range w.waiting {
		if c.down != "" {
			told, running := w.app.downTold(c.down)
			if told {
				continue
			}
			if running && time.Since(c.since) < downWait {
				later = append(later, c)
				continue
			}
		}
		w.app.notify(c.id, c.title, c.body)
	}
	w.waiting = later
}

// downTold: a task that just failed names the service as the reason, so its failure told that the
// service is down; running: a task that may still do so is at work.
func (a *App) downTold(service string) (told, running bool) {
	names := regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(service) + `($|[^A-Za-z0-9_])`)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.tasks {
		if t.Service != "*" && t.Service != service {
			continue
		}
		if t.Running {
			running = true
		} else if t.Error != "" && time.Since(t.Ended) < 2*downWait && names.MatchString(t.Error) {
			told = true
		}
	}
	return told, running
}

// downSince are the services that ran in Docker before Docker stopped answering and do not now,
// though the developer did not stop them: Docker Desktop restarted under them.
func downSince(before, after map[string]stack.ServiceStatus) []string {
	var names []string
	for name, was := range before {
		now, ok := after[name]
		if !ok || was.Where != stack.WhereDocker || now.Generated || !now.Enabled || now.Stopped {
			continue
		}
		if now.Where == stack.WhereDown || now.Where == stack.WhereMissing || now.Where == stack.WhereStopped {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// recover starts again the services Docker Desktop's restart took down.
func (w *watcher) recover(names []string) {
	_, err := w.app.start("Start again after Docker restarted", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		fmt.Fprintf(out, "Docker stopped answering and came back; these were running and are down now: %s\n", strings.Join(names, ", "))
		return s.Up(ctx, out, names...)
	})
	if err != nil {
		// Something runs already (a start that waits for Docker itself): it brings them up.
		return
	}
	w.app.notify(fmt.Sprintf("recover-%d", time.Now().UnixNano()), i18n.T("Docker restarted"),
		i18n.F("Starting again: %s", strings.Join(names, ", ")))
}

// change is one notification; down is the service it says went down by itself, "" for another one.
type change struct{ id, title, body, down string }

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
		if was.Name != "" && now.Unreachable && !was.Unreachable {
			out = append(out, change{fmt.Sprintf("%s-%d", name, time.Now().UnixNano()), i18n.F("Docker cannot reach your %s", now.Label),
				i18n.F("Something listens on port %d of this computer, but on localhost only, so its container goes on. The Switch tab says what to do.", now.LocalPort), ""})
			continue
		}
		if was.Name == "" || now.Where == was.Where {
			continue
		}
		id := fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
		switch {
		case now.Where == stack.WhereHost && was.Where != stack.WhereHost:
			body := i18n.F("The gateway sends %s to your process on port %d", orRoute(now), now.LocalPort)
			if now.Switch {
				body = i18n.F("The gateway sends %s to your process on port %d; its container is stopped.", orRoute(now), now.LocalPort)
			}
			out = append(out, change{id, i18n.F("%s → your machine", now.Label), body, ""})
		case was.Where == stack.WhereHost && now.Where == stack.WhereDocker:
			out = append(out, change{id, i18n.F("%s → Docker", now.Label), i18n.T("Your process stopped; its container runs again."), ""})
		case was.Where == stack.WhereHost && now.Where == stack.WherePinned:
			out = append(out, change{id, i18n.F("%s is nowhere", now.Label), i18n.T("Your process stopped and the service is pinned to your machine."), ""})
		case now.Where == stack.WherePaused && was.Where == stack.WhereDocker:
			out = append(out, change{id, i18n.F("%s paused", now.Label), i18n.T("Resume the container to continue."), ""})
		case now.Where == stack.WhereDocker && was.Where == stack.WherePaused:
			out = append(out, change{id, i18n.F("%s resumed", now.Label), i18n.T("Its container is running again."), ""})
		case now.Where == stack.WhereDone && was.Where == stack.WhereDocker:
			out = append(out, change{id, i18n.F("%s finished", now.Label), i18n.T("Its job ran and exited with 0."), ""})
		case now.Where == stack.WhereDown && was.Where == stack.WhereDocker && now.Container != nil:
			out = append(out, change{id, i18n.F("%s stopped", now.Label), i18n.F("Its container exited (code %d). See its logs.", now.Container.ExitCode), name})
		}
	}
	return out
}

func orRoute(s stack.ServiceStatus) string {
	if s.Route != "" {
		return s.Route
	}
	return i18n.T("its requests")
}

func sortTasks(tasks []task) {
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Started.After(tasks[j].Started) })
}

// configChanged tells the app when rihtim.yaml changed on disk (the Switch tab, the YAML tab,
// Configuration, an editor) and brings a running stack up to its switch settings when those changed:
// the switch and the gateway's routes follow them.
func (w *watcher) configChanged(s *stack.Stack) {
	stamp := s.ConfigStamp()
	if s.Root != w.root {
		// Another workspace: what it is now is where it starts from.
		w.root, w.stamp, w.switches = s.Root, stamp, nil
		if c, _, err := s.Load(); err == nil {
			w.switches = stack.SwitchSettings(c)
		}
		return
	}
	if stamp != w.stamp {
		w.stamp = stamp
		emit(w.app.ctx, "config:changed", stamp)
		w.app.learnWorkspace(s)
	} else if !w.pending {
		return
	}
	c, _, err := s.Load()
	if err != nil {
		// Half-edited: the next good one is compared with the last one applied.
		return
	}
	now := stack.SwitchSettings(c)
	before := w.switches
	if before == nil {
		w.switches = now
		return
	}
	var changed, unswitched, reached []string
	for name, v := range now {
		if before[name] != v {
			changed = append(changed, name)
			if strings.HasPrefix(before[name], "true ") && !strings.HasPrefix(v, "true ") {
				unswitched = append(unswitched, name)
			}
			if hostAccessOf(before[name]) != hostAccessOf(v) {
				reached = append(reached, name)
			}
		}
	}
	w.pending = false
	if len(changed) == 0 {
		return
	}
	sort.Strings(changed)
	// The task is the changed service's, not the whole stack's: only the switch, the gateway and
	// that service's container are touched; the others stay usable meanwhile.
	scope := c.SwitchName()
	if len(changed) == 1 {
		scope = changed[0]
	}
	title := "Apply the switch settings of " + strings.Join(changed, ", ")
	if _, err := w.app.start(title, scope, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.ApplyLocalRun(ctx, out, unswitched, reached)
	}); err != nil {
		// Busy (a start of the stack, an update of the service): tried again on the next round.
		w.pending = true
		return
	}
	w.switches = now
}

// hostAccessOf: the ports published for the developer's machine of a service's SwitchSettings.
func hostAccessOf(settings string) string {
	if i := strings.Index(settings, " 127.0.0.1:"); i >= 0 {
		return settings[i:]
	}
	return ""
}
