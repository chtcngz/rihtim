package ownengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/run"
)

// An engine nobody uses is closed, and its distribution with it: WSL then gives its memory back to
// Windows. The next request opens it again, and waits for it. It is in use while a container runs or a
// request is under way; what only looks how things are (run.Look: Rıhtım's own windows, all the time)
// neither keeps it open nor opens it.

// Asleep is the state of an engine that was closed because nobody used it. Only the helper knows it.
const Asleep = "asleep"

// napAfter is how long nobody uses it before it is closed, where nothing else was chosen.
const napAfter = 15 * time.Minute

var errAsleep = errors.New(run.AsleepText)

func looks(r *http.Request) bool { return r.Header.Get(run.LookHeader) != "" }

// use is one request under way.
type use struct {
	what  string
	since time.Time
	looks bool
}

func (u use) String() string {
	mark := ""
	if u.looks {
		mark = ", only looks"
	}
	return fmt.Sprintf("%s, %s ago%s", u.what, time.Since(u.since).Round(time.Second), mark)
}

// named says what r is without the names in it: this goes into problem reports.
func named(r *http.Request) string {
	parts := strings.Split(strings.Trim(apiVersion.ReplaceAllString(r.URL.Path, ""), "/"), "/")
	what := "/" + parts[0]
	if len(parts) > 2 {
		what += "/…/" + parts[len(parts)-1]
	} else if len(parts) == 2 && parts[1] == "json" {
		what += "/json"
	}
	by, _, _ := strings.Cut(r.UserAgent(), " ")
	return strings.TrimSpace(r.Method + " " + what + " " + by)
}

var apiVersion = regexp.MustCompile(`^/v[0-9.]+`)

func (h *Helper) inUse() []string { // h.mu is held
	list := slices.SortedFunc(maps.Keys(h.uses), func(a, b *use) int { return a.since.Compare(b.since) })
	var out []string
	for _, u := range list[:min(len(list), 10)] {
		out = append(out, u.String())
	}
	return out
}

// use notes a request; done is to be called at its end. An engine that sleeps is opened.
func (h *Helper) use(r *http.Request) (done func(), err error) {
	u := &use{what: named(r), since: time.Now(), looks: looks(r)}
	h.mu.Lock()
	asleep := h.status.State == Asleep
	if u.looks && asleep {
		h.mu.Unlock()
		return nil, errAsleep
	}
	if u.looks && strings.HasSuffix(r.URL.Path, "/events") { // it has no end
		h.mu.Unlock()
		return func() {}, nil
	}
	h.uses[u] = true // one that only looks is not cut short, but it is no use either
	if !u.looks {
		h.used, h.status.LastUse = u.since, u.what
	}
	h.mu.Unlock()
	if asleep {
		note.Info("the engine is opened", "for", u.what)
		h.Start()
	}
	return func() {
		h.mu.Lock()
		delete(h.uses, u)
		if !u.looks {
			h.used = time.Now()
		}
		h.mu.Unlock()
	}, nil
}

// stay is a use of the engine that comes by another way than Docker's address.
func (h *Helper) stay(what string) {
	h.mu.Lock()
	h.used, h.status.LastUse = time.Now(), what
	h.mu.Unlock()
}

// nap tells whether nobody used the engine for long enough; it is asleep then, and to be closed.
func (h *Helper) nap(ctx context.Context) bool {
	unused := func() bool { // h.mu is held
		for u := range h.uses {
			if !u.looks {
				return false
			}
		}
		return h.napAfter > 0 && h.wanted && h.status.State == agent.Running &&
			time.Since(h.used) > h.napAfter && time.Since(h.status.Since) > h.napAfter
	}
	h.mu.Lock()
	ok, used := unused(), h.used
	h.mu.Unlock()
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var list []struct {
		Labels map[string]string
	}
	if err := h.proxy.get(ctx, "/containers/json", &list); err != nil {
		return false
	}
	for _, c := range list {
		if c.Labels["rihtim.helper"] != "log-size" { // Rıhtım's own look at the logs, for a moment (internal/docker)
			h.stay("a container runs") // the time counts from the end of the last one
			return false
		}
	}
	// What looks comes every few seconds, as this does: a moment without any is waited for, or the two
	// could go on meeting for ever.
	for end := time.Now().Add(lull); ; time.Sleep(10 * time.Millisecond) {
		h.mu.Lock()
		// Somebody may have come meanwhile; whoever comes from here on finds it asleep, and opens it.
		if !unused() || !h.used.Equal(used) || len(h.uses) > 0 && time.Now().After(end) {
			h.mu.Unlock()
			return false
		}
		if len(h.uses) == 0 {
			break
		}
		h.mu.Unlock()
	}
	h.tell(func(s *Status) { s.State, s.Problem = Asleep, nil })
	h.mu.Unlock()
	h.Events.Add("asleep", nil)
	return true
}

// lull is how long a moment without anybody who looks is waited for.
const lull = 2 * time.Second

// napped has end close an engine that nobody used for long enough, and tells whether it did.
func (h *Helper) napped(ctx context.Context, end func() error) bool {
	h.closing.Lock()
	defer h.closing.Unlock()
	if !h.nap(ctx) {
		return false
	}
	if err := end(); err != nil {
		note.Warn("the engine was not closed as it should", "err", err)
	}
	return true
}

func (h *Helper) napFile() string { return filepath.Join(h.Dir, "nap-after") }

// readNap gives what was chosen, in minutes; 0 is never.
func (h *Helper) readNap() time.Duration {
	if h.NapAfter != nil {
		return *h.NapAfter
	}
	b, err := os.ReadFile(h.napFile())
	if err != nil {
		return napAfter
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return napAfter
	}
	return time.Duration(n) * time.Minute
}

func (h *Helper) chooseNap(minutes string) error {
	n, err := strconv.Atoi(minutes)
	if err != nil || n < 0 || n > 7*24*60 {
		return fmt.Errorf("no such time: %s", minutes)
	}
	if err := files.Replace(h.napFile(), []byte(strconv.Itoa(n)+"\n"), 0o600); err != nil {
		return err
	}
	h.mu.Lock()
	h.napAfter = time.Duration(n) * time.Minute
	h.used = time.Now()
	h.tell(func(s *Status) { s.NapAfter = n })
	h.mu.Unlock()
	return nil
}
