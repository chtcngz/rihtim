package stack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
)

// Docker Desktop drops the engine's connection while it restarts its VM (after a file share is
// added, an update, Resource Saver waking up) or while it holds a container's create for its file
// sharing question: docker compose then stops with "error during connect … EOF" and the services it
// had not created yet stay down. Such a start is tried again once Docker answers.
const (
	composeAttempts = 3
	// How long a retry waits for Docker to answer again: a restart of Docker Desktop's VM.
	dockerWait = 3 * time.Minute
)

// Words of docker compose's output when the engine's connection broke, not the project.
var connectionLost = []string{
	"error during connect",
	"cannot connect to the docker daemon",
	"is the docker daemon running",
	"connection reset by peer",
	"broken pipe",
	"all pipe instances are busy",
	"unexpected eof",
	"request canceled while waiting for connection",
}

// Words of a bind mount Docker Desktop does not share (macOS, Hyper-V, file sharing declined).
var mountDenied = []string{
	"mounts denied",
	"is not shared from the host",
	"file sharing",
	"filesharing",
	"drive has not been shared",
}

// buildSpokePlainly tells whether docker compose's build step spoke plain HTTP to an engine that takes
// TLS alone (one at tcp://…:2376): the rest of compose reaches it, and the same build may pass when it
// is run again.
func buildSpokePlainly(output string) bool {
	return strings.Contains(strings.ToLower(output), "client sent an http request to an https server")
}

// buildxOld tells whether compose refused to build because buildx is older than what it asks for.
func buildxOld(output string) bool {
	return strings.Contains(strings.ToLower(output), "requires buildx")
}

// buildError adds to a failed build what can be done about it, where it is not the project's fault.
func buildError(err error, output string) error {
	switch {
	case buildSpokePlainly(output):
		return errors.Join(err, errBuildPlain)
	case buildxOld(output):
		return errors.Join(err, errors.New(docker.BuildxHowTo()))
	}
	return err
}

// building runs a compose build, once more where its first try spoke plainly to the engine.
func building(ctx context.Context, out io.Writer, run func(out io.Writer) error) error {
	for attempt := 1; ; attempt++ {
		tail := &tailWriter{out: out, max: 16 << 10}
		err := run(tail)
		if err == nil {
			return nil
		}
		text := tail.String() + "\n" + err.Error()
		if attempt == 1 && ctx.Err() == nil && buildSpokePlainly(text) {
			fmt.Fprintln(out, buildAgain)
			continue
		}
		return buildError(err, text)
	}
}

const buildAgain = "\nThe build step spoke to Docker without encryption: trying once more."

var errBuildPlain = errors.New("this is not the project's fault: Docker's address takes only encrypted connections (TLS), and docker compose's build step spoke to it without. " +
	"Try again; if it stays, update docker compose and docker buildx, or build the image with docker build")

// ConnectionLost tells whether docker's output says the engine's connection broke.
func ConnectionLost(output string) bool {
	o := strings.ToLower(output)
	for _, w := range connectionLost {
		if strings.Contains(o, w) {
			return true
		}
	}
	for _, line := range strings.Split(o, "\n") {
		line = strings.TrimSpace(line)
		// "Post http://…/containers/create…: EOF": the connection closed under the request.
		if strings.HasSuffix(line, ": eof") {
			return true
		}
		// The engine's named pipe is gone (Windows): Docker Desktop stopped or restarts.
		if strings.Contains(line, "pipe") && strings.Contains(line, "the system cannot find the file specified") {
			return true
		}
	}
	return false
}

// MountDenied tells whether docker's output says Docker Desktop does not share a mounted folder.
func MountDenied(output string) bool {
	o := strings.ToLower(output)
	for _, w := range mountDenied {
		if strings.Contains(o, w) {
			return true
		}
	}
	return false
}

// tailWriter keeps the last bytes written through it, for the error's words.
type tailWriter struct {
	mu  sync.Mutex
	out io.Writer
	buf bytes.Buffer
	max int
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.buf.Write(p)
	if over := t.buf.Len() - t.max; over > 0 {
		t.buf.Next(over)
	}
	t.mu.Unlock()
	return t.out.Write(p)
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

// WaitForDocker waits until Docker answers, at most d; it says each step to out.
func WaitForDocker(ctx context.Context, out io.Writer, d time.Duration) error {
	deadline := time.Now().Add(d)
	said := false
	for {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := CheckDocker(check)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return err
		}
		if !said {
			fmt.Fprintln(out, "Waiting for Docker to answer again (Docker Desktop restarting, or asking about file sharing)…")
			said = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// composeRetrying runs a compose command that starts containers (up, create): when Docker's
// connection breaks under it, it waits for Docker and runs it again, one container at a time, since
// what was created already is kept and compose carries on from there.
func (s *Stack) composeRetrying(ctx context.Context, c *config.Config, out io.Writer, run func(out io.Writer, env []string) error) error {
	var err error
	for attempt := 1; attempt <= composeAttempts; attempt++ {
		tail := &tailWriter{out: out, max: 16 << 10}
		var env []string
		if attempt > 1 {
			// Docker Desktop copes better with one create at a time after a restart.
			env = []string{"COMPOSE_PARALLEL_LIMIT=1"}
		}
		err = run(tail, env)
		if err == nil {
			return nil
		}
		var stalled *stallError
		if errors.As(err, &stalled) {
			return err
		}
		text := tail.String() + "\n" + err.Error()
		if MountDenied(text) {
			return mountError(c, err)
		}
		if ctx.Err() == nil && attempt == 1 && buildSpokePlainly(text) {
			fmt.Fprintln(out, buildAgain)
			continue
		}
		if ctx.Err() != nil || !ConnectionLost(text) || attempt == composeAttempts {
			err = buildError(err, text)
			break
		}
		fmt.Fprintf(out, "\nDocker's connection broke (attempt %d of %d).\n", attempt, composeAttempts)
		if werr := WaitForDocker(ctx, out, dockerWait); werr != nil {
			return fmt.Errorf("Docker did not answer again: %w", werr)
		}
		fmt.Fprintln(out, "Docker answers: starting again; containers created already are kept.")
	}
	if err != nil && ConnectionLost(err.Error()) {
		return fmt.Errorf("%w\nDocker Desktop dropped the connection: if it asked about file sharing, allow it (or add %s under Settings → Resources → File sharing), then Start all again", err, s.Root)
	}
	return err
}

func mountError(c *config.Config, err error) error {
	return errors.Join(err, fmt.Errorf("Docker Desktop does not share the workspace folder %s with its containers: "+
		"add it under Docker Desktop → Settings → Resources → File sharing (Docker Desktop restarts, and Rıhtım starts the services again), "+
		"or move the workspace out of a cloud-synced folder such as OneDrive", c.Root))
}
