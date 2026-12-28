package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

var stackLog = applog.For("stack")

// attention is how a stop looks after an engine that says nothing. A container may take as long as
// it wants to end: only an engine that does not answer is told about. One that answers about nothing is
// given up on; one that is silent about some containers may still get over it, so Cancel is the
// developer's.
type attention struct {
	check time.Duration // how often the output is looked at, and the engine asked again
	quiet time.Duration // nothing written for this long: the engine is asked whether it answers
	most  time.Duration // the longest time without an answer
}

var stopAttention = attention{check: 5 * time.Second, quiet: 15 * time.Second, most: 2 * time.Minute}

// askAbout is how long the engine has to answer about a container; it does so from memory.
const askAbout = 10 * time.Second

// silentAbout are the project's containers the engine says nothing about, though it answers otherwise:
// it hangs on them, and docker compose with it. Tests answer in its place.
var silentAbout = func(ctx context.Context, project string) ([]string, error) {
	if err := engineAnswers(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*askAbout)
	defer cancel()
	list, err := run.Output(ctx, "", "docker", "ps", "-a", "--filter", "label=com.docker.compose.project="+project, "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	return unanswered(ctx, strings.Fields(list), askAbout, func(ctx context.Context, name string) {
		_, _ = docker.Inspect(ctx, "container", name)
	}), nil
}

// unanswered asks about all names at once and gives those with no answer in time. An error is an
// answer too: the container is gone.
func unanswered(ctx context.Context, names []string, limit time.Duration, ask func(ctx context.Context, name string)) []string {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	late := make([]bool, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			ask(ctx, name)
			late[i] = ctx.Err() != nil
		})
	}
	wg.Wait()
	var out []string
	for i, name := range names {
		if late[i] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// someOf names the first few.
func someOf(names []string) string {
	const most = 5
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(names[:most], ", "), len(names)-most)
}

// follow asks the engine whether it answers while nothing is written, says when it does not, and
// ends the stop when that lasts. The window's Live Tasks reads the two lines (livetask.js).
func (a attention) follow(ctx context.Context, w *waitWatch, project string, stop context.CancelCauseFunc) {
	tick := time.NewTicker(a.check)
	defer tick.Stop()
	var since, told time.Time // the first question without an answer; when it was told
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		_, said := w.now()
		if told.IsZero() && time.Since(said) < a.quiet {
			since = time.Time{}
			continue
		}
		asked := time.Now()
		stuck, err := silentAbout(ctx, project)
		if ctx.Err() != nil {
			return
		}
		// Something written meanwhile came from the engine.
		if _, now := w.now(); err == nil && len(stuck) == 0 || now.After(asked) {
			if !told.IsZero() {
				w.say(i18n.T("Docker answers again; the stop goes on."))
				stackLog.Info("the engine answers again", "ms", time.Since(told).Milliseconds())
			}
			since, told = time.Time{}, time.Time{}
			continue
		}
		if err == nil {
			since = time.Time{} // it answers, though not about these
			if told.IsZero() {
				told = asked
				w.say(i18n.F("Docker does not answer, so the stop waits for it. Containers it says nothing about: %s.", someOf(stuck)))
				stackLog.Warn("the engine does not answer about containers during a stop", "count", len(stuck), "containers", strings.Join(stuck, " "))
			}
			continue
		}
		if since.IsZero() {
			since = asked
		}
		if told.IsZero() {
			told = time.Now()
			w.say(i18n.F("Docker does not answer, so the stop waits for it. It ends by itself if there is no answer for %s.", roundWait(a.most)))
			stackLog.Warn("the engine does not answer during a stop", "err", err)
		}
		if silent := time.Since(since); silent >= a.most {
			stackLog.Error("a stop was ended: the engine does not answer", "ms", silent.Milliseconds(), "err", err)
			stop(&stallError{i18n.F("Docker does not answer: waited %s and ended the stop. Some services may still run.", roundWait(silent)) + "\n" +
				i18n.T("Restart Docker, then stop the stack again.")})
			return
		}
	}
}

// withAttention runs what stops containers, and does not wait silently for an engine that is gone.
func withAttention(ctx context.Context, out io.Writer, project string, do func(ctx context.Context, out io.Writer) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	w := newWaitWatch(out)
	done := make(chan struct{})
	go func() {
		defer close(done)
		stopAttention.follow(ctx, w, project, stop)
	}()
	err := do(ctx, w)
	stop(nil)
	<-done // nothing is written to out after this
	var silent *stallError
	if err != nil && errors.As(context.Cause(ctx), &silent) {
		return silent
	}
	return err
}
