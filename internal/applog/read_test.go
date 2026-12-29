package applog

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type asIs struct{}

func (asIs) Text(s string) string     { return s }
func (asIs) Value(_, v string) string { return v }

// What is written is read back: the message, the values, a text of several lines.
func TestReadGivesBackWhatWasWritten(t *testing.T) {
	dir := t.TempDir()
	if err := Open(dir, "x", asIs{}); err != nil {
		t.Fatal(err)
	}
	For("task").Info("done: all", "title", "Pull the images", "ms", 12, "empty", "")
	For("docker").Error("failed", "err", errors.New("exit status 1"), "output", "one\n\n  two: 3\n    key:\nlast")
	Close()

	got := new(Reader).Read(dir, "x", "not-there")
	if len(got) != 2 {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	if g := got[0]; g.Level != "INFO" || g.Part != "task" || g.Program != "x" || time.Since(g.At) > time.Minute {
		t.Errorf("head: %+v", g)
	}
	msg, values := got[0].Split()
	if want := []Value{{Key: "title", Text: "Pull the images"}, {Key: "ms", Text: "12"}, {Key: "empty"}}; msg != "done: all" || !reflect.DeepEqual(values, want) {
		t.Errorf("%q %+v", msg, values)
	}
	msg, values = got[1].Split()
	if want := []Value{{Key: "err", Text: "exit status 1"}, {Key: "output", Text: "one\n\n  two: 3\n    key:\nlast", Block: true}}; msg != "failed" || !reflect.DeepEqual(values, want) {
		t.Errorf("%q %+v", msg, values)
	}
}

// The programs' logs, their older files and their crashes are one log, in the order of time.
func TestReadJoinsFilesAndPrograms(t *testing.T) {
	dir := t.TempDir()
	stamp := func(s string) string {
		at, err := time.ParseInLocation("20060102-150405", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return at.Format(TimeForm)
	}
	for name, text := range map[string]string{
		"a.1.log":                     stamp("20261229-100000") + " INFO  app: first\n",
		"a.log":                       "the rest of nothing\n" + stamp("20261229-100300") + " WARN  docker: third again=4\n" + stamp("20261229-100500") + " INFO  app: cut sho",
		"b.log":                       stamp("20261229-100100") + " INFO  app: second\n",
		"a-crash-20261229-100400.log": "panic: x\n\ngoroutine 1 [running]:\nmain.main()\n\ngoroutine 2 [select]:\nother()\n",
		"a-crash-odd.log":             "?",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	for _, e := range new(Reader).Read(dir, "a", "b") {
		msg, _ := e.Split()
		seen = append(seen, e.Program+" "+e.Part+" "+msg)
	}
	want := "a app first|b app second|a docker third|a crash the program crashed|a app cut sho"
	if got := strings.Join(seen, "|"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// What is kept of a file is not older than the file.
func TestReaderSeesNewLines(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.log")
	line := time.Now().Format(TimeForm) + " INFO  app: started\n"
	var r Reader
	for n := 1; n < 4; n++ {
		if err := os.WriteFile(p, []byte(strings.Repeat(line, n)), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := len(r.Read(dir, "a")); got != n {
			t.Errorf("%d entries, want %d", got, n)
		}
	}
	r.forget()
	if got := len(r.Read(dir, "a")); got != 3 {
		t.Errorf("%d entries after it was let go", got)
	}
}

func BenchmarkRead(b *testing.B) {
	dir := b.TempDir()
	line := "2026-12-29 10:00:00.000 +03:00 INFO  window: click what=\"button view:docker\"\n2026-12-29 10:00:00.100 +03:00 WARN  docker: failed service=service-3f9a1 err=\"dial tcp: refused\"\n    output:\n    | one line of it\n    | another line\n"
	full := strings.Repeat(line, fileLimit/len(line))
	for _, n := range []string{"a", "b", "c"} {
		for _, p := range []string{n + ".log", n + ".1.log", n + ".2.log", n + ".3.log"} {
			if err := os.WriteFile(filepath.Join(dir, p), []byte(full), 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	var r Reader
	b.Run("first", func(b *testing.B) {
		for b.Loop() {
			r.forget()
			r.Read(dir, "a", "b", "c")
		}
	})
	b.Run("a new line", func(b *testing.B) { // in one of the files
		for b.Loop() {
			f, err := os.OpenFile(filepath.Join(dir, "a.log"), os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				b.Fatal(err)
			}
			_, _ = f.WriteString(line)
			_ = f.Close()
			r.Read(dir, "a", "b", "c")
		}
	})
}
