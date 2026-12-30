// Package agent runs in the WSL distribution of Rıhtım's own Docker engine: it starts dockerd, keeps
// why it ended, starts it again, and carries connections for the helper on Windows (internal/ownengine).
package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// States of the engine.
const (
	Starting = "starting"
	Running  = "running"
	Stopped  = "stopped" // asked for
	Failed   = "failed"  // it is not tried again by itself
)

// Crash is one time dockerd ended without being asked to.
type Crash struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	Lines  []string  `json:"lines"` // the last it said
}

type Status struct {
	State string    `json:"state"`
	Since time.Time `json:"since"`
	// Why it does not run, or why it ended last.
	Reason  string  `json:"reason,omitempty"`
	Crashes []Crash `json:"crashes,omitempty"`
	// Its disk could not be written, and Linux lets nobody write to it from then on.
	ReadOnly bool `json:"readOnly,omitempty"`
	// How much of it is taken, in bytes.
	Used int64 `json:"used,omitempty"`
}

const (
	keepCrashes = 10
	lastLines   = 12
	logLimit    = 20 << 20
)

// Supervisor keeps one program running.
type Supervisor struct {
	// Command gives the program to run; its output goes to the file Log.
	Command func() *exec.Cmd
	Log     string
	// Ready tells whether it answers.
	Ready func() bool
	// Clean ends what a crashed one left running, before it is started again. May be nil.
	Clean func()
	// Pauses between a crash and the next start; after the last one it is not tried again.
	Pauses []time.Duration
	// Healthy is how long it has to run for its earlier crashes not to count.
	Healthy time.Duration
	// StopTimeout is how long it is waited for once it was asked to end.
	StopTimeout time.Duration

	mu     sync.Mutex
	status Status
	cancel context.CancelFunc
	ended  chan struct{} // of the run under way
}

func (s *Supervisor) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Crashes = append([]Crash(nil), st.Crashes...)
	return st
}

func (s *Supervisor) set(state, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != state {
		s.status.Since = time.Now()
	}
	s.status.State = state
	if reason != "" || state == Running {
		s.status.Reason = reason
	}
}

// Start has it run; nothing changes where it does already.
func (s *Supervisor) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.ended = cancel, make(chan struct{})
	s.status.State, s.status.Since, s.status.Reason = Starting, time.Now(), ""
	go s.keep(ctx, s.ended)
}

// Stop ends it and returns once it has.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	cancel, ended := s.cancel, s.ended
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-ended
	}
	s.set(Stopped, "")
}

func (s *Supervisor) keep(ctx context.Context, ended chan struct{}) {
	defer func() {
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
		close(ended)
	}()
	for failed := 0; ; {
		s.set(Starting, "")
		began := time.Now()
		reason, lines := s.once(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > s.Healthy {
			failed = 0
		}
		s.mu.Lock()
		s.status.Crashes = append(s.status.Crashes, Crash{time.Now(), reason, lines})
		if n := len(s.status.Crashes); n > keepCrashes {
			s.status.Crashes = s.status.Crashes[n-keepCrashes:]
		}
		s.mu.Unlock()
		if failed == len(s.Pauses) {
			s.set(Failed, reason)
			return
		}
		s.set(Starting, reason)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Pauses[failed]):
		}
		if s.Clean != nil {
			s.Clean()
		}
		failed++
	}
}

// once runs it until it ends, and tells why it did.
func (s *Supervisor) once(ctx context.Context) (string, []string) {
	// A file, not a pipe: containerd, which dockerd starts, outlives it and keeps writing there.
	f, err := openLog(s.Log)
	if err != nil {
		return err.Error(), nil
	}
	defer f.Close()
	from, _ := f.Seek(0, 2)
	cmd := s.Command()
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return err.Error(), nil
	}
	gone, told := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(told)
		for !s.Ready() {
			select {
			case <-gone:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
		select {
		case <-gone:
		default:
			s.set(Running, "")
		}
	}()
	go func() {
		select {
		case <-gone:
			return
		case <-ctx.Done():
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-gone:
		case <-time.After(s.StopTimeout):
			_ = cmd.Process.Kill()
		}
	}()
	err = cmd.Wait()
	close(gone)
	<-told // or it would say that it runs after it ended
	lines := tail(s.Log, from, lastLines)
	return why(err, lines), lines
}

func openLog(path string) (*os.File, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > logLimit {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

// tail is the last n lines written after from.
func tail(path string, from int64, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	end, err := f.Seek(0, 2)
	if err != nil {
		return nil
	}
	from = max(from, end-256<<10)
	b := make([]byte, end-from)
	k, _ := f.ReadAt(b, from)
	lines := strings.Split(strings.TrimSpace(string(b[:k])), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines[max(0, len(lines)-n):]
}

// why picks what tells most from its last lines: what dockerd gives up with is a line of its own,
// without a level.
func why(err error, lines []string) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) && !exit.Exited() {
		return "it was ended from outside (" + exit.String() + ")"
	}
	last := ""
	for _, l := range lines {
		if _, m, ok := strings.Cut(l, "failed to start daemon: "); ok {
			return strings.TrimSpace(m)
		}
		if strings.HasPrefix(l, "unable to configure the Docker daemon") {
			return l
		}
		if strings.Contains(l, "level=fatal") || strings.Contains(l, "level=error") {
			last = message(l)
		}
	}
	if last == "" && len(lines) > 0 {
		last = message(lines[len(lines)-1])
	}
	if last == "" {
		return fmt.Sprintf("it ended without a word (%v)", err)
	}
	return last
}

// message is the msg of one of dockerd's lines (time="…" level=error msg="…" error="…").
func message(line string) string {
	_, m, ok := strings.Cut(line, `msg="`)
	if !ok {
		return strings.TrimSpace(line)
	}
	for i := 0; i < len(m); i++ {
		if m[i] == '\\' {
			i++
		} else if m[i] == '"' {
			return strings.ReplaceAll(m[:i], `\"`, `"`)
		}
	}
	return m
}
