package desktop

import (
	"errors"
	"strings"
	"testing"
)

// A container run with --rm goes as Docker stops: it is not one that failed to start.
func TestStartAgainWithoutTheOnesGone(t *testing.T) {
	var out strings.Builder
	var tried []string
	start := func(id string) error {
		tried = append(tried, id)
		switch id {
		case "gone":
			return errors.New("docker start gone: exit status 1: Error response from daemon: No such container: gone")
		case "bad":
			return errors.New("port is already allocated")
		}
		return nil
	}
	if err := startAll([]string{"web", "gone", "db"}, &out, start); err != nil {
		t.Errorf("%v", err)
	}
	// The oldest first.
	if got := strings.Join(tried, ","); got != "db,gone,web" {
		t.Error(got)
	}
	if err := startAll([]string{"web", "bad", "gone"}, &out, start); err == nil || !strings.Contains(err.Error(), "1 of 3") {
		t.Errorf("one that does not start: %v", err)
	}
}
