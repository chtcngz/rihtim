package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"time"
)

// LogQuery is what SearchLog looks for: Text in any case, or as a regular expression (Regex).
type LogQuery struct {
	Text  string `json:"text"`
	Regex bool   `json:"regex"`
	// Only lines older than the one stamped so: the caller has the ones from it on. "": all.
	Before string `json:"before"`
	// The last lines of the log that are looked through; 0: all.
	Tail int `json:"tail"`
	// Lines given with each match, above and below it.
	Above int `json:"above"`
	Below int `json:"below"`
}

// LogMatches are the lines found, oldest first and stamped. An empty one stands where lines of the
// log are left out. Of very many matches only the first and the last are given: Omitted is how many
// are not, and OmittedAt the place in Lines where they would be.
type LogMatches struct {
	Lines     []string `json:"lines"`
	Omitted   int      `json:"omitted"`
	OmittedAt int      `json:"omittedAt"`
	// How many lines were looked through, and whether the log starts with them.
	Read  int  `json:"read"`
	Start bool `json:"start"`
}

// LogPart is a part of a log: whether the log starts and ends with it.
type LogPart struct {
	Lines []string `json:"lines"`
	Start bool     `json:"start"`
	End   bool     `json:"end"`
}

const (
	// maxLogMatches are the most matches given of the start of a log, and of its end: a value set as
	// the program started and the last time it was used are both among them.
	maxLogMatches = 1000
	// nearLogTail are the last lines looked through for a place in a log before all of it is: Docker
	// reads a tail from the end of the file, and anything else from its start.
	nearLogTail = 100000
	// progressLines: SearchLog tells how far it is each time it has read so many.
	progressLines = 50000
)

// logScan reads the last tail lines of a log (0: all), each given to line until it says false. The
// line's bytes are good only during the call.
type logScan func(tail int, line func([]byte) bool) error

// SearchLog looks through the log of container id. progress is told now and then how many lines were
// read. One that ctx stops finds nothing: the text changed, which is no fault to tell or to log.
func SearchLog(ctx context.Context, id string, q LogQuery, progress func(read int)) (LogMatches, error) {
	return searchLog(scanOf(ctx, id), q, maxLogMatches, progress)
}

// LogAround returns up to before lines above the line stamped at and after from it on, or the first
// after lines of the log when at is "".
func LogAround(ctx context.Context, id, at string, before, after int) (LogPart, error) {
	return logAround(scanOf(ctx, id), at, before, after, nearLogTail)
}

func scanOf(ctx context.Context, id string) logScan {
	return func(tail int, line func([]byte) bool) error {
		// The engine stops reading its file when the request ends.
		reading, stop := context.WithCancel(ctx)
		defer stop()
		w := &byteLines{line: line, stop: stop}
		err := readLog(reading, w, func() bool { return w.wrote }, id, "", tail, false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if w.stopped {
			return nil
		}
		if err == nil {
			w.close()
		}
		return err
	}
}

func searchLog(scan logScan, q LogQuery, most int, progress func(int)) (LogMatches, error) {
	match, err := logMatcher(q)
	if err != nil {
		return LogMatches{}, err
	}
	type found struct {
		at    int
		line  string
		match bool
	}
	var (
		out         LogMatches
		first, last []found // up to most matches each, with the lines around them
		inFirst     int
		inLast      int
		above       = make([][]byte, q.Above) // the lines before this one, by their place modulo Above
		held        int                       // how many of them are not given yet
		below       int                       // how many more are given after the last match
	)
	// trim leaves the last most matches in last.
	trim := func() {
		cut, gone := 0, max(0, inLast-most)
		for i := 0; i < gone; cut++ {
			if last[cut].match {
				i++
			}
		}
		last, inLast, out.Omitted = append([]found(nil), last[cut:]...), inLast-gone, out.Omitted+gone
	}
	add := func(f found) {
		if inFirst < most || (!f.match && len(last) == 0 && below > 0) {
			first = append(first, f)
			if f.match {
				inFirst++
			}
			return
		}
		last = append(last, f)
		if !f.match {
			return
		}
		// In bulk: once for each most matches more.
		if inLast++; inLast == 2*most {
			trim()
		}
	}
	total := 0 // with the ones the caller has
	err = scan(q.Tail, func(line []byte) bool {
		total++
		stamp, text, ok := bytes.Cut(line, []byte(" "))
		if ok && q.Before != "" && !stampBefore(string(stamp), q.Before) {
			// The rest is the caller's; whether the log starts here is known only by its length.
			if q.Tail == 0 {
				return false
			}
			return true
		}
		at := out.Read
		out.Read++
		if out.Read%progressLines == 0 {
			progress(out.Read)
		}
		if !ok {
			text = line
		}
		switch {
		case match(text):
			for i := at - held; i < at; i++ {
				add(found{i, string(above[i%q.Above]), false})
			}
			held = 0
			add(found{at, string(line), true})
			below = q.Below
		case below > 0:
			add(found{at, string(line), false})
			below--
		case q.Above > 0:
			above[at%q.Above] = append(above[at%q.Above][:0], line...)
			held = min(held+1, q.Above)
		}
		return true
	})
	if errors.Is(err, context.Canceled) {
		return LogMatches{}, nil
	}
	if err != nil {
		return LogMatches{}, err
	}
	// Fewer lines than asked for: the log starts with them.
	out.Start = q.Tail == 0 || total < q.Tail
	trim()
	next := 0
	give := func(list []found) {
		for _, f := range list {
			if f.at != next && len(out.Lines) > 0 {
				out.Lines = append(out.Lines, "")
			}
			out.Lines = append(out.Lines, f.line)
			next = f.at + 1
		}
	}
	give(first)
	out.OmittedAt = len(out.Lines)
	give(last)
	return out, nil
}

// logMatcher tells whether a line (without its stamp) matches, as the log view's own filter does.
func logMatcher(q LogQuery) (func([]byte) bool, error) {
	plain := func(line []byte) []byte {
		if bytes.IndexByte(line, 0x1b) < 0 {
			return line
		}
		return ansi.ReplaceAll(line, nil)
	}
	if q.Regex {
		re, err := regexp.Compile("(?i)" + q.Text)
		if err != nil {
			// Without the text looked for: errors are written to the app's own log.
			var bad *syntax.Error
			if errors.As(err, &bad) {
				err = errors.New(bad.Code.String())
			}
			return nil, fmt.Errorf("not a regular expression for the older lines: %w", err)
		}
		return func(line []byte) bool { return re.Match(plain(line)) }, nil
	}
	want := bytes.ToLower([]byte(q.Text))
	var buf []byte
	return func(line []byte) bool {
		buf = appendLower(buf[:0], plain(line))
		return bytes.Contains(buf, want)
	}, nil
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// appendLower is bytes.ToLower without an allocation for each line that has ASCII letters alone.
func appendLower(to, line []byte) []byte {
	for _, c := range line {
		if c >= 0x80 {
			return append(to[:0], bytes.ToLower(line)...)
		}
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		to = append(to, c)
	}
	return to
}

// stampBefore compares two of Docker's timestamps. They are as long as each other as Docker writes
// them; other engines leave out zeros at the end.
func stampBefore(a, b string) bool {
	if len(a) == len(b) {
		return a < b
	}
	x, errA := time.Parse(time.RFC3339Nano, a)
	y, errB := time.Parse(time.RFC3339Nano, b)
	return errA == nil && errB == nil && x.Before(y)
}

func logAround(scan logScan, at string, before, after, near int) (LogPart, error) {
	if at == "" {
		part, _, err := logAroundIn(scan, "", 0, after, 0)
		return part, err
	}
	part, ok, err := logAroundIn(scan, at, before, after, near)
	if err != nil || ok {
		return part, err
	}
	part, _, err = logAroundIn(scan, at, before, after, 0)
	return part, err
}

// logAroundIn is logAround in the last tail lines; false when they do not reach far enough back.
func logAroundIn(scan logScan, at string, before, after, tail int) (LogPart, bool, error) {
	var (
		above  = make([][]byte, before) // the last lines above, by their count modulo before
		older  int
		from   []string
		beyond = true
	)
	err := scan(tail, func(line []byte) bool {
		if at != "" && len(from) == 0 {
			if stamp, _, ok := bytes.Cut(line, []byte(" ")); !ok || stampBefore(string(stamp), at) {
				if before > 0 {
					above[older%before] = append(above[older%before][:0], line...)
				}
				older++
				return true
			}
			// Not far enough back, or just so: all of the log is read then, which tells where it starts.
			if tail > 0 && older <= before {
				beyond = false
				return false
			}
		}
		if len(from) == after {
			return false
		}
		from = append(from, string(line))
		return true
	})
	if err != nil {
		return LogPart{}, false, err
	}
	part := LogPart{Lines: make([]string, 0, min(older, before)+len(from)), Start: older <= before}
	for i := max(0, older-before); i < older; i++ {
		part.Lines = append(part.Lines, string(above[i%before]))
	}
	part.Lines = append(part.Lines, from...)
	part.End = len(from) < after
	return part, beyond, nil
}

// byteLines gives what is written to it a line at a time, without a copy where it can.
type byteLines struct {
	line    func([]byte) bool
	stop    func()
	rest    []byte
	wrote   bool
	stopped bool
}

func (w *byteLines) Write(p []byte) (int, error) {
	n := len(p)
	w.wrote = true
	for !w.stopped {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			w.rest = append(w.rest, p...)
			return n, nil
		}
		line := p[:i]
		if len(w.rest) > 0 {
			w.rest = append(w.rest, line...)
			line = w.rest
		}
		w.give(line)
		w.rest, p = w.rest[:0], p[i+1:]
	}
	return 0, context.Canceled // the reading is over (stop)
}

func (w *byteLines) give(line []byte) {
	if !w.line(bytes.TrimSuffix(line, []byte("\r"))) {
		w.stopped = true
		w.stop()
	}
}

func (w *byteLines) close() {
	if len(w.rest) > 0 {
		w.give(w.rest)
	}
}

var _ io.Writer = (*byteLines)(nil)
