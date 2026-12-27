//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func keeper(t *testing.T, script string) *Supervisor {
	dir := t.TempDir()
	s := &Supervisor{
		Command: func() *exec.Cmd {
			c := exec.Command("sh", "-c", script)
			c.Dir = dir
			return c
		},
		Log:         filepath.Join(dir, "log"),
		Ready:       func() bool { _, err := os.Stat(filepath.Join(dir, "up")); return err == nil },
		Pauses:      []time.Duration{time.Millisecond, time.Millisecond},
		Healthy:     time.Hour,
		StopTimeout: 5 * time.Second,
	}
	t.Cleanup(s.Stop)
	return s
}

func until(t *testing.T, s *Supervisor, state string) Status {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if st := s.Status(); st.State == state {
			return st
		}
	}
	t.Fatalf("not %s: %+v", state, s.Status())
	return Status{}
}

func TestRunsAndStops(t *testing.T) {
	s := keeper(t, `trap 'echo bye; exit 0' TERM; touch up; while :; do sleep 0.02; done`)
	s.Start()
	s.Start() // one is enough
	if st := until(t, s, Running); len(st.Crashes) != 0 {
		t.Errorf("%+v", st)
	}
	s.Stop()
	if st := s.Status(); st.State != Stopped || len(st.Crashes) != 0 {
		t.Errorf("an asked stop is no crash: %+v", st)
	}
	if b, _ := os.ReadFile(s.Log); !strings.Contains(string(b), "bye") {
		t.Error("it was not asked to end:", string(b))
	}
	s.Start()
	until(t, s, Running)
}

// One that cannot start is tried a few times, then left, with its reason.
func TestGivesUpAndTellsWhy(t *testing.T) {
	s := keeper(t, `echo 'time="x" level=info msg="Starting up"'; echo 'failed to start daemon: no space left on device'; exit 1`)
	s.Start()
	st := until(t, s, Failed)
	if st.Reason != "no space left on device" || len(st.Crashes) != 3 || len(st.Crashes[0].Lines) != 2 {
		t.Errorf("%+v", st)
	}
	s.Start() // asked again, it is tried again
	until(t, s, Failed)
	if n := len(s.Status().Crashes); n != 6 {
		t.Errorf("%d crashes", n)
	}
}

func TestComesBackAfterACrash(t *testing.T) {
	s := keeper(t, `if [ -e once ]; then touch up; exec sleep 100; fi; echo $$ >once; exec sleep 100`)
	s.Pauses = []time.Duration{time.Millisecond}
	cleaned := 0
	s.Clean = func() { cleaned++ }
	s.Healthy = 0 // each run counts as a good one: it never gives up
	s.Start()
	pid := 0
	for end := time.Now().Add(5 * time.Second); pid == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(s.Log), "once"))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	p, err := os.FindProcess(pid)
	if err != nil || pid == 0 {
		t.Fatal(pid, err)
	}
	_ = p.Kill()
	st := until(t, s, Running)
	if len(st.Crashes) != 1 || !strings.Contains(st.Crashes[0].Reason, "killed") {
		t.Errorf("%+v", st)
	}
	if cleaned != 1 {
		t.Error("what it left was ended", cleaned, "times")
	}
	if st.Reason != "" {
		t.Error("it runs, and still has a reason:", st.Reason)
	}
}

func TestStopDoesNotWaitForever(t *testing.T) {
	s := keeper(t, `trap '' TERM; touch up; while :; do sleep 0.02; done`)
	s.StopTimeout = 50 * time.Millisecond
	s.Start()
	until(t, s, Running)
	done := make(chan bool)
	go func() { s.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it waits")
	}
}

func TestWhy(t *testing.T) {
	exit := exec.Command("sh", "-c", "exit 1").Run()
	cases := map[string]string{
		`time="t" level=error msg="cannot open \"x\"" error="y"`:                                         `cannot open "x"`,
		"level=error msg=\"first\"\ntime=\"t\" level=info msg=\"later\"":                                 "first",
		"unable to configure the Docker daemon with file /etc/docker/daemon.json: invalid character 'b'": "unable to configure the Docker daemon with file /etc/docker/daemon.json: invalid character 'b'",
		"dockerd: something": "dockerd: something",
		"":                   "it ended without a word (exit status 1)",
	}
	for in, want := range cases {
		var lines []string
		if in != "" {
			lines = strings.Split(in, "\n")
		}
		if got := why(exit, lines); got != want {
			t.Errorf("why(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLogIsPutAsideWhenLarge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, logLimit+1); err != nil {
		t.Fatal(err)
	}
	f, err := openLog(p)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if st, _ := os.Stat(p); st.Size() != 0 {
		t.Error("still", st.Size())
	}
}
