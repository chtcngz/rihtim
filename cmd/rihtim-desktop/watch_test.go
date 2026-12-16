package main

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/stack"
)

func TestPauseNotifications(t *testing.T) {
	status := func(where string) map[string]stack.ServiceStatus {
		return map[string]stack.ServiceStatus{"worker": {Name: "worker", Label: "worker", Where: where}}
	}
	running, paused := status(stack.WhereDocker), status(stack.WherePaused)
	for want, got := range map[string][]change{
		"worker paused":  changes(running, paused),
		"worker resumed": changes(paused, running),
	} {
		if len(got) != 1 || got[0].title != want {
			t.Errorf("want %q, got %+v", want, got)
		}
	}
	if got := changes(paused, paused); len(got) != 0 {
		t.Errorf("duplicate notification: %+v", got)
	}
}
