package ownengine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/files"
)

var note = applog.For("engine")

// Event is something that happened to the engine. They are kept on disk: why it went away is still
// told after the computer was started again.
type Event struct {
	At time.Time `json:"at"`
	// started | stopped (asked for) | crashed (the engine) | lost (its distribution, or WSL) | failed (given up)
	Kind string `json:"kind"`
	*Problem
}

const keepEvents = 200

// Events is their file.
type Events struct {
	Path string
	mu   sync.Mutex
}

func (e *Events) Add(kind string, p *Problem) {
	if p == nil {
		note.Info("the engine: " + kind)
	} else {
		note.Warn("the engine: "+kind, "code", p.Code, "err", p.Text, "said", strings.Join(p.Rows, "\n"))
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	line, err := json.Marshal(Event{time.Now(), kind, p})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(e.Path), 0o755)
	if data, err := os.ReadFile(e.Path); err == nil {
		if rows := bytes.SplitAfter(data, []byte("\n")); len(rows) > 2*keepEvents {
			_ = files.Replace(e.Path, bytes.Join(rows[len(rows)-keepEvents:], nil), 0o600)
		}
	}
	f, err := os.OpenFile(e.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// Last gives the newest n, newest first.
func (e *Events) Last(n int) []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Event{}
	f, err := os.Open(e.Path)
	if err != nil {
		return out
	}
	defer f.Close()
	in := bufio.NewScanner(f)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		var ev Event
		if json.Unmarshal(in.Bytes(), &ev) == nil {
			out = append(out, ev)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out[:min(n, len(out))]
}
