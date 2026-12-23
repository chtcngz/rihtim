package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/stack"
)

func stopStartApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("project: shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &App{ctx: context.Background(), tasks: map[string]*task{}, stack: &stack.Stack{Root: root}}
}

// hang is a start that only ends when it is cancelled, and takes a moment for it.
func hang(running chan<- bool, ended *bool) func(context.Context, *stack.Stack, *eventWriter) error {
	return func(ctx context.Context, _ *stack.Stack, _ *eventWriter) error {
		close(running)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		*ended = true
		return errors.New("killed")
	}
}

func (a *App) waitTask(t *testing.T, id string) task {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for _, x := range a.Tasks() {
			if x.ID == id && !x.Running {
				return x
			}
		}
	}
	t.Fatalf("task %s does not end", id)
	return task{}
}

// Stop ends the start that hangs, waits for its end, and only then stops the stack.
func TestStopEndsAStartThatHangs(t *testing.T) {
	for name, c := range map[string]struct{ start, startOf, stop, stopOf string }{
		"the stack's start":                 {"Start the stack", "*", "Stop the stack", "*"},
		"a service's start, by Stop all":    {"Start web", "web", "Stop the stack", "*"},
		"a service's start, by its own":     {"Start web", "web", "Stop web", "web"},
		"an update that is starting things": {"Update the built services", "*", "Stop the stack", "*"},
	} {
		t.Run(name, func(t *testing.T) {
			a := stopStartApp(t)
			ended := false
			running := make(chan bool)
			started, err := a.start(c.start, c.startOf, true, hang(running, &ended))
			if err != nil {
				t.Fatal(err)
			}
			<-running
			if _, err := a.start("Restart "+c.startOf, c.startOf, false, nil); err == nil {
				t.Error("another start runs beside it")
			}
			after := false
			id, err := a.startOn(c.stop, c.stopOf, false, true, func(context.Context, *stack.Stack, *eventWriter) error {
				after = ended
				return nil
			})
			if err != nil {
				t.Fatalf("Stop is refused: %v", err)
			}
			if done := a.waitTask(t, id); done.Error != "" || !after {
				t.Errorf("stop: %q, ran after the start ended: %v", done.Error, after)
			}
			if done := a.waitTask(t, started); done.Error != "cancelled" || !done.quiet {
				t.Errorf("start: %q, quiet %v", done.Error, done.quiet)
			}
		})
	}
}

// What Stop must not end refuses it, as before.
func TestStopIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		title, of, stopOf string
		elsewhere         bool
	}{
		"data being deleted":              {title: "Reset the stack and start it (data deleted)", of: "*", stopOf: "*"},
		"a stop under way":                {title: "Stop the stack", of: "*", stopOf: "*"},
		"another workspace's start":       {title: "Start the stack", of: "*", stopOf: "*", elsewhere: true},
		"one service, the stack's start":  {title: "Start the stack", of: "*", stopOf: "web"},
		"one service, its data's deleted": {title: "Reset web (data deleted)", of: "web", stopOf: "web"},
	} {
		t.Run(name, func(t *testing.T) {
			a := stopStartApp(t)
			ended := false
			id, err := a.start(c.title, c.of, false, hang(make(chan bool), &ended))
			if err != nil {
				t.Fatal(err)
			}
			if c.elsewhere {
				a.mu.Lock()
				a.stack = &stack.Stack{Root: t.TempDir()}
				a.mu.Unlock()
			}
			if _, err := a.startOn("Stop "+c.stopOf, c.stopOf, false, true, nil); err == nil {
				t.Error("Stop is not refused")
			}
			if _, yields := a.stackTask(); yields != (c.stopOf == "web" && c.of == "*") {
				t.Errorf("the tray offers Stop all: %v", yields)
			}
			a.CancelTask(id)
			a.waitTask(t, id)
		})
	}
}
