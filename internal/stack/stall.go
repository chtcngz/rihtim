package stack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
)

// docker compose waits for a dependency with no limit of its own: a job that never ends, a container
// that keeps restarting. patience is how long a start waits with it. Only that waiting is limited:
// pulls, builds and containers being created take as long as they take.
type patience struct {
	check time.Duration // how often what is waited for is looked at
	tell  time.Duration // the wait after which the output says what is waited for
	quiet time.Duration // the longest wait while nothing moves
	most  time.Duration // the longest wait for the same containers, even when they still write logs
}

var startPatience = patience{check: 5 * time.Second, tell: 20 * time.Second, quiet: 5 * time.Minute, most: 30 * time.Minute}

// stallError is a start that stopped waiting.
type stallError struct{ text string }

func (e *stallError) Error() string { return e.text }

// "Container shop-db-1  Waiting": compose's plain progress, one line for each step.
var composeStep = regexp.MustCompile(`^\s*Container (\S+)\s+(\S+)`)

// waitWatch reads docker compose's output as it passes to out, and keeps which containers compose
// waits for.
type waitWatch struct {
	mu      sync.Mutex
	out     io.Writer
	line    []byte
	waiting map[string]bool
	said    time.Time // compose's last output
}

func newWaitWatch(out io.Writer) *waitWatch {
	return &waitWatch{out: out, waiting: map[string]bool{}, said: time.Now()}
}

func (w *waitWatch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.said = time.Now()
	w.line = append(w.line, p...)
	for {
		i := bytes.IndexByte(w.line, '\n')
		if i < 0 {
			break
		}
		if m := composeStep.FindSubmatch(w.line[:i]); m != nil {
			// Starting: an engine that does not come back from starting it.
			if step := string(m[2]); step == "Waiting" || step == "Starting" {
				w.waiting[string(m[1])] = true
			} else {
				delete(w.waiting, string(m[1]))
			}
		}
		w.line = w.line[i+1:]
	}
	if len(w.line) > 64<<10 {
		w.line = nil
	}
	return w.out.Write(p)
}

// now are the containers waited for, and when compose last wrote something.
func (w *waitWatch) now() ([]string, time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	names := make([]string, 0, len(w.waiting))
	for name := range w.waiting {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, w.said
}

// say writes a line of ours, which is not compose's progress.
func (w *waitWatch) say(text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	fmt.Fprintln(w.out, text)
}

// waited is a container compose waits for, as it is now.
type waited struct {
	restarts int
	status   string // running, restarting, created…
	health   string // "" without a healthcheck
	grace    time.Duration
	log      string // its last log line, with its time
}

// lookAt reads a waited container; tests answer in its place.
var lookAt = func(ctx context.Context, name string) (waited, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	text, err := docker.Inspect(ctx, "container", name)
	if err != nil {
		return waited{}, err
	}
	type container struct {
		RestartCount int
		State        struct {
			Status string
			Health *struct{ Status string }
		}
		Config struct {
			Healthcheck *struct{ StartPeriod time.Duration }
		}
	}
	// The engine gives the object, the docker CLI a list with it.
	var c container
	if strings.HasPrefix(strings.TrimSpace(text), "[") {
		var list []container
		if err := json.Unmarshal([]byte(text), &list); err != nil {
			return waited{}, err
		}
		if len(list) > 0 {
			c = list[0]
		}
	} else if err := json.Unmarshal([]byte(text), &c); err != nil {
		return waited{}, err
	}
	got := waited{restarts: c.RestartCount, status: c.State.Status}
	if c.State.Health != nil {
		got.health = c.State.Health.Status
	}
	if c.Config.Healthcheck != nil {
		got.grace = c.Config.Healthcheck.StartPeriod
	}
	got.log, _ = docker.Logs(ctx, name, 1)
	return got, nil
}

// follow ends the start (stop) once compose has waited for the same containers for too long: with
// nothing moving, or at all. What moves is compose's own output and the log of a container that
// does not restart; one that restarts only writes the same again.
func (w *waitWatch) follow(ctx context.Context, p patience, stop context.CancelCauseFunc) {
	tick := time.NewTicker(p.check)
	defer tick.Stop()
	var since, moved time.Time // the wait began; something last moved
	told := false
	last := map[string]waited{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		names, said := w.now()
		if len(names) == 0 || since.IsZero() || said.After(since) {
			since, moved, told, last = said, said, false, map[string]waited{}
			if len(names) == 0 {
				since = time.Time{}
				continue
			}
		}
		// The container's own start_period is a time its author asked for.
		quiet, most := p.quiet, p.most
		for _, name := range names {
			is, err := lookAt(ctx, name)
			if err != nil {
				continue // Docker does not answer: nothing moves
			}
			was, seen := last[name]
			if seen && is.log != was.log && is.restarts == was.restarts && is.status == "running" {
				moved = time.Now()
			}
			last[name] = is
			if is.restarts == 0 {
				quiet, most = max(quiet, is.grace+p.check), max(most, is.grace+p.check)
			}
		}
		if ctx.Err() != nil {
			return
		}
		// Compose went on while the containers were read.
		if _, again := w.now(); !again.Equal(said) {
			continue
		}
		waiting, still := time.Since(since), time.Since(moved)
		if waiting >= most || still >= quiet {
			stop(&stallError{i18n.F("Waited %s and stopped: %s", roundWait(waiting), describeWaited(names, last)) + "\n" +
				i18n.T("What depends on it was not started; what runs goes on running. Look at its log, then press Start all again, or stop the stack.")})
			return
		}
		if !told && waiting >= p.tell {
			told = true
			w.say(i18n.F("Still waiting: %s. The start stops by itself if nothing moves for %s; Stop ends it now.",
				describeWaited(names, last), roundWait(quiet)))
		}
	}
}

func roundWait(d time.Duration) string {
	if d < time.Minute {
		return i18n.F("%d s", int(d.Round(time.Second)/time.Second))
	}
	return i18n.F("%d min", int(d.Round(time.Minute)/time.Minute))
}

// describeWaited says what holds the start: "shop-db-1 (its healthcheck does not pass yet)".
func describeWaited(names []string, last map[string]waited) string {
	parts := make([]string, 0, len(names))
	for _, name := range names {
		is, ok := last[name]
		why := i18n.T("it has not finished yet")
		switch {
		case !ok:
			why = i18n.T("Docker does not answer about it")
		case is.restarts > 0:
			why = i18n.F("it keeps restarting, %d times so far", is.restarts)
		case is.status == "created":
			why = i18n.T("Docker has not started it")
		case is.health != "" && is.health != "healthy":
			why = i18n.T("its healthcheck does not pass yet")
		}
		parts = append(parts, name+" ("+why+")")
	}
	return strings.Join(parts, ", ")
}

// withPatience runs a compose command that starts containers, and ends it when it only waits.
func withPatience(ctx context.Context, out io.Writer, run func(ctx context.Context, out io.Writer) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	w := newWaitWatch(out)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.follow(ctx, startPatience, stop)
	}()
	err := run(ctx, w)
	stop(nil)
	<-done // nothing is written to out after this
	var stalled *stallError
	if err != nil && errors.As(context.Cause(ctx), &stalled) {
		return stalled
	}
	return err
}
