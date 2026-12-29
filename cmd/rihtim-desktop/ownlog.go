package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/report"
)

// Rıhtım's own log on a screen (applogs.js): Activity › App Logs.

var ownLogFiles applog.Reader

const (
	ownLogRows = 500
	ownLogMost = 2000
)

// OwnLogAsk is what the screen wants of the log.
type OwnLogAsk struct {
	Program string `json:"program"` // "": all
	Part    string `json:"part"`    // "": all
	Level   string `json:"level"`   // "" | warn: with the errors | error
	Text    string `json:"text"`
	Names   bool   `json:"names"` // look for the text among the real names too
	Limit   int    `json:"limit"` // the newest so many
	Seen    string `json:"seen"`  // the answer the screen has
}

// OwnLogRow is an entry of it.
type OwnLogRow struct {
	At      time.Time      `json:"at"`
	Level   string         `json:"level"`
	Part    string         `json:"part"`
	Program string         `json:"program"`
	Text    string         `json:"text"`
	Values  []applog.Value `json:"values"`
}

type OwnLogPart struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// OwnLog is the log as asked for, the oldest first. Same: nothing changed since Seen, and nothing else
// is filled in.
type OwnLog struct {
	Same  bool              `json:"same"`
	Seen  string            `json:"seen"`
	Rows  []OwnLogRow       `json:"rows"`
	Names map[string]string `json:"names"` // stand-in -> what it stands for
	// How many there are of each level, whichever is asked for.
	All    int          `json:"all"`
	Warns  int          `json:"warns"` // with the errors
	Errors int          `json:"errors"`
	Parts  []OwnLogPart `json:"parts"` // whatever is asked for
	Empty  bool         `json:"empty"` // there is no log at all
}

// OwnLog reads Rıhtım's own log. The files have stand-ins for names; what they stand for goes to the
// screen beside them, but for passwords.
func (a *App) OwnLog(ask OwnLogAsk) OwnLog {
	programs := []string{report.WindowLog, report.HelperLog, report.CommandLog}
	entries := ownLogFiles.Read(applog.Dir(), programs...)
	out := OwnLog{Rows: []OwnLogRow{}, Parts: []OwnLogPart{}, Names: map[string]string{}, Empty: len(entries) == 0}
	names := a.diag.names
	find := strings.ToLower(strings.TrimSpace(ask.Text))
	matches := func(text string) bool {
		if strings.Contains(strings.ToLower(text), find) {
			return true
		}
		return ask.Names && names != nil && strings.Contains(strings.ToLower(names.Restore(text)), find)
	}
	at := map[string]int{}
	var kept []applog.Entry
	for _, e := range entries {
		i, there := at[e.Part]
		if !there {
			i = len(out.Parts)
			at[e.Part] = i
			out.Parts = append(out.Parts, OwnLogPart{Name: e.Part})
		}
		out.Parts[i].Count++
		if ask.Program != "" && e.Program != ask.Program || ask.Part != "" && e.Part != ask.Part || find != "" && !matches(e.Text) {
			continue
		}
		out.All++
		isError, isWarn := e.Level == "ERROR", e.Level == "WARN"
		if isError {
			out.Errors++
		}
		if isError || isWarn {
			out.Warns++
		}
		if ask.Level == "error" && !isError || ask.Level == "warn" && !isError && !isWarn {
			continue
		}
		kept = append(kept, e)
	}
	limit := ask.Limit
	if limit <= 0 {
		limit = ownLogRows
	}
	kept = kept[max(0, len(kept)-min(limit, ownLogMost)):]
	var all strings.Builder
	for _, e := range kept {
		all.WriteString(e.Text)
		all.WriteByte('\n')
	}
	if names != nil {
		out.Names = names.Names(all.String())
	}
	last, first := "", ""
	if len(kept) > 0 {
		first, last = kept[0].At.String(), kept[len(kept)-1].At.String()
	}
	out.Seen = fmt.Sprint(len(entries), out.All, out.Warns, out.Errors, len(kept), len(out.Names), first, last)
	if out.Seen == ask.Seen {
		return OwnLog{Same: true, Seen: out.Seen}
	}
	for _, e := range kept {
		msg, values := e.Split()
		out.Rows = append(out.Rows, OwnLogRow{At: e.At, Level: e.Level, Part: e.Part, Program: e.Program, Text: msg, Values: values})
	}
	return out
}
