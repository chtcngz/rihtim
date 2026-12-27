// Package report makes the file a person hands over when something went wrong: Rıhtım's log, and how the
// computer, Docker and the workspace are right now, in one text that whoever looks for the cause reads
// from top to bottom. Everything in it went through internal/anon.
package report

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/i18n"
)

// Section is a part of the report. What Make gives is cleaned (anon.Text) after it; a value only its key
// tells the kind of (a service, a volume) it cleans itself.
type Section struct {
	Title string
	Make  func(ctx context.Context, a *anon.Anon) string
}

// Options of one report.
type Options struct {
	Dir     string // where it goes
	LogDir  string
	App     string // the version
	Note    string // what the person was doing, in their words
	Clean   *anon.Anon
	Extra   []Section     // between the computer and the logs
	Timeout time.Duration // of each section; 0: 20 seconds
}

const (
	mainLog   = 1200 << 10 // the most of the window's log a report has
	otherLogs = 200 << 10
	logDays   = 24 * time.Hour // the summary looks back
)

// Logs are the names of the logs Rıhtım's programs write (applog.Open): the window, the helper of its
// own engine, the rihtim command.
const (
	WindowLog  = "rihtim"
	HelperLog  = "engine-helper"
	CommandLog = "command"
)

// Write makes the report and gives its path, and the list of what its stand-ins stand for, which stays
// on this computer.
func Write(ctx context.Context, o Options) (path, names string, err error) {
	applog.Flush()
	if o.Timeout == 0 {
		o.Timeout = 20 * time.Second
	}
	now := time.Now()
	sections := append([]Section{{"The computer", computer}}, o.Extra...)
	made := gather(ctx, sections, o)

	// Read last: the sections may have told of names, and may have failed on the way.
	applog.Flush()
	window := tail(readAll(applog.Files(o.LogDir, WindowLog)), mainLog)
	helper := tail(readAll(applog.Files(o.LogDir, HelperLog)), otherLogs)
	command := tail(readAll(applog.Files(o.LogDir, CommandLog)), otherLogs)

	var b strings.Builder
	fmt.Fprintf(&b, "Rıhtım problem report\n%s, Rıhtım %s\n\n%s\n", now.Format("2006-01-02 15:04:05 -07:00"), o.App,
		i18n.T("Passwords, keys, domains, addresses and names were replaced by stand-ins such as domain-3f9a1; the same thing has the same one everywhere. Look through it before you share it: a name in the middle of a sentence may have been missed."))
	section(&b, "What was being done", o.Clean.Text(strings.TrimSpace(o.Note)))
	section(&b, "Errors and warnings of the last 24 hours, by how often", o.Clean.Text(Summary(window+helper+command, now.Add(-logDays))))
	for i, s := range sections {
		section(&b, s.Title, o.Clean.Text(made[i]))
	}
	for _, c := range applog.Crashes(o.LogDir, WindowLog) {
		section(&b, "Crash "+strings.TrimSuffix(filepath.Base(c), ".log"), o.Clean.Text(tailStart(readAll([]string{c}), otherLogs)))
	}
	for _, c := range applog.Crashes(o.LogDir, HelperLog) {
		section(&b, "Crash "+strings.TrimSuffix(filepath.Base(c), ".log"), o.Clean.Text(tailStart(readAll([]string{c}), otherLogs)))
	}
	section(&b, "Log of the rihtim command", o.Clean.Text(command))
	section(&b, "Log of the engine's helper", o.Clean.Text(helper))
	section(&b, "Log of the window (the newest line is the last)", o.Clean.Text(window))

	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return "", "", err
	}
	path = filepath.Join(o.Dir, "rihtim-report-"+now.Format("20060102-150405")+".txt")
	text := b.String()
	// A byte order mark: Notepad and others then read ş and ı as they are.
	if err := os.WriteFile(path, []byte("\ufeff"+text), 0o600); err != nil {
		return "", "", err
	}
	return path, o.Clean.Given(text), nil
}

func section(b *strings.Builder, title, text string) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	fmt.Fprintf(b, "\n===== %s =====\n%s\n", title, text)
}

// gather makes the sections side by side. One that hangs, as Docker may be what is broken, does not
// keep the report: that it hung is said in its place.
func gather(ctx context.Context, sections []Section, o Options) []string {
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	out := make([]string, len(sections))
	ways := make([]chan string, len(sections))
	for i, s := range sections {
		ways[i] = make(chan string, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					ways[i] <- fmt.Sprintf("this part failed: %v\n%s", r, debug.Stack())
				}
			}()
			ways[i] <- s.Make(ctx, o.Clean)
		}()
	}
	late := time.After(o.Timeout + time.Second) // for one that does not listen to ctx
	for i := range sections {
		select {
		case out[i] = <-ways[i]:
		case <-late:
			late = time.After(0)
			select {
			case out[i] = <-ways[i]: // it was there in time, one before it was not
			default:
				out[i] = "no answer in " + o.Timeout.String()
			}
		}
	}
	return out
}

var logLine = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} [+-]\d\d:\d\d) (WARN|ERROR) +(.*)$`)

// Summary counts a log's warnings and errors since then, the same ones together.
func Summary(log string, since time.Time) string {
	type kind struct {
		n     int
		last  time.Time
		level string
		text  string // the last one's
	}
	kinds := map[string]*kind{}
	lines := strings.Split(log, "\n")
	for i, l := range lines {
		m := logLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		at, err := time.Parse(applog.TimeForm, m[1])
		if err != nil || at.Before(since) {
			continue
		}
		text := m[3]
		if i+2 < len(lines) { // a value of more lines: its first one says what it is
			if name, ok := strings.CutSuffix(strings.TrimPrefix(lines[i+1], "    "), ":"); ok && strings.HasPrefix(lines[i+2], "    | ") {
				text += " " + name + "=" + lines[i+2][6:]
			}
		}
		key := cut(differs.ReplaceAllString(text, ""), 200)
		k := kinds[key]
		if k == nil {
			k = &kind{}
			kinds[key] = k
		}
		k.n++
		if m := again.FindStringSubmatch(l); m != nil {
			var n int
			_, _ = fmt.Sscan(m[2], &n)
			if k.n += n; m[1] == "missed" { // a line that only counts
				k.n--
			}
		}
		if !at.Before(k.last) {
			k.last, k.level, k.text = at, m[2], again.ReplaceAllString(text, "")
		}
	}
	list := make([]*kind, 0, len(kinds))
	for _, k := range kinds {
		list = append(list, k)
	}
	sort.Slice(list, func(i, j int) bool {
		if (list[i].level == "ERROR") != (list[j].level == "ERROR") {
			return list[i].level == "ERROR"
		}
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].last.After(list[j].last)
	})
	if len(list) == 0 {
		return "none"
	}
	var b strings.Builder
	for i, k := range list {
		if i == 40 {
			fmt.Fprintf(&b, "… and %d more kinds\n", len(list)-i)
			break
		}
		fmt.Fprintf(&b, "%4dx %-5s last %s  %s\n", k.n, k.level, k.last.Format("01-02 15:04:05"), cut(k.text, 400))
	}
	return b.String()
}

var again = regexp.MustCompile(` (again|missed)=(\d+)$`)

// What does not make another fault of a line: how long it took, numbers, how a value is quoted.
var differs = regexp.MustCompile(` (?:ms|again|missed|task)=\S+|\d+|["']`)

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func readAll(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		if data, err := os.ReadFile(p); err == nil {
			b.Write(data)
		}
	}
	return b.String()
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	return s[strings.IndexByte(s, '\n')+1:]
}

func tailStart(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…"
}
