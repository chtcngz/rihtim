package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// LogSource is a container whose log is followed; Name labels its lines.
type LogSource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Running bool   `json:"running"`
}

// LogLine is a line of a followed log (Line: Docker's timestamp, a space, the text), or a note about
// its source: Note "started" (it runs again, or is new), "stopped", or "error" with Error (its log
// cannot be read: it is not followed anymore). Note "skipped" (of no source) tells that the logs
// wrote faster than they can be shown: the Skipped lines before the batch's were left out.
type LogLine struct {
	Source  string `json:"src"`
	Line    string `json:"line,omitempty"`
	Note    string `json:"note,omitempty"`
	Error   string `json:"error,omitempty"`
	Skipped int    `json:"skipped,omitempty"`
}

// LogBatch is what a followed log adds: its lines, and its sources when they changed.
type LogBatch struct {
	Lines   []LogLine   `json:"lines"`
	Sources []LogSource `json:"sources,omitempty"`
}

// FollowLogs follows the log of the container id, or of every container of a compose project when
// project is set, until ctx ends: first the last tail lines (of them all, merged in time order),
// then the lines as they are written. The containers are looked at again every 2 s: one that runs
// again is followed from its last line on, a new one (compose up recreates them) from its first.
func FollowLogs(ctx context.Context, id, project string, tail int, emit func(LogBatch)) error {
	f := follower{streams: &engineLogs{id: id, project: project}, tail: tail, poll: 2 * time.Second, flush: 100 * time.Millisecond, max: maxBatchLines, emit: emit}
	return f.run(ctx)
}

// logStreams are the containers' logs: the engine's, or a test's.
type logStreams interface {
	// list are the containers to follow, as they are now.
	list(ctx context.Context) ([]LogSource, error)
	// read gives id's log lines, stamped, from the one stamped since on (all when ""), of them the
	// last tail (all when 0); with follow, then the ones it writes until it stops or ctx ends.
	read(ctx context.Context, id, since string, tail int, follow bool, line func(string)) error
}

// maxBatchLines are the most lines a followed log sends at a time (each 100 ms): 20,000 a second
// are more than anyone reads, and more would keep the app's window busy showing them.
const maxBatchLines = 2000

type follower struct {
	streams     logStreams
	tail        int
	poll, flush time.Duration
	max         int // lines of a batch, at most (0: no limit)
	emit        func(LogBatch)
}

// pendingLines are the lines and notes of a batch, of its lines the last max (0: all): logs that
// write faster than that lose their oldest lines of the moment, and the batch says how many.
type pendingLines struct {
	max     int
	lines   []LogLine
	count   int // of lines, not notes
	skipped int
}

func (p *pendingLines) add(l LogLine) {
	p.lines = append(p.lines, l)
	if l.Note != "" {
		return
	}
	p.count++
	// Cut in bulk: once for each max lines more.
	if p.max > 0 && p.count >= 2*p.max {
		p.cut()
	}
}

// cut drops the oldest lines past max; the notes stay.
func (p *pendingLines) cut() {
	drop := p.count - p.max
	if p.max == 0 || drop <= 0 {
		return
	}
	kept := p.lines[:0]
	for _, l := range p.lines {
		if drop > 0 && l.Note == "" {
			drop--
			p.skipped++
			continue
		}
		kept = append(kept, l)
	}
	clear(p.lines[len(kept):])
	p.lines, p.count = kept, p.max
}

// take is the batch, and empties p.
func (p *pendingLines) take() []LogLine {
	p.cut()
	out := p.lines
	if p.skipped > 0 {
		out = append([]LogLine{{Note: "skipped", Skipped: p.skipped}}, out...)
	}
	p.lines, p.count, p.skipped = nil, 0, 0
	return out
}

// followed is a source as the follower knows it.
type followed struct {
	src     LogSource
	last    time.Time // the stamp of its last line: a read again starts there
	since   string    // the same as Docker wrote it
	active  bool      // a read follows it
	running bool      // it ran when that read started: its end is the container's stop
	failed  bool      // its log cannot be read
}

// logEvent is a line a read gave, or its end: one channel keeps them in order.
type logEvent struct {
	id   string
	line string
	end  bool
	err  error
}

func (f *follower) run(ctx context.Context) error {
	sources, err := f.streams.list(ctx)
	if err != nil {
		return err
	}
	state := map[string]*followed{}

	// The last lines of each, at the same time: a project's containers are many.
	tails := make([][]string, len(sources))
	errs := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, s := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f.streams.read(ctx, s.ID, "", f.tail, false, func(l string) { tails[i] = append(tails[i], l) })
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil
	}
	first := LogBatch{Sources: sources}
	var all []LogLine
	for i, s := range sources {
		st := &followed{src: s}
		state[s.ID] = st
		if errs[i] != nil {
			st.failed = true
			first.Lines = append(first.Lines, LogLine{Source: s.Name, Note: "error", Error: errs[i].Error()})
			continue
		}
		for _, l := range tails[i] {
			st.saw(l)
			all = append(all, LogLine{Source: s.Name, Line: l})
		}
	}
	// Each source's last tail lines: of them all, the last tail.
	all = inTime(all)
	if f.tail > 0 && len(all) > f.tail {
		all = all[len(all)-f.tail:]
	}
	first.Lines = append(first.Lines, all...)
	f.emit(first)

	events := make(chan logEvent, 1024)
	pending := pendingLines{max: f.max}
	start := func(st *followed, note bool) {
		st.active, st.running = true, st.src.Running
		if note {
			pending.add(LogLine{Source: st.src.Name, Note: "started"})
		}
		// Read again from its last line; a log not read yet, from its start (the last tail of it).
		since, tail := st.since, 0
		if since == "" {
			tail = f.tail
		}
		id := st.src.ID
		go func() {
			err := f.streams.read(ctx, id, since, tail, true, func(l string) {
				select {
				case events <- logEvent{id: id, line: l}:
				case <-ctx.Done():
				}
			})
			select {
			case events <- logEvent{id: id, end: true, err: err}:
			case <-ctx.Done():
			}
		}()
	}
	for _, s := range sources {
		if st := state[s.ID]; s.Running && !st.failed {
			start(st, false)
		}
	}

	flush := time.NewTicker(f.flush)
	defer flush.Stop()
	poll := time.NewTicker(f.poll)
	defer poll.Stop()
	changed := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev := <-events:
			st := state[ev.id]
			switch {
			case !ev.end:
				// A read from the last line gives it again: Docker's since includes it.
				if !st.saw(ev.line) {
					continue
				}
				pending.add(LogLine{Source: st.src.Name, Line: ev.line})
			case ctx.Err() != nil:
			case ev.err != nil:
				st.active, st.failed = false, true
				pending.add(LogLine{Source: st.src.Name, Note: "error", Error: ev.err.Error()})
			default:
				st.active = false
				if st.running {
					pending.add(LogLine{Source: st.src.Name, Note: "stopped"})
				}
			}
		case <-poll.C:
			list, err := f.streams.list(ctx)
			if err != nil {
				continue
			}
			if !sameSources(sources, list) {
				sources, changed = list, true
			}
			for _, s := range list {
				st := state[s.ID]
				if st == nil {
					st = &followed{src: s}
					state[s.ID] = st
					start(st, s.Running)
					continue
				}
				st.src = s
				if s.Running && !st.active && !st.failed {
					start(st, true)
				}
			}
		case <-flush.C:
			if len(pending.lines) == 0 && !changed {
				continue
			}
			// The sources' lines of the last moment come as each source's read gives them.
			b := LogBatch{Lines: inTime(pending.take())}
			if changed {
				b.Sources = sources
			}
			f.emit(b)
			changed = false
		}
	}
}

// saw notes a line read from st's log; false for one it has already given.
func (st *followed) saw(line string) bool {
	stamp, at, ok := stampOf(line)
	if !ok {
		return true
	}
	if !st.last.IsZero() && !at.After(st.last) {
		return false
	}
	st.last, st.since = at, stamp
	return true
}

func stampOf(line string) (string, time.Time, bool) {
	stamp, _, _ := strings.Cut(line, " ")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	return stamp, at, err == nil
}

// inTime puts lines in time order, keeping the order they came in for the same time. One without a
// stamp (a note, a line Docker did not stamp) stays right after the line before it of its source.
func inTime(lines []LogLine) []LogLine {
	keys := make([]time.Time, len(lines))
	last := map[string]time.Time{}
	for i, l := range lines {
		t := last[l.Source]
		if _, s, ok := stampOf(l.Line); ok && l.Note == "" {
			t = s
		}
		last[l.Source] = t
		keys[i] = t
	}
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return keys[order[i]].Before(keys[order[j]]) })
	out := make([]LogLine, len(lines))
	for i, k := range order {
		out[i] = lines[k]
	}
	return out
}

func sameSources(a, b []LogSource) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- the engine's logs

// engineLogs are the logs of a container, or of a compose project's containers.
type engineLogs struct {
	id, project string
	// The container's name, once found: compose recreates it with a new id and the same name.
	name string
}

func (e *engineLogs) list(ctx context.Context) ([]LogSource, error) {
	all, err := e.candidates(ctx)
	if err != nil {
		return nil, err
	}
	var picked []Container
	for _, c := range all {
		switch {
		case e.project != "":
			if c.Project == e.project {
				picked = append(picked, c)
			}
		case e.name != "":
			if c.Name == e.name {
				picked = append(picked, c)
			}
		case e.id != "" && (strings.HasPrefix(c.ID, e.id) || c.Name == e.id):
			e.name = c.Name
			picked = append(picked, c)
		}
	}
	if e.project == "" && e.name == "" {
		return nil, fmt.Errorf("no such container: %s", e.id)
	}
	return sourcesOf(picked, e.project != ""), nil
}

// candidates are the containers list picks from. Asked every poll for as long as the log is open, so
// the engine filters them (the project's, or the one name) rather than sending every container.
func (e *engineLogs) candidates(ctx context.Context) ([]Container, error) {
	var filters map[string][]string
	switch {
	case e.project != "":
		filters = map[string][]string{"label": {"com.docker.compose.project=" + e.project}}
	case e.name != "":
		filters = map[string][]string{"name": {"^/?" + regexp.QuoteMeta(e.name) + "$"}}
	}
	if cl := DefaultManager().ActiveClient(); cl != nil && filters != nil {
		if list, err := cl.ContainersFilteredAPI(ctx, false, filters); err == nil {
			sortContainers(list)
			return list, nil
		} else if !cliFallback(cl, err) {
			return nil, err
		}
	}
	return Containers(ctx)
}

// sourcesOf names a project's containers by their service, a replica past the first with its number
// (worker-2): the same name while compose recreates one, when the old and the new are both there. A
// one-off (compose run) goes by its own name, without the project's.
func sourcesOf(list []Container, byService bool) []LogSource {
	out := make([]LogSource, len(list))
	for i, c := range list {
		name := c.Name
		if byService && c.Service != "" {
			switch n := c.Labels["com.docker.compose.container-number"]; {
			case c.Labels["com.docker.compose.oneoff"] == "True":
				name = strings.TrimPrefix(c.Name, c.Project+"-")
			case n != "" && n != "1":
				name = c.Service + "-" + n
			default:
				name = c.Service
			}
		}
		out[i] = LogSource{ID: c.ID, Name: name, Running: c.State == "running"}
	}
	return out
}

func (e *engineLogs) read(ctx context.Context, id, since string, tail int, follow bool, line func(string)) error {
	w := &lineWriter{line: line}
	defer w.Close()
	return readLog(ctx, w, func() bool { return w.wrote }, id, since, tail, follow)
}

// readLog writes container id's log to w as ContainerLogStreamAPI does, by the docker command where
// the engine cannot be asked itself. wrote tells whether w has been given anything.
func readLog(ctx context.Context, w io.Writer, wrote func() bool, id, since string, tail int, follow bool) error {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		err := cl.ContainerLogStreamAPI(ctx, w, id, since, tail, follow)
		// A stream cut in the middle is not read again: its lines would come twice.
		if err == nil || wrote() || ctx.Err() != nil || !cliFallback(cl, err) {
			return err
		}
	}
	args := []string{"logs", "--timestamps"}
	if follow {
		args = append(args, "--follow")
	}
	if since != "" {
		args = append(args, "--since", since)
	}
	if tail > 0 {
		args = append(args, "--tail", strconv.Itoa(tail))
	}
	cmd := run.Command(ctx, "docker", append(args, id)...)
	// The same writer for both: exec writes to it from one goroutine at a time.
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return run.Error("docker", args, err, "")
	}
	return nil
}

// ContainerLogStreamAPI writes container id's log to w, stamped: the lines from the one stamped since
// on (an RFC 3339 time; all when ""), of them the last tail (all when 0), and with follow the lines it
// writes after them, until it stops or ctx ends.
func (c *Client) ContainerLogStreamAPI(ctx context.Context, w io.Writer, id, since string, tail int, follow bool) error {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {"all"}}
	if tail > 0 {
		q.Set("tail", strconv.Itoa(tail))
	}
	if follow {
		q.Set("follow", "1")
	}
	if since != "" {
		t, err := time.Parse(time.RFC3339Nano, since)
		if err != nil {
			return err
		}
		q.Set("since", fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond()))
	}
	resp, err := c.DoRaw(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	err = copyDemuxed(w, resp.Body)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// copyDemuxed copies a log stream to w without Docker's 8-byte frame heads: a container without a
// TTY sends its output and its errors in such frames, one with a TTY as they are.
func copyDemuxed(w io.Writer, r io.Reader) error {
	br := bufio.NewReaderSize(r, 32<<10)
	// A stamped line starts with its year: a frame head starts with 0, 1 or 2 and three zero bytes.
	if head, _ := br.Peek(8); len(head) < 8 || !frameHead(head) {
		_, err := io.Copy(w, br)
		return err
	}
	head := make([]byte, 8)
	for {
		if _, err := io.ReadFull(br, head); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if !frameHead(head) {
			return fmt.Errorf("docker logs: a broken stream")
		}
		if _, err := io.CopyN(w, br, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return err
		}
	}
}

func frameHead(h []byte) bool { return h[0] <= 2 && h[1] == 0 && h[2] == 0 && h[3] == 0 }

// lineWriter gives what is written to it a line at a time; Close gives the last one, unfinished.
type lineWriter struct {
	line  func(string)
	rest  []byte
	wrote bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.wrote = true
	w.rest = append(w.rest, p...)
	for {
		i := bytes.IndexByte(w.rest, '\n')
		if i < 0 {
			break
		}
		w.line(strings.TrimSuffix(string(w.rest[:i]), "\r"))
		w.rest = w.rest[i+1:]
	}
	// What is left is short: it moves to the start rather than the buffer growing.
	w.rest = append(make([]byte, 0, len(w.rest)), w.rest...)
	return len(p), nil
}

func (w *lineWriter) Close() {
	if len(w.rest) > 0 {
		w.line(strings.TrimSuffix(string(w.rest), "\r"))
		w.rest = nil
	}
}
