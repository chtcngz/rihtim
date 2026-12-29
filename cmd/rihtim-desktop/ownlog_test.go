package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/applog"
)

func ownLogTexts(l OwnLog) string {
	var out []string
	for _, r := range l.Rows {
		out = append(out, r.Part+" "+r.Text)
	}
	return strings.Join(out, "|")
}

func TestOwnLogIsFilteredAndCounted(t *testing.T) {
	a, _ := diagApp(t)
	if l := a.OwnLog(OwnLogAsk{}); !l.Empty || l.Rows == nil || l.Parts == nil {
		t.Errorf("an empty log: %+v", l)
	}
	a.diag.names.Learn("service", "siparis")
	a.diag.names.Learn("secret", "hunter2hunter2")
	applog.For("app").Info("started", "version", "v1")
	applog.For("docker").Warn("no answer", "service", "siparis")
	applog.For("docker").Error("failed", "err", errors.New("hunter2hunter2 is wrong"))

	l := a.OwnLog(OwnLogAsk{})
	if got := ownLogTexts(l); got != "app started|docker no answer|docker failed" {
		t.Errorf("rows: %s", got)
	}
	if l.All != 3 || l.Warns != 2 || l.Errors != 1 || len(l.Parts) != 2 || l.Parts[1] != (OwnLogPart{"docker", 2}) {
		t.Errorf("counts: %+v", l)
	}
	data, _ := json.Marshal(l)
	if !strings.Contains(string(data), `"siparis"`) {
		t.Errorf("the name is not told: %s", data)
	}
	if strings.Contains(string(data), "hunter2") {
		t.Errorf("a password goes to the screen: %s", data)
	}

	for name, c := range map[string]struct {
		ask  OwnLogAsk
		want string
	}{
		"errors":            {OwnLogAsk{Level: "error"}, "docker failed"},
		"warnings":          {OwnLogAsk{Level: "warn"}, "docker no answer|docker failed"},
		"a part":            {OwnLogAsk{Part: "app"}, "app started"},
		"a program":         {OwnLogAsk{Program: "command"}, ""},
		"a text":            {OwnLogAsk{Text: "NO Answer"}, "docker no answer"},
		"a real name":       {OwnLogAsk{Text: "Siparis", Names: true}, "docker no answer"},
		"names are hidden":  {OwnLogAsk{Text: "siparis"}, ""},
		"never a password":  {OwnLogAsk{Text: "hunter2", Names: true}, ""},
		"the newest only":   {OwnLogAsk{Limit: 1}, "docker failed"},
		"errors of a level": {OwnLogAsk{Level: "error", Text: "started"}, ""},
	} {
		if got := ownLogTexts(a.OwnLog(c.ask)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestOwnLogTellsThatNothingChanged(t *testing.T) {
	a, _ := diagApp(t)
	applog.For("app").Info("started")
	l := a.OwnLog(OwnLogAsk{})
	if again := a.OwnLog(OwnLogAsk{Seen: l.Seen}); !again.Same || again.Rows != nil {
		t.Errorf("read again: %+v", again)
	}
	applog.For("app").Info("closed")
	if next := a.OwnLog(OwnLogAsk{Seen: l.Seen}); next.Same || len(next.Rows) != 2 {
		t.Errorf("a new line is not told: %+v", next)
	}
}
