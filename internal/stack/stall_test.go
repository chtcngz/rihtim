package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func shortPatience(t *testing.T, p patience) {
	was := startPatience
	startPatience = p
	t.Cleanup(func() { startPatience = was })
}

func TestWaitWatchReadsWhatComposeWaitsFor(t *testing.T) {
	var out lockedBuffer
	w := newWaitWatch(&out)
	step := func(text, want string) {
		t.Helper()
		fmt.Fprint(w, text)
		if names, _ := w.now(); strings.Join(names, " ") != want {
			t.Errorf("after %q it waits for %v, want %q", text, names, want)
		}
	}
	step(" Image big Pulling \n Container a-db-1 Creating \n", "")
	step(" Container a-db-1  Sta", "")
	step("rting\n", "a-db-1")
	step(" Container a-db-1 Started \r\n", "")
	step(" Container a-db-1 Waiting \n Container a-job-1 Waiting \n", "a-db-1 a-job-1")
	step(" Container a-db-1 Healthy \n", "a-job-1")
	step(" Container a-job-1 Exited \n", "")
	if !strings.Contains(out.String(), "a-db-1  Starting\n") {
		t.Errorf("the output is changed: %q", out.String())
	}
}

// What a start waits for decides whether it is ended.
func TestWithPatience(t *testing.T) {
	const wait = " Container a-db-1 Waiting \n"
	limits := patience{check: 10 * time.Millisecond, tell: 30 * time.Millisecond, quiet: 200 * time.Millisecond, most: time.Hour}
	silent := func(int) (waited, error) { return waited{status: "running"}, nil }
	logging := func(n int) (waited, error) { return waited{status: "running", log: fmt.Sprint(n)}, nil }
	cases := map[string]struct {
		output string
		look   func(n int) (waited, error)
		most   time.Duration
		ends   string // in the error; "" when the start is left to go on
	}{
		"a job that says nothing":     {wait, silent, 0, "has not finished"},
		"an unhealthy one":            {wait, func(int) (waited, error) { return waited{status: "running", health: "starting"}, nil }, 0, "healthcheck"},
		"one that restarts and logs":  {wait, func(n int) (waited, error) { return waited{status: "running", restarts: n, log: fmt.Sprint(n)}, nil }, 0, "keeps restarting"},
		"Docker does not answer":      {wait, func(int) (waited, error) { return waited{}, errors.New("no") }, 0, "Docker does not answer"},
		"a job that writes its log":   {wait, logging, 0, ""},
		"but not for ever":            {wait, logging, 300 * time.Millisecond, "has not finished"},
		"its start_period is longer":  {wait, func(int) (waited, error) { return waited{status: "running", grace: time.Hour}, nil }, 0, ""},
		"a silent pull":               {" Image big Pulling \n", silent, 0, ""},
		"a wait that ended, then ups": {wait + " Container a-db-1 Healthy \n", silent, 0, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := limits
			if c.most > 0 {
				p.most = c.most
			}
			shortPatience(t, p)
			was, n := lookAt, 0
			lookAt = func(context.Context, string) (waited, error) { n++; return c.look(n) }
			t.Cleanup(func() { lookAt = was })
			var out lockedBuffer
			err := withPatience(context.Background(), &out, func(ctx context.Context, w io.Writer) error {
				fmt.Fprint(w, c.output)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(800 * time.Millisecond):
					return nil
				}
			})
			var stalled *stallError
			switch {
			case c.ends == "" && err != nil:
				t.Fatalf("it was ended: %v", err)
			case c.ends != "" && (!errors.As(err, &stalled) || !strings.Contains(err.Error(), c.ends) || !strings.Contains(err.Error(), "a-db-1")):
				t.Fatalf("err %v, want one that says %q", err, c.ends)
			case c.ends != "" && !strings.Contains(out.String(), "Still waiting"):
				t.Errorf("nothing said while it waits: %q", out.String())
			}
		})
	}
}

// The developer's own cancel is not taken for a start that waited too long.
func TestWithPatienceCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := withPatience(ctx, &lockedBuffer{}, func(ctx context.Context, _ io.Writer) error { return ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// With Docker: a job that never ends holds its dependents. The start ends by itself, says what it
// waited for and leaves what runs; the stack can be stopped after it.
func TestE2EStartThatHangsEnds(t *testing.T) {
	project, image := e2eProject(t, "stall")
	shortPatience(t, patience{check: 200 * time.Millisecond, tell: time.Second, quiet: 3 * time.Second, most: time.Minute})
	root := t.TempDir()
	e2eWrite(t, root, "docker-compose.yml", fmt.Sprintf(`services:
  job:
    image: %[1]s
  free:
    image: %[1]s
  web:
    image: %[1]s
    depends_on:
      job: {condition: service_completed_successfully}
`, image))
	e2eWrite(t, root, "rihtim.yaml", fmt.Sprintf("project: %s\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  port: %s\n  image: %s\nswitch:\n  image: %s\n", project, freePort(t), image, image))
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out lockedBuffer
	err = s.Up(ctx, &out)
	if err == nil || !strings.Contains(err.Error(), project+"-job-1 (it has not finished yet)") {
		t.Fatalf("err %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Still waiting: "+project+"-job-1") {
		t.Errorf("the output does not say what it waits for:\n%s", out.String())
	}
	state := func(service string) string {
		b, _ := exec.Command("docker", "inspect", "-f", "{{.State.Status}}", project+"-"+service+"-1").Output()
		return strings.TrimSpace(string(b))
	}
	if state("job") != "running" || state("free") != "running" || state("web") != "created" {
		t.Errorf("job %s, free %s, web %s", state("job"), state("free"), state("web"))
	}
}
