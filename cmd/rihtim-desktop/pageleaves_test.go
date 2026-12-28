package main

import (
	"context"
	"testing"
)

// A page loaded again (another language) left the log it followed running, one more each time.
func TestPageLeavesEndsItsLogs(t *testing.T) {
	a := &App{logs: map[string]context.CancelFunc{}}
	var logs []context.Context
	for _, id := range []string{"log-1", "dk-1"} {
		ctx, cancel := context.WithCancel(context.Background())
		a.logs[id] = cancel
		logs = append(logs, ctx)
	}
	a.PageLeaves()
	for i, ctx := range logs {
		if ctx.Err() == nil {
			t.Errorf("log %d still runs", i)
		}
	}
	if len(a.logs) != 0 {
		t.Errorf("%d logs are still kept", len(a.logs))
	}
}
