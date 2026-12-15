package docker

import (
	"testing"
	"time"
)

func TestCrashLoopAndGaveUp(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name       string
		state      string
		ins        ContainerInspectSummary
		loop, fail bool
	}{
		{"restarting", "restarting", ContainerInspectSummary{Restarting: true, RestartCount: 2, ExitCode: 1}, true, false},
		{"up again moments after many restarts", "running", ContainerInspectSummary{Running: true, RestartCount: 4, StartedAt: now.Add(-time.Minute)}, true, false},
		{"up for long after restarts", "running", ContainerInspectSummary{Running: true, RestartCount: 4, StartedAt: now.Add(-time.Hour)}, false, false},
		{"on-failure:5 gave up", "exited", ContainerInspectSummary{RestartCount: 5, ExitCode: 1}, false, true},
		{"crashed once, no restart policy", "exited", ContainerInspectSummary{ExitCode: 1}, false, false},
		{"stopped by docker stop after restarts", "exited", ContainerInspectSummary{RestartCount: 3, ExitCode: 143}, false, false},
		{"stopped when Docker restarted", "exited", ContainerInspectSummary{RestartCount: 2, ExitCode: 255}, false, false},
		{"a job that finished", "exited", ContainerInspectSummary{RestartCount: 1, ExitCode: 0}, false, false},
	}
	for _, c := range cases {
		if got := isCrashLoop(c.state, c.ins); got != c.loop {
			t.Errorf("%s: isCrashLoop = %v, want %v", c.name, got, c.loop)
		}
		if got := gaveUp(c.state, c.ins); got != c.fail {
			t.Errorf("%s: gaveUp = %v, want %v", c.name, got, c.fail)
		}
	}
}
