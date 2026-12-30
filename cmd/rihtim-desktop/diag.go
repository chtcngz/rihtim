package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/ownengine"
	"github.com/chtcngz/rihtim/internal/report"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// The log and the problem report: what a person hands over when something went wrong.

var (
	windowLog = applog.For("window")
	taskLog   = applog.For("task")
	dockerLog = applog.For("docker")
)

type diagnosis struct {
	names *anon.Anon // what is left out of the log
	crash string     // why the last run crashed
	busy  sync.Mutex // one report at a time
}

// diagStart begins the log of this window's run. The names this computer knows are told first.
func (a *App) diagStart() {
	a.mu.Lock()
	words := a.settings.HiddenWords
	a.mu.Unlock()
	if n := a.diag.names; n != nil {
		n.Hide(words...)
		for _, w := range workspaces.List() {
			n.Learn("project", w.Name)
			n.LearnPath(w.Root)
		}
		for _, c := range a.contexts.List() {
			if c.Type != docker.ContextLocal {
				n.Learn("name", c.Name)
			}
		}
	}
	if applog.Began(applog.Dir(), report.WindowLog) && a.diag.crash == "" {
		windowLog.Warn("the last run did not come to its end: the computer went off, or it was ended from outside")
	}
}

func (a *App) diagEnd() {
	windowLog.Info("closed")
	applog.Ended(applog.Dir(), report.WindowLog)
	applog.Flush()
}

// learnWorkspace has what the workspace names left out of the log from now on.
func (a *App) learnWorkspace(s *stack.Stack) {
	n := a.diag.names
	if n == nil {
		return
	}
	n.LearnPath(s.Root)
	n.Learn("project", workspaceName(s.Root))
	go func() {
		if c, _, err := s.Load(); err == nil {
			report.Learn(n, c)
		} else {
			applog.For("workspace").Warn("cannot be read", "err", err)
		}
	}()
}

// learnSnapshot is the same for what is on the engine.
func (a *App) learnSnapshot(snap docker.Snapshot) {
	n := a.diag.names
	if n == nil {
		return
	}
	for _, c := range snap.Containers {
		n.Learn("project", c.Project)
		n.Learn("service", c.Service)
		n.Learn("container", c.Name)
		n.Learn("network", c.Networks...)
		n.LearnImage(c.Image)
	}
}

func logEngine(snap docker.Snapshot) {
	if snap.Error != "" {
		dockerLog.Warn("Docker cannot be reached", "local", snap.Local, "err", snap.Error)
		return
	}
	version, system := "", ""
	if snap.Info != nil {
		version, system = snap.Info.Version, snap.Info.OS
	}
	dockerLog.Info("Docker is there", "local", snap.Local, "version", version, "system", system, "containers", len(snap.Containers))
}

func logRun(part, action, target, status, detail string) {
	l := applog.For(part)
	if status == "error" {
		l.Warn("failed", "action", action, "target", target, "err", detail)
		return
	}
	l.Info("done", "action", action, "target", target, "status", status)
}

// logTask writes how a task ended; of one that failed, the end of its output too.
func logTask(t *task, err error, cancelled bool) {
	ms := time.Since(t.Started).Milliseconds()
	switch {
	case cancelled:
		taskLog.Info("cancelled", "task", t.ID, "title", t.Title, "service", t.Service, "ms", ms)
	case err != nil:
		taskLog.Error("failed", "task", t.ID, "title", t.Title, "service", t.Service, "ms", ms, "err", err, "output", lastLines(t.out.String(), 40))
	default:
		taskLog.Info("done", "task", t.ID, "title", t.Title, "service", t.Service, "ms", ms)
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// callFailed is an error a call of the window ends with, in the window's language; the log has it as
// the code says it.
func callFailed(err error) any {
	windowLog.Warn("a call failed", "err", err)
	return i18n.Error(err.Error())
}

// wailsLog writes what Wails says to the log.
type wailsLog struct{}

var wailsPart = applog.For("wails")

func (wailsLog) Print(m string)   { wailsPart.Info(m) }
func (wailsLog) Trace(string)     {}
func (wailsLog) Debug(string)     {}
func (wailsLog) Info(m string)    { wailsPart.Info(m) }
func (wailsLog) Warning(m string) { wailsPart.Warn(m) }
func (wailsLog) Fatal(m string)   { wailsPart.Error(m) }

// A call's message has its arguments, a password it was given among them.
var callArgs = regexp.MustCompile(`(?s)("args":).*(,"callbackID")`)

// Error is also told of a panic in a call, before its stack is gone: where it was is then in the log.
func (wailsLog) Error(m string) {
	if strings.HasPrefix(m, "process message error") {
		what, why := m, ""
		if i := strings.LastIndex(m, " -> "); i >= 0 {
			what, why = m[:i], m[i+4:]
		}
		if cut := callArgs.ReplaceAllString(what, `$1…$2`); cut != what {
			what = cut
		} else if len(what) > 200 {
			what = what[:200]
		}
		if at := string(debug.Stack()); strings.Contains(at, "panic(") {
			wailsPart.Error("a call broke", "call", what, "err", why, "at", at)
			return
		}
		wailsPart.Error("a call was not understood", "call", what, "err", why)
		return
	}
	wailsPart.Error(m)
}

// WindowEntry is a line the page has for the log (diag.js).
type WindowEntry struct {
	Level string `json:"level"` // error | warn | info
	Text  string `json:"text"`
	// Names (what was clicked, a call), and longer text (an error, its stack).
	Name   string `json:"name"`
	Detail string `json:"detail"`
	MS     int64  `json:"ms"`
}

// WindowLog writes the page's lines.
func (a *App) WindowLog(entries []WindowEntry) {
	for _, e := range entries[:min(len(entries), 100)] {
		var args []any
		if e.Name != "" {
			args = append(args, "what", e.Name)
		}
		if e.MS > 0 {
			args = append(args, "ms", e.MS)
		}
		if e.Detail != "" {
			args = append(args, "err", e.Detail)
		}
		switch e.Level {
		case "error":
			windowLog.Error(e.Text, args...)
		case "warn":
			windowLog.Warn(e.Text, args...)
		default:
			windowLog.Info(e.Text, args...)
		}
	}
}

// ReportInfo is what the window's dialog begins with.
type ReportInfo struct {
	Words []string `json:"words"`
	// The last run crashed: the window offers the report by itself.
	Crashed bool   `json:"crashed"`
	LogDir  string `json:"logDir"`
}

func (a *App) ReportInfo() ReportInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ReportInfo{Words: append([]string{}, a.settings.HiddenWords...), Crashed: a.diag.crash != "", LogDir: applog.Dir()}
}

// ReportFile is a report that was made.
type ReportFile struct {
	Path string `json:"path"`
	KB   int64  `json:"kb"`
	// What the stand-ins in it stand for: a file that stays on this computer.
	Names string `json:"names"`
}

// Where a report goes; replaced in tests.
var reportDir = report.Downloads

// hideWords leaves out these words as well, from now on.
func (a *App) hideWords(words []string) {
	var kept []string
	for _, w := range words {
		if w = strings.TrimSpace(w); w != "" {
			kept = append(kept, w)
		}
	}
	a.mu.Lock()
	same := slices.Equal(kept, a.settings.HiddenWords)
	a.settings.HiddenWords = kept
	a.mu.Unlock()
	if !same {
		a.saveSettings()
	}
	a.diag.names.Hide(kept...)
}

// MakeReport writes the problem report. note: what the person was doing; words: what to leave out as
// well, kept for the next time; logs: with the last lines of the containers that failed.
func (a *App) MakeReport(note string, words []string, logs bool) (ReportFile, error) {
	if !a.diag.busy.TryLock() {
		return ReportFile{}, errors.New("a problem report is being made already")
	}
	defer a.diag.busy.Unlock()
	names := a.diag.names
	if names == nil {
		return ReportFile{}, errors.New("there is no log")
	}
	a.hideWords(words)
	a.mu.Lock()
	root := ""
	if a.stack != nil {
		root = a.stack.Root
	}
	s := a.stack
	a.mu.Unlock()

	// The calls of the window are in its log by their names; other workspaces may be in it too.
	for t, i := reflect.TypeOf(a), 0; i < t.NumMethod(); i++ {
		names.Keep(t.Method(i).Name)
	}
	for _, w := range workspaces.List() {
		names.Learn("project", w.Name)
		report.LearnFolder(names, w.Root)
	}

	path, list, err := report.Write(a.ctx, report.Options{
		Dir: reportDir(), LogDir: applog.Dir(), App: version, Note: note, Clean: names,
		Extra: []report.Section{
			{Title: "Connected engine", Make: a.engineNow},
			report.Docker(logs),
			report.Workspace(root, func() (*config.Config, error) { c, _, err := s.Load(); return c, err }),
			engineSection(),
			{Title: "Tasks of this run that failed or still run", Make: a.tasksNow},
			report.Doing(),
		},
	})
	if err != nil {
		return ReportFile{}, err
	}
	out := ReportFile{Path: path, Names: filepath.Join(filepath.Dir(applog.Dir()), "report-names.txt")}
	if fi, err := os.Stat(path); err == nil {
		out.KB = (fi.Size() + 1023) / 1024
	}
	head := i18n.F("What the stand-ins in %s stand for. This list is for you: do not share it.", filepath.Base(path))
	if files.Replace(out.Names, []byte("\ufeff"+head+"\n\n"+list+"\n"), 0o600) != nil {
		out.Names = ""
	}
	windowLog.Info("a problem report was made", "kb", out.KB)
	return out, nil
}

// trayReport makes one from the tray's menu, for a window that does not answer.
func (a *App) trayReport() {
	a.mu.Lock()
	words := a.settings.HiddenWords
	a.mu.Unlock()
	f, err := a.MakeReport("", words, false)
	if err != nil {
		a.notify("report", i18n.T("No problem report was made"), i18n.Error(err.Error()))
		return
	}
	a.notify("report", i18n.T("Problem report saved"), f.Path)
	a.RevealPath(f.Path)
}

func (a *App) engineNow(_ context.Context, n *anon.Anon) string {
	act := a.contexts.Active()
	rows := []string{"kind: " + string(act.Type), "address: " + n.Value("address", act.Host)}
	f := &a.tray.feed
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dockerErr != "" {
		rows = append(rows, "it does not answer: "+f.dockerErr)
	}
	return strings.Join(rows, "\n")
}

// tasksNow are the tasks that run or failed; of the others only how many there were.
func (a *App) tasksNow(_ context.Context, n *anon.Anon) string {
	var b strings.Builder
	fine, told := 0, 0
	for _, t := range a.Tasks() {
		state := "RUNNING"
		if !t.Running {
			if t.Error == "" {
				fine++
				continue
			}
			state = "FAILED: " + firstLine(t.Error)
		}
		b.WriteString(t.Started.Format("15:04:05") + " " + t.ID + " " + t.Title + " service=" + n.Value("service", t.Service) + " " + state + "\n")
		if told++; told <= 5 {
			b.WriteString(report.Theirs + strings.ReplaceAll(lastLines(t.out.String(), 60), "\n", "\n"+report.Theirs) + "\n")
		}
	}
	fmt.Fprintf(&b, "%d ended without an error\n", fine)
	return b.String()
}

func engineSection() report.Section {
	return report.Folder("Rıhtım's own Docker engine", func(ctx context.Context, dir string) error {
		if !ownSystem.windows {
			return nil
		}
		err := ownengine.Report(ctx, dir) // a setup that failed is told too
		if ownSystem.installed() {
			st, e := json.Marshal(ownSystem.status(ctx))
			if e == nil {
				e = os.WriteFile(filepath.Join(dir, "status.json"), st, 0o600)
			}
			err = errors.Join(err, e)
		}
		return err
	})
}
