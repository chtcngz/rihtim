package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/chtcngz/rihtim/internal/stack"
)

// What an operation says it will do stays with its task, also after it ended: a window loaded
// later still draws it.
func TestATaskKeepsItsPlan(t *testing.T) {
	a := stopStartApp(t)
	id, err := a.start("Start the stack", "*", false, func(_ context.Context, _ *stack.Stack, out *eventWriter) error {
		var to stack.Planner = out
		to.Plan(stack.Plan{Project: "shop", Services: []stack.PlanService{{Name: "db"}}})
		to.Plan(stack.Plan{Images: []string{"redis:7"}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := a.waitTask(t, id).Plan
	want := &stack.Plan{Project: "shop", Images: []string{"redis:7"}, Services: []stack.PlanService{{Name: "db"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// The window tells a failure from task:done, so there is no notice of it beside that.
func TestAFailureIsToldOnce(t *testing.T) {
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	var told []string
	eventsEmit = func(_ context.Context, name string, _ ...any) { told = append(told, name) }
	a := stopStartApp(t)
	a.ctx = context.WithValue(context.Background(), "events", true) //nolint:staticcheck // Wails' own key
	a.tellEnd(task{Title: "Start web", Notify: true, Error: "exit status 1"})
	if len(told) != 0 {
		t.Fatalf("a failure: %v", told)
	}
	a.tellEnd(task{Title: "Start web", Notify: true})
	if !reflect.DeepEqual(told, []string{"notice"}) {
		t.Fatalf("a success: %v", told)
	}
}
