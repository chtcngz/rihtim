package applog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Entry is a line of a log as it was written, with the lines that belong to it.
type Entry struct {
	At      time.Time
	Level   string // INFO, WARN, ERROR
	Part    string // of the app: docker, engine, window…
	Program string // the log's name
	Text    string // the message and its values, as in the file
}

// Value is one of an entry's values. Block: it has lines of its own.
type Value struct {
	Key   string `json:"key"`
	Text  string `json:"text"`
	Block bool   `json:"block"`
}

// Reader reads logs again and again, for a screen that follows them: only the files that changed.
type Reader struct {
	mu    sync.Mutex
	files map[string]*readFile
	drop  *time.Timer
}

type readFile struct {
	size    int64
	mod     time.Time
	entries []Entry
}

// What was read is let go after so long without a Read: it can be 24 MB.
const keepRead = 30 * time.Second

// Read gives the logs of these programs in dir as one, the oldest first.
func (r *Reader) Read(dir string, programs ...string) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := map[string]*readFile{}
	var order []*readFile
	n := 0
	for _, name := range programs {
		for _, p := range append(Files(dir, name), Crashes(dir, name)...) {
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			f := r.files[p]
			if f == nil || f.size != fi.Size() || !f.mod.Equal(fi.ModTime()) {
				f = &readFile{size: fi.Size(), mod: fi.ModTime()}
				if strings.HasPrefix(filepath.Base(p), name+"-crash-") {
					f.entries = crashEntry(p, name)
				} else if data, err := os.ReadFile(p); err == nil {
					f.entries = entries(string(data), name)
				}
			}
			now[p] = f
			order = append(order, f)
			n += len(f.entries)
		}
	}
	r.files = now
	out := make([]Entry, 0, n)
	for _, f := range order {
		out = append(out, f.entries...)
	}
	slices.SortStableFunc(out, func(a, b Entry) int { return a.At.Compare(b.At) })
	if r.drop == nil {
		r.drop = time.AfterFunc(keepRead, r.forget)
	} else {
		r.drop.Reset(keepRead)
	}
	return out
}

func (r *Reader) forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files = nil
}

const headLen = len(TimeForm)

// begins tells whether a line begins an entry, and when that was.
func begins(line string) (time.Time, bool) {
	if len(line) < headLen+8 || line[4] != '-' || line[10] != ' ' || line[headLen] != ' ' {
		return time.Time{}, false
	}
	at, err := time.Parse(TimeForm, line[:headLen])
	return at, err == nil
}

func entries(text, program string) []Entry {
	out := make([]Entry, 0, len(text)/160)
	start := -1 // of the open entry's text
	end := func(at int) {
		if start >= 0 {
			out[len(out)-1].Text = strings.TrimRight(text[start:at], "\r\n")
		}
	}
	for i := 0; i < len(text); {
		next := len(text)
		if n := strings.IndexByte(text[i:], '\n'); n >= 0 {
			next = i + n + 1
		}
		if at, ok := begins(text[i:next]); ok {
			end(i)
			rest := text[i+headLen+1 : next]
			level, after, _ := strings.Cut(rest, " ")
			part, _, found := strings.Cut(strings.TrimLeft(after, " "), ": ")
			start = i + headLen + 1 + len(rest) - len(strings.TrimLeft(after, " "))
			if found && !strings.Contains(part, " ") {
				start += len(part) + 2
			} else {
				part = ""
			}
			out = append(out, Entry{At: at, Level: level, Part: part, Program: program})
		}
		i = next
	}
	end(len(text))
	return out
}

func crashEntry(path, program string) []Entry {
	stamp := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), program+"-crash-"), ".log")
	at, err := time.ParseInLocation("20060102-150405", stamp, time.Local)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	why := Reason(string(data))
	if len(why) > lookLimit {
		why = strings.ToValidUTF8(why[:lookLimit], "") + "…"
	}
	return []Entry{{At: at, Level: "ERROR", Part: "crash", Program: program,
		Text: "the program crashed\n    why:\n    | " + strings.ReplaceAll(strings.TrimSpace(why), "\n", "\n    | ")}}
}

// Split parts an entry's text into its message and its values.
func (e Entry) Split() (msg string, values []Value) {
	line, rest, _ := strings.Cut(e.Text, "\n")
	msg = line
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' && keyAt(line[i+1:]) > 0 {
			msg = line[:i]
			values = oneLiners(line[i+1:])
			break
		}
	}
	var block *Value
	for _, l := range strings.Split(rest, "\n") {
		switch {
		case rest == "":
		case strings.HasPrefix(l, "    | ") || l == "    |":
			if block == nil {
				values = append(values, Value{Block: true})
				block = &values[len(values)-1]
			}
			if block.Text != "" {
				block.Text += "\n"
			}
			block.Text += strings.TrimPrefix(strings.TrimPrefix(l, "    |"), " ")
		case strings.HasPrefix(l, "    ") && strings.HasSuffix(l, ":"):
			values = append(values, Value{Key: strings.TrimSuffix(strings.TrimSpace(l), ":"), Block: true})
			block = &values[len(values)-1]
		}
	}
	return msg, values
}

// keyAt is how long the key is that s begins with, 0: none.
func keyAt(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '=' {
			return i
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.')) {
			return 0
		}
	}
	return 0
}

// oneLiners reads key=value key="a value" (quote).
func oneLiners(s string) []Value {
	var out []Value
	for s != "" {
		n := keyAt(s)
		if n == 0 { // the rest of a value without quotes, such as a list of arguments cut short
			word, rest, _ := strings.Cut(s, " ")
			if len(out) > 0 {
				out[len(out)-1].Text += " " + word
			}
			s = rest
			continue
		}
		key := s[:n]
		s = s[n+1:]
		var v string
		if strings.HasPrefix(s, `"`) {
			v, s, _ = strings.Cut(s[1:], `"`)
			s = strings.TrimPrefix(s, " ")
		} else {
			v, s, _ = strings.Cut(s, " ")
		}
		out = append(out, Value{Key: key, Text: v})
	}
	return out
}
