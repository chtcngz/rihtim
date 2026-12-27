package docker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A log of lines stamped by their number: line 1 is "000001 …".
func scanLines(texts ...string) logScan {
	return func(tail int, line func([]byte) bool) error {
		from := 0
		if tail > 0 {
			from = max(0, len(texts)-tail)
		}
		for i := from; i < len(texts); i++ {
			if !line([]byte(fmt.Sprintf("%06d %s", i+1, texts[i]))) {
				return nil
			}
		}
		return nil
	}
}

func numbered(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line %d", i+1)
	}
	return out
}

func TestSearchLog(t *testing.T) {
	log := []string{"Timeout=4711ms", "a", "b", "c", "\x1b[31mtime\x1b[0mout again", "d", "e", "ÇIKIŞ timeout", "f"}
	cases := []struct {
		name  string
		q     LogQuery
		want  []string
		read  int
		start bool
	}{
		{"any case, the first line too, colors aside", LogQuery{Text: "TIMEOUT"}, []string{"1", "", "5", "", "8"}, 9, true},
		{"only what is older than the caller's lines", LogQuery{Text: "timeout", Before: "000005"}, []string{"1"}, 4, true},
		{"only the last lines", LogQuery{Text: "timeout", Tail: 5}, []string{"5", "", "8"}, 5, false},
		{"the last lines, the caller's left out", LogQuery{Text: "timeout", Tail: 5, Before: "000008"}, []string{"5"}, 3, false},
		{"a tail longer than the log", LogQuery{Text: "4711", Tail: 50}, []string{"1"}, 9, true},
		{"lines around", LogQuery{Text: "again", Above: 2, Below: 1}, []string{"3", "4", "5", "6"}, 9, true},
		{"lines around that meet", LogQuery{Text: "timeout", Above: 1, Below: 1}, []string{"1", "2", "", "4", "5", "6", "7", "8", "9"}, 9, true},
		{"a regular expression", LogQuery{Text: `=\d+MS$`, Regex: true}, []string{"1"}, 9, true},
		{"letters past ASCII", LogQuery{Text: "çikiş"}, []string{"8"}, 9, true},
		{"nothing", LogQuery{Text: "nowhere"}, nil, 9, true},
	}
	for _, c := range cases {
		got, err := searchLog(scanLines(log...), c.q, 100, func(int) {})
		var at []string
		for _, l := range got.Lines {
			stamp, _, _ := strings.Cut(l, " ")
			at = append(at, strings.TrimLeft(stamp, "0"))
		}
		if err != nil || !reflect.DeepEqual(at, c.want) || got.Read != c.read || got.Start != c.start || got.Omitted != 0 {
			t.Errorf("%s: got %v (%+v), %v; want %v", c.name, at, got, err, c.want)
		}
	}
	if _, err := searchLog(scanLines(log...), LogQuery{Text: "(?=secret)", Regex: true}, 100, func(int) {}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("an expression Go does not know: %v, want an error without its text", err)
	}
	if got, err := searchLog(func(int, func([]byte) bool) error { return context.Canceled }, LogQuery{Text: "x"}, 1, nil); err != nil || len(got.Lines) > 0 {
		t.Errorf("a search that was stopped: %+v, %v", got, err)
	}
	failure := errors.New("no docker")
	if _, err := searchLog(func(int, func([]byte) bool) error { return failure }, LogQuery{Text: "x"}, 1, nil); err != failure {
		t.Errorf("got %v, want the error of reading the log", err)
	}
}

func TestSearchLogKeepsTheFirstAndTheLastMatches(t *testing.T) {
	for _, n := range []int{5, 6, 7, 20, 101} {
		told := 0
		got, err := searchLog(scanLines(numbered(n)...), LogQuery{Text: "line"}, 3, func(int) { told++ })
		if err != nil {
			t.Fatal(err)
		}
		kept := 0
		for _, l := range got.Lines {
			if l != "" {
				kept++
			}
		}
		if want := min(n, 6); kept != want || got.Omitted != n-want {
			t.Errorf("%d matches: %d given, %d left out", n, kept, got.Omitted)
		}
		if last := got.Lines[len(got.Lines)-1]; !strings.HasSuffix(last, fmt.Sprintf("line %d", n)) || !strings.HasSuffix(got.Lines[0], "line 1") {
			t.Errorf("%d matches: from %q to %q", n, got.Lines[0], last)
		}
		if got.Omitted > 0 && got.OmittedAt != 3 {
			t.Errorf("%d matches: left out at %d, want after the first 3", n, got.OmittedAt)
		}
	}
	told := 0
	if _, err := searchLog(scanLines(numbered(120000)...), LogQuery{Text: "nowhere"}, 3, func(int) { told++ }); err != nil || told != 2 {
		t.Errorf("told %d times how far it is, %v", told, err)
	}
}

func TestLogAround(t *testing.T) {
	cases := []struct {
		name          string
		at            string
		before, after int
		first, last   int
		start, end    bool
	}{
		{"in the middle, within the tail", "000090", 5, 5, 85, 94, false, false},
		{"farther back than the tail", "000030", 5, 5, 25, 34, false, false},
		{"the tail starts at it", "000081", 5, 5, 76, 85, false, false},
		{"the first line", "000001", 5, 5, 1, 5, true, false},
		{"near the start", "000003", 5, 5, 1, 7, true, false},
		{"near the end", "000098", 5, 5, 93, 100, false, true},
		{"the start of the log", "", 0, 7, 1, 7, true, false},
		{"only the lines above", "000050", 5, 0, 45, 49, false, false},
		{"only the ones from it on", "000050", 0, 5, 50, 54, false, false},
	}
	for _, c := range cases {
		got, err := logAround(scanLines(numbered(100)...), c.at, c.before, c.after, 20)
		if err != nil || len(got.Lines) == 0 {
			t.Errorf("%s: %+v, %v", c.name, got, err)
			continue
		}
		first, last := fmt.Sprintf("%06d line %d", c.first, c.first), fmt.Sprintf("%06d line %d", c.last, c.last)
		if got.Lines[0] != first || got.Lines[len(got.Lines)-1] != last || len(got.Lines) != c.last-c.first+1 || got.Start != c.start || got.End != c.end {
			t.Errorf("%s: %d lines from %q to %q, start %v, end %v", c.name, len(got.Lines), got.Lines[0], got.Lines[len(got.Lines)-1], got.Start, got.End)
		}
	}
	// Gone from the log meanwhile: what comes after it.
	got, err := logAround(func(tail int, line func([]byte) bool) error {
		for i := 50; i <= 60; i++ {
			if !line([]byte(fmt.Sprintf("%06d x", i))) {
				break
			}
		}
		return nil
	}, "000010", 5, 3, 0)
	if err != nil || !reflect.DeepEqual(got.Lines, []string{"000050 x", "000051 x", "000052 x"}) || !got.Start {
		t.Errorf("a line that is gone: %+v, %v", got, err)
	}
}

func TestByteLines(t *testing.T) {
	var got []string
	stopped := false
	w := &byteLines{line: func(b []byte) bool { got = append(got, string(b)); return len(got) < 4 }, stop: func() { stopped = true }}
	for _, p := range []string{"on", "e\r\ntwo\n", "\nfo", "ur\nfive\n"} {
		_, _ = w.Write([]byte(p))
	}
	if !reflect.DeepEqual(got, []string{"one", "two", "", "four"}) || !stopped {
		t.Errorf("got %q, stopped %v", got, stopped)
	}
}

func TestStampBefore(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"2026-12-10T17:11:29.921134500Z", "2026-12-10T17:11:29.921134600Z", true},
		{"2026-12-10T17:11:29.921134600Z", "2026-12-10T17:11:29.921134600Z", false},
		{"2026-12-10T17:11:29.9Z", "2026-12-10T17:11:29.921134600Z", true},
		{"2026-12-10T17:11:30Z", "2026-12-10T17:11:29.921134600Z", false},
	}
	for _, c := range cases {
		if got := stampBefore(c.a, c.b); got != c.want {
			t.Errorf("stampBefore(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestE2ESearchLog(t *testing.T) {
	if DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	const name = "rihtim-test-logsearch"
	rm := func() { _ = exec.Command("docker", "rm", "-f", name).Run() }
	rm()
	t.Cleanup(rm)
	script := `echo "payment.timeout=4711ms"; i=0; while [ $i -lt 3000 ]; do echo "order $i"; i=$((i+1)); done; echo "payment is slow" >&2`
	if out, err := exec.Command("docker", "run", "--name", name, "alpine:3.20", "sh", "-c", script).CombinedOutput(); err != nil {
		t.Skipf("no container: %v: %s", err, out[max(0, len(out)-300):])
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	got, err := SearchLog(ctx, name, LogQuery{Text: "PAYMENT"}, func(int) {})
	if err != nil || got.Read != 3002 || len(got.Lines) != 3 || !strings.HasSuffix(got.Lines[0], " payment.timeout=4711ms") {
		t.Fatalf("%+v, %v", got, err)
	}
	stamp, _, _ := strings.Cut(got.Lines[0], " ")
	part, err := LogAround(ctx, name, stamp, 10, 10)
	if err != nil || !part.Start || part.End || len(part.Lines) != 10 || part.Lines[0] != got.Lines[0] {
		t.Fatalf("%+v, %v", part, err)
	}
	cancel()
	if _, err := SearchLog(ctx, name, LogQuery{Text: "x"}, func(int) {}); err != nil {
		t.Errorf("stopped: %v", err)
	}
}
