// Package applog is Rıhtım's own log: what the app did and what went wrong, in files a person can hand
// over (internal/report). Every part writes through log/slog:
//
//	var log = applog.For("docker")
//	log.Warn("the engine does not answer", "path", path, "err", err)
//
// Until Open nothing is written: tests and programs without a log lose nothing by it. What is written
// goes through the Cleaner given to Open first (internal/anon), so no caller has to think of passwords or
// of whose a name is. It judges a value by its key: a name with no form of its own, a service's say, goes
// under a key that says so ("service", "host", "path"), not into the message.
//
// The files cannot fill a disk: each program has a fixed number of them of a fixed size, the oldest goes
// first, an error that comes again and again is counted, and no more than so many lines a minute are
// written.
package applog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// Each program's log takes 8 MB at most, and its crashes 2.
	fileLimit = 2 << 20 // of one file
	keepFiles = 4       // the one written to among them
	perMinute = 600     // lines

	valueLimit = 8 << 10  // of one value as it is written: its end, where the reason is
	lookLimit  = 64 << 10 // of one value as it is looked through for secrets

	// A warning or an error that comes again is only counted until quiet is over: one line stands for all.
	quiet   = 10 * time.Minute
	maxSeen = 500
)

// TimeForm is how a line begins.
const TimeForm = "2006-01-02 15:04:05.000 -07:00"

// Cleaner takes out of a text what is not to be told (passwords, names), and of a value by its key.
type Cleaner interface {
	Text(text string) string
	Value(key, value string) string
}

// sink is an open log.
type sink struct {
	path  string
	clean Cleaner
	now   func() time.Time

	mu   sync.Mutex
	f    *os.File
	size int64
	seen map[string]*again

	minute  time.Time // begun
	lines   int       // in it
	skipped int       // of it
}

type again struct {
	missed int
	since  time.Time
	level  slog.Level
	part   string
	msg    string
	brief  string // its values, for the line that says how often it came
}

var current atomic.Pointer[sink]

// Dir is where the logs are; "" where the system names no such place.
func Dir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "logs")
}

// Open has the log written to dir/name.log from now on, what goes to slog's default logger too.
func Open(dir, name string, clean Cleaner) error {
	if dir == "" || clean == nil {
		return errors.New("no log: a folder and a cleaner are needed")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	s := &sink{path: filepath.Join(dir, name+".log"), clean: clean, now: time.Now, seen: map[string]*again{}}
	if err := s.open(); err != nil {
		return err
	}
	if old := current.Swap(s); old != nil {
		old.close()
	}
	once.Do(func() { slog.SetDefault(For("app")) })
	return nil
}

var once sync.Once

// Hide is a value of a kind (host, ip, adapter, service…) as the log would have it, for a text made
// elsewhere; Clean is a text. Without an open log nothing is known of what may be told: "?".
func Hide(kind, value string) string {
	if s := current.Load(); s != nil {
		return s.clean.Value(kind, value)
	}
	return "?"
}

func Clean(text string) string {
	if s := current.Load(); s != nil {
		return s.clean.Text(text)
	}
	return "?"
}

// Close ends the log: what was only counted is written first.
func Close() {
	if s := current.Swap(nil); s != nil {
		s.close()
	}
}

// Flush writes what was only counted so far.
func Flush() {
	if s := current.Load(); s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.told()
	}
}

func (s *sink) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.told()
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
}

func (s *sink) open() error {
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	s.f, s.size = f, 0
	if st, err := f.Stat(); err == nil {
		s.size = st.Size()
	}
	return nil
}

// Old is the name of the n-th file before the one written to.
func Old(path string, n int) string {
	return strings.TrimSuffix(path, ".log") + "." + strconv.Itoa(n) + ".log"
}

// Files gives the log's files that are there, the oldest first.
func Files(dir, name string) []string {
	path := filepath.Join(dir, name+".log")
	var out []string
	for n := keepFiles - 1; n >= 0; n-- {
		p := path
		if n > 0 {
			p = Old(path, n)
		}
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func (s *sink) rotate() {
	_ = s.f.Close()
	s.f = nil
	_ = os.Remove(Old(s.path, keepFiles-1))
	for n := keepFiles - 2; n > 0; n-- {
		_ = os.Rename(Old(s.path, n), Old(s.path, n+1))
	}
	// Another process that has it open keeps it on Windows: it grows on, and is tried again later.
	moved := os.Rename(s.path, Old(s.path, 1)) == nil
	if s.open() == nil && !moved {
		s.size = 0
	}
}

func (s *sink) write(line string) {
	if now := s.now(); now.Sub(s.minute) >= time.Minute || now.Before(s.minute) {
		skipped := s.skipped
		s.minute, s.lines, s.skipped = now, 0, 0
		if skipped > 0 {
			s.put(head(now, slog.LevelWarn, "log", "lines left out, too many in a minute") + " lines=" + strconv.Itoa(skipped) + "\n")
		}
	}
	if s.lines++; s.lines > perMinute {
		s.skipped++
		return
	}
	s.put(line)
}

// full tells whether this minute has its lines, and counts one more left out if so.
func (s *sink) full() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lines < perMinute || s.now().Sub(s.minute) >= time.Minute {
		return false
	}
	s.skipped++
	return true
}

func (s *sink) put(line string) {
	if s.f == nil && s.open() != nil {
		return
	}
	if s.size > 0 && s.size+int64(len(line)) > fileLimit {
		if s.rotate(); s.f == nil {
			return
		}
	}
	n, err := s.f.WriteString(line)
	s.size += int64(n)
	if err != nil { // a full disk, a drive that went away: tried anew with the next line
		_ = s.f.Close()
		s.f = nil
	}
}

// told writes how often the lines left out came.
func (s *sink) told() {
	var keys []string
	for k, a := range s.seen {
		if a.missed > 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		a := s.seen[k]
		s.write(head(s.now(), a.level, a.part, a.msg) + a.brief + " missed=" + strconv.Itoa(a.missed) + "\n")
		a.missed = 0
	}
}

// repeated tells whether a line is left out as one of many, and how many were before one that is not.
func (s *sink) repeated(key string, r slog.Record, part, msg, brief string) (skip bool, missed int) {
	now := s.now()
	a := s.seen[key]
	if a == nil {
		if len(s.seen) >= maxSeen {
			s.told()
			clear(s.seen)
		}
		s.seen[key] = &again{since: now, level: r.Level, part: part, msg: msg, brief: brief}
		return false, 0
	}
	if now.Sub(a.since) >= quiet {
		missed = a.missed
		a.missed, a.since = 0, now
		return false, missed
	}
	a.missed++
	return true, 0
}

// What is another in the same error each time: the port a connection went out from, a time, a duration,
// a place in memory. Other numbers stay: port 5432 and port 6379 are two faults.
var eachTime = regexp.MustCompile(`:\d+->|\b\d+(?:\.\d+)?(?:ns|µs|ms|s)\b|\b\d\d:\d\d:\d\d(?:[.,]\d+)?|0x[0-9a-f]+`)

// For gives the log of a part of the app: docker, engine, window…
func For(part string) *slog.Logger { return slog.New(&handler{part: part}) }

type handler struct {
	part  string
	attrs []slog.Attr
}

func (h *handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= slog.LevelInfo && current.Load() != nil
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &handler{h.part, append(append([]slog.Attr{}, h.attrs...), attrs...)}
}

func (h *handler) WithGroup(string) slog.Handler { return h }

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	s := current.Load()
	if s == nil {
		return nil
	}
	if s.full() { // not even cleaned: a flood costs nothing
		return nil
	}
	msg := oneLine(s.text("", r.Message))
	var same, all, blocks strings.Builder
	first := "" // of the first value of more than one line, its first line
	add := func(a slog.Attr) bool {
		v := a.Value.Resolve()
		if v.Kind() == slog.KindAny && v.Any() == nil {
			return true // err: nil
		}
		var text string
		if list, ok := v.Any().([]string); ok { // a command: each argument by itself
			for _, x := range list {
				text += " " + quote(s.clean.Value("arg", x))
			}
			text = tail(strings.TrimPrefix(text, " "), valueLimit)
		} else {
			text = s.text(a.Key, v.String())
		}
		var out string
		if strings.Contains(text, "\n") {
			if first == "" {
				line, _, _ := strings.Cut(text, "\n")
				first = a.Key + "=" + quote(line)
			}
			blocks.WriteString("\n    " + a.Key + ":\n    | " + strings.ReplaceAll(text, "\n", "\n    | "))
		} else {
			out = " " + a.Key + "=" + quote(text)
			all.WriteString(out)
		}
		if a.Key != "ms" && a.Key != "task" { // how long it took and which run it was differ each time
			same.WriteString("\x00" + a.Key + "=" + eachTime.ReplaceAllString(text, "#"))
		}
		return true
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(add)

	s.mu.Lock()
	defer s.mu.Unlock()
	missed := 0
	if r.Level >= slog.LevelWarn {
		var skip bool
		brief := all.String()
		if first != "" {
			brief += " " + first
		}
		if len(brief) > 600 {
			brief = strings.ToValidUTF8(brief[:600], "") + "…"
		}
		if skip, missed = s.repeated(h.part+"\x00"+msg+same.String(), r, h.part, msg, brief); skip {
			return nil
		}
	}
	line := head(s.now(), r.Level, h.part, msg) + all.String()
	if missed > 0 {
		line += " again=" + strconv.Itoa(missed)
	}
	s.write(line + blocks.String() + "\n")
	return nil
}

func head(at time.Time, l slog.Level, part, msg string) string {
	return fmt.Sprintf("%s %-5s %s: %s", at.Format(TimeForm), l, part, msg)
}

// text is a value as it may be written: cleaned, and not longer than it helps.
func (s *sink) text(key, v string) string {
	v = tail(strings.TrimRight(strings.ToValidUTF8(strings.ReplaceAll(v, "\r\n", "\n"), "?"), "\n "), lookLimit)
	if key == "" {
		v = s.clean.Text(v)
	} else {
		v = s.clean.Value(key, v)
	}
	return tail(v, valueLimit)
}

// tail is the end of a long text, from the beginning of a line of it where it has lines.
func tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := text[len(text)-limit:]
	if i := strings.IndexByte(cut, '\n'); i >= 0 {
		return "…" + cut[i:]
	}
	if i := strings.IndexAny(cut, " \t"); i >= 0 { // not in the middle of a word: it may be a secret's end
		return "…" + cut[i:]
	}
	return "… (" + strconv.Itoa(len(text)) + " characters without a space)"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func quote(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\"=") {
		// Windows' paths stay as they are: only what ends the text is escaped.
		return `"` + strings.ReplaceAll(s, `"`, `'`) + `"`
	}
	return s
}
