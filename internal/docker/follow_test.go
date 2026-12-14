package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLogs are containers whose logs a test writes; a read from since gives the line stamped since
// again, as Docker does.
type fakeLogs struct {
	mu      sync.Mutex
	sources []LogSource
	logs    map[string][]string
	wake    map[string]chan struct{}
	errs    map[string]error
}

func newFakeLogs(sources ...LogSource) *fakeLogs {
	f := &fakeLogs{sources: sources, logs: map[string][]string{}, wake: map[string]chan struct{}{}, errs: map[string]error{}}
	for _, s := range sources {
		f.wake[s.ID] = make(chan struct{})
	}
	return f
}

func (f *fakeLogs) list(context.Context) ([]LogSource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]LogSource(nil), f.sources...), nil
}

// change runs fn and wakes the reads of id.
func (f *fakeLogs) change(id string, fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
	if c := f.wake[id]; c != nil {
		close(c)
	}
	f.wake[id] = make(chan struct{})
}

func (f *fakeLogs) write(id string, lines ...string) {
	f.change(id, func() { f.logs[id] = append(f.logs[id], lines...) })
}

func (f *fakeLogs) run(id string, on bool) {
	f.change(id, func() {
		for i := range f.sources {
			if f.sources[i].ID == id {
				f.sources[i].Running = on
			}
		}
	})
}

// add is a container that is new, with its log so far.
func (f *fakeLogs) add(s LogSource, lines ...string) {
	f.change(s.ID, func() {
		f.sources = append(f.sources, s)
		f.logs[s.ID] = lines
	})
}

func (f *fakeLogs) read(ctx context.Context, id, since string, tail int, follow bool, line func(string)) error {
	f.mu.Lock()
	err := f.errs[id]
	f.mu.Unlock()
	if err != nil {
		return err
	}
	var from time.Time
	if since != "" {
		from, _ = time.Parse(time.RFC3339Nano, since)
	}
	sent := -1
	for {
		f.mu.Lock()
		log := f.logs[id]
		wake := f.wake[id]
		running := false
		for _, s := range f.sources {
			if s.ID == id {
				running = s.Running
			}
		}
		f.mu.Unlock()
		if sent < 0 {
			var pick []string
			for _, l := range log {
				if _, at, _ := stampOf(l); since == "" || !at.Before(from) {
					pick = append(pick, l)
				}
			}
			if tail > 0 && len(pick) > tail {
				pick = pick[len(pick)-tail:]
			}
			for _, l := range pick {
				line(l)
			}
		} else {
			for _, l := range log[sent:] {
				line(l)
			}
		}
		sent = len(log)
		if !follow || !running {
			return nil
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return nil
		}
	}
}

// at is a stamped line at second s.
func at(s int, text string) string {
	return fmt.Sprintf("2026-12-13T10:00:%02d.000000000Z %s", s, text)
}

// seen is what a follower emitted, as "src: text" and "src: [note]".
type seen struct {
	mu      sync.Mutex
	lines   []string
	sources [][]LogSource
}

func (s *seen) emit(b LogBatch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range b.Lines {
		if l.Note != "" {
			s.lines = append(s.lines, fmt.Sprintf("%s: [%s%s]", l.Source, l.Note, strings.TrimSpace(" "+l.Error)))
			continue
		}
		text := l.Line
		if _, _, ok := stampOf(l.Line); ok {
			_, text, _ = strings.Cut(l.Line, " ")
		}
		s.lines = append(s.lines, l.Source+": "+text)
	}
	if b.Sources != nil {
		s.sources = append(s.sources, b.Sources)
	}
}

func (s *seen) get() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

// until waits for the lines to be want.
func (s *seen) until(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Join(s.get(), "\n") == strings.Join(want, "\n") {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("lines:\n  %s\nwant:\n  %s", strings.Join(s.get(), "\n  "), strings.Join(want, "\n  "))
}

// sent waits for the sources to have been sent n times.
func (s *seen) sent(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		got := len(s.sources)
		s.mu.Unlock()
		if got == n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("sources sent %d times, want %d", len(s.sources), n)
}

func follow(t *testing.T, f *fakeLogs, tail int) *seen {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	s := &seen{}
	fl := follower{streams: f, tail: tail, poll: 10 * time.Millisecond, flush: 2 * time.Millisecond, emit: s.emit}
	go func() { done <- fl.run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	})
	return s
}

func TestFollowMergesTheTails(t *testing.T) {
	f := newFakeLogs(LogSource{ID: "a", Name: "web"}, LogSource{ID: "b", Name: "db"})
	f.logs["a"] = []string{at(1, "a1"), at(3, "a3"), at(5, "a5")}
	f.logs["b"] = []string{at(2, "b2"), at(4, "b4"), "no stamp after b4", at(6, "b6")}
	s := follow(t, f, 4)
	s.until(t, "db: b4", "db: no stamp after b4", "web: a5", "db: b6")
	if len(s.sources) != 1 || len(s.sources[0]) != 2 || s.sources[0][0].Name != "web" {
		t.Errorf("sources %+v", s.sources)
	}
}

func TestFollowGoesOnAcrossARestart(t *testing.T) {
	f := newFakeLogs(LogSource{ID: "a", Name: "web", Running: true}, LogSource{ID: "b", Name: "db", Running: true})
	f.logs["a"] = []string{at(1, "a1")}
	s := follow(t, f, 10)
	s.until(t, "web: a1")

	f.write("a", at(2, "a2"))
	s.until(t, "web: a1", "web: a2")
	f.write("b", at(3, "b3"))
	s.until(t, "web: a1", "web: a2", "db: b3")

	// It stops after a last line; it runs again and writes more: the lines it had are not given again.
	f.write("a", at(4, "a4"))
	f.run("a", false)
	s.until(t, "web: a1", "web: a2", "db: b3", "web: a4", "web: [stopped]")
	f.write("a", at(5, "a5"))
	f.run("a", true)
	s.until(t, "web: a1", "web: a2", "db: b3", "web: a4", "web: [stopped]", "web: [started]", "web: a5")
}

func TestFollowTakesNewContainers(t *testing.T) {
	f := newFakeLogs(LogSource{ID: "a", Name: "web", Running: true})
	s := follow(t, f, 10)
	s.sent(t, 1)

	// compose up made it anew: followed from its first line.
	f.add(LogSource{ID: "c", Name: "web", Running: true}, at(1, "c1"), at(2, "c2"))
	s.until(t, "web: [started]", "web: c1", "web: c2")
	s.sent(t, 2)

	// One that is there and stopped is read, not waited for, and not said to have stopped.
	f.add(LogSource{ID: "d", Name: "job"}, at(3, "d3"))
	s.until(t, "web: [started]", "web: c1", "web: c2", "job: d3")
}

func TestFollowSaysWhatCannotBeRead(t *testing.T) {
	f := newFakeLogs(LogSource{ID: "a", Name: "web", Running: true}, LogSource{ID: "b", Name: "db", Running: true})
	f.errs["a"] = errors.New(`configured logging driver does not support reading`)
	f.logs["b"] = []string{at(1, "b1")}
	s := follow(t, f, 10)
	s.until(t, "web: [errorconfigured logging driver does not support reading]", "db: b1")
	// It is not read again on each look.
	time.Sleep(50 * time.Millisecond)
	if got := len(s.get()); got != 2 {
		t.Errorf("lines %q", s.get())
	}
}

func TestInTime(t *testing.T) {
	got := inTime([]LogLine{
		{Source: "db", Line: at(3, "b3")},
		{Source: "db", Note: "stopped"},
		{Source: "web", Note: "started"},
		{Source: "web", Line: at(2, "a2")},
		{Source: "web", Line: "unstamped"},
		{Source: "db", Line: at(2, "b2 at the same time: after a2, as it came")},
	})
	var names []string
	for _, l := range got {
		names = append(names, l.Source+":"+l.Note+l.Line)
	}
	want := []string{
		"web:started",
		"web:" + at(2, "a2"),
		"web:unstamped",
		"db:" + at(2, "b2 at the same time: after a2, as it came"),
		"db:" + at(3, "b3"),
		"db:stopped",
	}
	if strings.Join(names, "\n") != strings.Join(want, "\n") {
		t.Errorf("in time:\n%s", strings.Join(names, "\n"))
	}
}

func TestCopyDemuxed(t *testing.T) {
	frame := func(kind byte, text string) []byte {
		h := make([]byte, 8)
		h[0] = kind
		binary.BigEndian.PutUint32(h[4:], uint32(len(text)))
		return append(h, text...)
	}
	var in bytes.Buffer
	in.Write(frame(1, at(1, "out\n")))
	in.Write(frame(2, at(2, "err\n")))
	in.Write(frame(1, at(3, "split ")))
	in.Write(frame(1, "line\n"))
	var out bytes.Buffer
	if err := copyDemuxed(&out, &in); err != nil {
		t.Fatal(err)
	}
	if want := at(1, "out\n") + at(2, "err\n") + at(3, "split line\n"); out.String() != want {
		t.Errorf("demuxed %q", out.String())
	}

	// A TTY's log has no frames.
	out.Reset()
	if err := copyDemuxed(&out, strings.NewReader(at(1, "tty\n"))); err != nil || out.String() != at(1, "tty\n") {
		t.Errorf("tty %q %v", out.String(), err)
	}
	out.Reset()
	if err := copyDemuxed(&out, strings.NewReader("")); err != nil || out.Len() != 0 {
		t.Errorf("empty %q %v", out.String(), err)
	}
}

func TestLineWriter(t *testing.T) {
	var lines []string
	w := &lineWriter{line: func(l string) { lines = append(lines, l) }}
	for _, p := range []string{"one\r\ntw", "o\n", "", "three"} {
		_, _ = w.Write([]byte(p))
	}
	w.Close()
	if strings.Join(lines, "|") != "one|two|three" {
		t.Errorf("lines %q", lines)
	}
}

func TestSourcesOf(t *testing.T) {
	num := func(n string) map[string]string { return map[string]string{"com.docker.compose.container-number": n} }
	got := sourcesOf([]Container{
		{ID: "1", Name: "shop-web-1", Project: "shop", Service: "web", State: "running", Labels: num("1")},
		// compose recreates it: the old one, renamed, and the new one are both there for a moment.
		{ID: "2", Name: "0123456789ab_shop-worker-1", Project: "shop", Service: "worker", State: "exited", Labels: num("1")},
		{ID: "3", Name: "shop-worker-1", Project: "shop", Service: "worker", State: "running", Labels: num("1")},
		{ID: "4", Name: "shop-worker-2", Project: "shop", Service: "worker", State: "running", Labels: num("2")},
		{ID: "5", Name: "shop-web-run-5f2a", Project: "shop", Service: "web", State: "running",
			Labels: map[string]string{"com.docker.compose.oneoff": "True", "com.docker.compose.container-number": "1"}},
		{ID: "6", Name: "loose", State: "running"},
	}, true)
	want := []LogSource{{"1", "web", true}, {"2", "worker", false}, {"3", "worker", true}, {"4", "worker-2", true}, {"5", "web-run-5f2a", true}, {"6", "loose", true}}
	if !sameSources(got, want) {
		t.Errorf("sources %+v", got)
	}
	if one := sourcesOf([]Container{{ID: "1", Name: "shop-web-1", Service: "web", State: "exited"}}, false); one[0].Name != "shop-web-1" {
		t.Errorf("a container alone: %+v", one)
	}
}

func TestPendingLinesKeepTheLastOnes(t *testing.T) {
	p := pendingLines{max: 3}
	p.add(LogLine{Source: "web", Note: "started"})
	for i := 1; i <= 10; i++ {
		p.add(LogLine{Source: "web", Line: fmt.Sprint(i)})
	}
	p.add(LogLine{Source: "web", Note: "stopped"})
	var got []string
	for _, l := range p.take() {
		got = append(got, l.Line+l.Note+strings.Repeat("+", l.Skipped))
	}
	if want := "skipped+++++++ started 8 9 10 stopped"; strings.Join(got, " ") != want {
		t.Errorf("batch %q, want %q", strings.Join(got, " "), want)
	}
	// The next batch starts afresh.
	p.add(LogLine{Source: "web", Line: "11"})
	if b := p.take(); len(b) != 1 || b[0].Line != "11" {
		t.Errorf("next batch %+v", b)
	}
	// No limit: all of them.
	all := pendingLines{}
	for i := 0; i < 100; i++ {
		all.add(LogLine{Line: "x"})
	}
	if b := all.take(); len(b) != 100 {
		t.Errorf("unlimited batch of %d lines", len(b))
	}
}

func TestFollowLeavesOutWhatComesTooFast(t *testing.T) {
	f := newFakeLogs(LogSource{ID: "a", Name: "web", Running: true})
	ctx, cancel := context.WithCancel(context.Background())
	s := &seen{}
	fl := follower{streams: f, poll: time.Hour, flush: 50 * time.Millisecond, max: 5, emit: s.emit}
	done := make(chan error)
	go func() { done <- fl.run(ctx) }()
	defer func() { cancel(); <-done }()
	time.Sleep(10 * time.Millisecond)
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, at(i, fmt.Sprint("l", i)))
	}
	f.write("a", lines...)
	s.until(t, ": [skipped]", "web: l16", "web: l17", "web: l18", "web: l19", "web: l20")
}
