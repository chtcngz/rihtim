package stack

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestOlderLines(t *testing.T) {
	// A log of n lines: "1 x", "2 x", ...
	log := func(n int) []string {
		var lines []string
		for i := 1; i <= n; i++ {
			lines = append(lines, fmt.Sprintf("%d x", i))
		}
		return lines
	}
	cases := []struct {
		name         string
		size         int
		before       string
		newer, count int
		want         []string
		start        bool
	}{
		{"the page before the line", 10, "8", 3, 2, []string{"6 x", "7 x"}, false},
		{"the last page, not known to be it", 10, "3", 8, 2, []string{"1 x", "2 x"}, false},
		{"fewer than a page are left", 10, "3", 8, 5, []string{"1 x", "2 x"}, true},
		{"nothing is left", 10, "1", 10, 5, nil, true},
		{"lines logged since shorten the page", 12, "8", 3, 4, []string{"6 x", "7 x"}, false},
		{"so many logged since that the line is out of the tail", 100, "8", 3, 2, []string{"6 x", "7 x"}, false},
		{"the line is gone", 10, "99", 3, 2, nil, true},
		{"an empty log", 0, "1", 1, 2, nil, true},
	}
	for _, c := range cases {
		got, start, err := olderLines(c.before, c.newer, c.count, func(tail int) ([]string, error) {
			lines := log(c.size)
			return lines[max(0, len(lines)-tail):], nil
		})
		if err != nil || !reflect.DeepEqual(got, c.want) || start != c.start {
			t.Errorf("%s: got %v, %v, %v; want %v, %v", c.name, got, start, err, c.want, c.start)
		}
	}

	failure := errors.New("no docker")
	if _, _, err := olderLines("1", 1, 1, func(int) ([]string, error) { return nil, failure }); err != failure {
		t.Errorf("got %v, want the error of reading the log", err)
	}
}

func TestStampedLines(t *testing.T) {
	got := stampedLines("warning: ui: depends on x, which is off\n2026-12-10T17:11:29.921134500Z started\n2026-12-10T17:11:29.921134600Z \n")
	want := []string{"2026-12-10T17:11:29.921134500Z started", "2026-12-10T17:11:29.921134600Z "}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
