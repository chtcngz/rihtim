package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func shortAttention(t *testing.T, a attention, answers func(n int) ([]string, error)) {
	wasAttention, wasAnswers := stopAttention, silentAbout
	var n atomic.Int32
	stopAttention, silentAbout = a, func(context.Context, string) ([]string, error) { return answers(int(n.Add(1))) }
	t.Cleanup(func() { stopAttention, silentAbout = wasAttention, wasAnswers })
}

func TestWithAttention(t *testing.T) {
	gone := errors.New("no pipe")
	cases := map[string]struct {
		answers func(n int) ([]string, error)
		writes  bool // compose goes on writing
		ends    bool
		says    []string
		not     string
	}{
		"an engine that is gone":          {answers: func(int) ([]string, error) { return nil, gone }, ends: true, says: []string{"Docker does not answer, so the stop waits"}},
		"a container that is slow to end": {answers: func(int) ([]string, error) { return nil, nil }, not: "Docker"},
		"an engine that comes back": {answers: func(n int) ([]string, error) {
			if n < 4 {
				return nil, gone
			}
			return nil, nil
		}, says: []string{"Docker does not answer", "Docker answers again"}},
		"one that hangs on a container": {answers: func(int) ([]string, error) { return []string{"a-db-1"}, nil },
			says: []string{"Containers it says nothing about: a-db-1."}, not: "ends by itself"},
		"a stop that moves": {answers: func(int) ([]string, error) { return nil, gone }, writes: true, not: "Docker"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			shortAttention(t, attention{check: 10 * time.Millisecond, quiet: 150 * time.Millisecond, most: 300 * time.Millisecond}, c.answers)
			var out lockedBuffer
			err := withAttention(context.Background(), &out, "a", func(ctx context.Context, w io.Writer) error {
				end := time.After(time.Second)
				for {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-end:
						return nil
					case <-time.After(20 * time.Millisecond):
						if c.writes {
							fmt.Fprintln(w, " Container a-db-1 Stopping")
						}
					}
				}
			})
			var silent *stallError
			if c.ends != errors.As(err, &silent) || !c.ends && err != nil {
				t.Fatalf("err %v, want it ended: %v", err, c.ends)
			}
			if c.ends && !strings.HasPrefix(err.Error(), "Docker does not answer") {
				t.Errorf("the window knows it by its first words: %v", err)
			}
			for _, s := range c.says {
				if strings.Count(out.String(), s) != 1 {
					t.Errorf("want %q once in %q", s, out.String())
				}
			}
			if c.not != "" && strings.Contains(out.String(), c.not) {
				t.Errorf("%q in %q", c.not, out.String())
			}
		})
	}
}

// The developer's own cancel stays one.
func TestWithAttentionCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := withAttention(ctx, &lockedBuffer{}, "a", func(ctx context.Context, _ io.Writer) error { return ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Only a container without an answer in time is told; one that is gone has one.
func TestUnanswered(t *testing.T) {
	got := unanswered(context.Background(), []string{"web", "hangs", "gone"}, 100*time.Millisecond, func(ctx context.Context, name string) {
		if name == "hangs" {
			<-ctx.Done()
		}
	})
	if strings.Join(got, " ") != "hangs" {
		t.Errorf("got %v", got)
	}
	if got := someOf([]string{"a", "b", "c", "d", "e", "f", "g"}); got != "a, b, c, d, e +2" {
		t.Error(got)
	}
}

// With Docker: a container slow to end is not taken for an engine that hangs.
func TestE2EStopOfASlowContainer(t *testing.T) {
	project, image := e2eProject(t, "slowstop")
	wasAttention, asks := stopAttention, silentAbout
	var n atomic.Int32
	stopAttention = attention{check: 100 * time.Millisecond, quiet: 300 * time.Millisecond, most: time.Second}
	silentAbout = func(ctx context.Context, p string) ([]string, error) { n.Add(1); return asks(ctx, p) }
	t.Cleanup(func() { stopAttention, silentAbout = wasAttention, asks })
	root := t.TempDir()
	e2eWrite(t, root, "docker-compose.yml", fmt.Sprintf("services:\n  web:\n    image: %s\n    stop_signal: SIGWINCH\n    stop_grace_period: 4s\n", image))
	e2eWrite(t, root, "rihtim.yaml", fmt.Sprintf("project: %s\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  port: %s\n  image: %s\nswitch:\n  image: %s\n", project, freePort(t), image, image))
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out lockedBuffer
	if err := s.Up(ctx, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if err := s.Down(ctx, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if n.Load() == 0 {
		t.Error("the engine was never asked")
	}
	if strings.Contains(out.String(), "Docker does not answer") {
		t.Errorf("a slow container is told as Docker's silence:\n%s", out.String())
	}
}

// A docker that never comes back, as with a Docker Desktop that hangs: Stop the stack says so and
// ends, also where it hangs before docker compose is run.
func TestDownWithADockerThatHangs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for docker is a shell script")
	}
	real, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("no docker command")
	}
	// What the command does without the engine (docker compose config) goes on working.
	for name, hangs := range map[string]string{
		"before docker compose": "\"ps \"*",
		"docker compose down":   "*\" down \"*",
	} {
		t.Run(name, func(t *testing.T) {
			root, bin := t.TempDir(), t.TempDir()
			script := "#!/bin/sh\ncase \"$*\" in\n" + hangs + ") exec sleep 60;;\nesac\nexec " + real + " \"$@\"\n"
			e2eWrite(t, root, "docker-compose.yml", "services:\n  web:\n    image: alpine:3.20\n")
			e2eWrite(t, root, "rihtim.yaml", "project: silent\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  port: "+freePort(t)+"\n")
			s, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.Load(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			shortAttention(t, attention{check: 20 * time.Millisecond, quiet: 50 * time.Millisecond, most: 300 * time.Millisecond},
				func(int) ([]string, error) { return nil, errors.New("no answer") })
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var out lockedBuffer
			err = s.Down(ctx, &out)
			if err == nil || !strings.HasPrefix(err.Error(), "Docker does not answer") {
				t.Fatalf("err %v\n%s", err, out.String())
			}
			if !strings.Contains(out.String(), "so the stop waits for it") {
				t.Errorf("it waited silently: %q", out.String())
			}
		})
	}
}
