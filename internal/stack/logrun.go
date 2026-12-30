package stack

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// LogPlace is how far a followed log was read: a container that runs again writes on from there.
type LogPlace struct {
	Container string
	Last      string // Docker's timestamp of the last line, "" when there was none
	Started   string // when the container was started the last time, as the read knew it
}

// LogNext is what follows a log that was read to its end.
type LogNext int

const (
	LogWaits  LogNext = iota // nothing yet: the container has not been started again
	LogGoesOn                // the container was started again, or still runs
	LogIsNew                 // the container is gone: another one has its place, or none
)

// StartMark begins the line that FollowLog puts where the container was started again; the exit code
// of the run before follows it, when known. No program's own line has Docker's timestamp missing and
// this in its place.
const StartMark = "\x1erihtim:started"

// LogNext tells whether the log read as far as p goes on. It costs one docker command: a container
// that keeps restarting is asked every other second.
func (s *Stack) LogNext(ctx context.Context, p LogPlace) LogNext {
	if p.Container == "" {
		return LogIsNew
	}
	out, err := run.Output(ctx, "", "docker", "inspect", "-f", "{{.State.Status}} {{.State.StartedAt}}", p.Container)
	if err != nil {
		if ctx.Err() != nil {
			return LogWaits
		}
		return LogIsNew
	}
	status, started, _ := strings.Cut(strings.TrimSpace(out), " ")
	if status == "running" || started != p.Started {
		return LogGoesOn
	}
	return LogWaits
}

// FollowLog writes the log of a service's container to out until ctx ends or the container stops,
// each line after Docker's timestamp: its last tail lines and the new ones, or with from, all since
// that place. A StartMark line stands wherever the container was started again, as far back as Docker
// remembers. It returns the place it came to.
func (s *Stack) FollowLog(ctx context.Context, out io.Writer, name string, tail int, from LogPlace) (LogPlace, error) {
	id, err := s.LogContainer(ctx, name)
	if err != nil {
		return from, err
	}
	opts := LogOptions{Follow: true, Tail: tail, Timestamps: true, NoPrefix: true}
	if id == "" {
		return LogPlace{}, s.Logs(ctx, out, opts, name)
	}
	if from.Last != "" {
		opts.Tail, opts.Since = 0, from.Last
	}
	place, err := markedLog(ctx, out, id, opts, from.Last)
	if ctx.Err() != nil {
		err = nil
	}
	return place, err
}

// markedLog writes a container's log, stamped (opts.Timestamps), with its StartMarks; without the lines
// up to the one of the time skip.
func markedLog(ctx context.Context, out io.Writer, id string, opts LogOptions, skip string) (LogPlace, error) {
	w := &startMarker{out: out, last: skip, skip: skip, ready: make(chan struct{})}
	place := LogPlace{Container: id}
	go func() {
		defer close(w.ready)
		place.Started, w.ends = containerRuns(ctx, id)
	}()
	err := dockerLogs(ctx, w, id, opts)
	<-w.ready
	w.close()
	place.Last = w.last
	return place, err
}

// runEnd is a moment between two runs of a container.
type runEnd struct {
	at   time.Time
	code string // the exit code of the run that ended, "" when not known
}

// containerRuns gives when the container was started the last time, and the ends of its runs that
// Docker still remembers (its last 256 events), oldest first. What cannot be read is left out.
func containerRuns(ctx context.Context, id string) (string, []runEnd) {
	// An engine whose clock is ahead of this one's would keep docker events waiting.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var started, events string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		started, _ = run.Output(ctx, "", "docker", "inspect", "-f", "{{.State.StartedAt}}", id)
	}()
	// "0s" would be cut to the whole second: a run that ended in this one would be missed.
	now := time.Now()
	until := fmt.Sprintf("%d.%09d", now.Unix(), now.Nanosecond())
	go func() {
		defer wg.Done()
		events, _ = run.Output(ctx, "", "docker", "events", "--since", "1", "--until", until, "--filter", "container="+id,
			"--filter", "event=die", "--format", `{{.TimeNano}} {{index .Actor.Attributes "exitCode"}}`)
	}()
	wg.Wait()
	started = strings.TrimSpace(started)
	return started, runEnds(started, events)
}

func runEnds(started, events string) []runEnd {
	var ends []runEnd
	for _, line := range strings.Split(events, "\n") {
		nano, code, _ := strings.Cut(strings.TrimSpace(line), " ")
		if d, err := time.ParseDuration(nano + "ns"); err == nil {
			ends = append(ends, runEnd{time.Unix(0, int64(d)), code})
		}
	}
	// The last start is known even where the events are not.
	if at, err := time.Parse(time.RFC3339Nano, started); err == nil && at.Year() > 1 {
		ends = append(ends, runEnd{at: at})
	}
	sort.SliceStable(ends, func(i, j int) bool { return ends[i].at.Before(ends[j].at) })
	return ends
}

// startMarker passes a stamped log on to out, a StartMark between the lines of two runs. The lines up
// to skip, which the reader has, are left out.
type startMarker struct {
	out   io.Writer
	ends  []runEnd // read once ready is closed
	ready chan struct{}
	last  string // the last line's stamp
	skip  string
	rest  []byte // the start of a line whose end has not come
	buf   bytes.Buffer
}

func (w *startMarker) Write(p []byte) (int, error) {
	<-w.ready
	b := p
	if len(w.rest) > 0 {
		b = append(w.rest, p...)
	}
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			break
		}
		w.line(b[:i+1])
		b = b[i+1:]
	}
	w.rest = append([]byte(nil), b...)
	_, err := w.out.Write(w.buf.Bytes())
	w.buf.Reset()
	return len(p), err
}

// close passes on a last line that has no end.
func (w *startMarker) close() {
	if len(w.rest) > 0 {
		w.line(append(w.rest, '\n'))
		w.rest = nil
		_, _ = w.out.Write(w.buf.Bytes())
		w.buf.Reset()
	}
}

func (w *startMarker) line(b []byte) {
	// Docker writes every stamp with nine digits in UTC: they sort as text.
	stamp, _, ok := bytes.Cut(b, []byte{' '})
	if !ok || len(stamp) != len("2006-01-02T15:04:05.000000000Z") || stamp[len(stamp)-1] != 'Z' {
		w.buf.Write(b)
		return
	}
	if w.skip != "" {
		if string(stamp) <= w.skip {
			return
		}
		w.skip = ""
	}
	if len(w.ends) > 0 {
		if at, err := time.Parse(time.RFC3339Nano, string(stamp)); err == nil {
			w.mark(at)
		}
	}
	w.last = string(stamp)
	w.buf.Write(b)
}

// mark puts a StartMark before the line of that time when a run ended since the line before it.
func (w *startMarker) mark(at time.Time) {
	last, err := time.Parse(time.RFC3339Nano, w.last)
	marked, code := false, ""
	for len(w.ends) > 0 && !w.ends[0].at.After(at) {
		end := w.ends[0]
		w.ends = w.ends[1:]
		if err != nil || !end.at.After(last) {
			continue // before the first line there is nothing to divide
		}
		marked = true
		if end.code != "" {
			code = " " + end.code
		}
	}
	if marked {
		w.buf.WriteString(StartMark + code + "\n")
	}
}
