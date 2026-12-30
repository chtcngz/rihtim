// Package run starts the external programs rihtim drives (docker, git) the same way everywhere.
package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
)

var log = applog.For("run")

// A command that answers later than this is worth a line in the log.
const slow = 5 * time.Second

var (
	extraEnvMu sync.RWMutex
	extraEnvFn func() []string
)

// SetExtraEnv registers a provider for extra environment variables injected into docker commands
// (such as DOCKER_HOST and TLS settings for the active context).
func SetExtraEnv(fn func() []string) {
	extraEnvMu.Lock()
	extraEnvFn = fn
	extraEnvMu.Unlock()
}

// DockerEnv returns os.Environ() merged with any active Docker context environment variables.
func DockerEnv() []string { return DockerEnvOf(context.Background()) }

// DockerEnvOf is DockerEnv for ctx: the engine pinned in it, else the active context's.
func DockerEnvOf(ctx context.Context) []string {
	extra := extraEnv(ctx)
	base := os.Environ()
	if len(extra) == 0 {
		return base
	}
	return mergeEnv(base, extra)
}

func extraEnv(ctx context.Context) []string {
	if pinned, ok := ctx.Value(pinnedKey{}).([]string); ok {
		return pinned
	}
	return activeEnv()
}

func activeEnv() []string {
	extraEnvMu.RLock()
	fn := extraEnvFn
	extraEnvMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

type pinnedKey struct{}

// WithDocker makes every docker command run with ctx use the engine env names (none: the local
// one), even when the app is switched to another Docker context meanwhile.
func WithDocker(ctx context.Context, env []string) context.Context {
	return context.WithValue(ctx, pinnedKey{}, env)
}

// PinDocker is WithDocker for the engine active now; a ctx pinned already stays as it is.
func PinDocker(ctx context.Context) context.Context {
	if _, ok := ctx.Value(pinnedKey{}).([]string); ok {
		return ctx
	}
	return WithDocker(ctx, activeEnv())
}

// LookHeader is on the requests of what only looks how things are, see Look.
const LookHeader = "X-Rihtim-Look"

type lookKey struct{}

// Look marks ctx as one of something that only looks how things are, again and again, for a window to
// show it. Rıhtım's own engine is not kept open for its requests, and not opened (ownengine).
func Look(ctx context.Context) context.Context { return context.WithValue(ctx, lookKey{}, true) }

// Looks tells whether ctx is Look's.
func Looks(ctx context.Context) bool { return ctx.Value(lookKey{}) != nil }

// AsleepText is what Rıhtım's own engine says to those while it is closed.
const AsleepText = "Rıhtım's Docker engine is asleep"

// Asleep tells whether err is that answer, by the docker command or the engine itself.
func Asleep(err error) bool { return err != nil && strings.Contains(err.Error(), AsleepText) }

func mergeEnv(base, extra []string) []string {
	overrides := map[string]string{}
	order := make([]string, 0, len(extra))
	for _, kv := range extra {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if _, seen := overrides[k]; !seen {
			order = append(order, k)
		}
		overrides[k] = kv
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			if _, over := overrides[k]; over {
				continue
			}
		}
		out = append(out, kv)
	}
	for _, k := range order {
		out = append(out, overrides[k])
	}
	return out
}

// Command is exec.CommandContext with no console window of its own on Windows: the desktop app has
// no console, and every docker call would flash one.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if name == "docker" {
		extra := extraEnv(ctx)
		if Looks(ctx) {
			const key = "DOCKER_CUSTOM_HEADERS" // of the docker command, since 27.1
			own := LookHeader + "=1"
			if was := os.Getenv(key); was != "" {
				own = was + "," + own
			}
			extra = append(slices.Clone(extra), key+"="+own)
		}
		if len(extra) > 0 {
			cmd.Env = mergeEnv(os.Environ(), extra)
		}
	}
	hideWindow(cmd)
	return cmd
}

// Output runs a command and returns its standard output; the error carries its standard error.
func Output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := Command(ctx, name, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	began := time.Now()
	err := cmd.Run()
	if took := time.Since(began); took > slow {
		log.Info("slow command", "cmd", line(name, args), "ms", took.Milliseconds())
	}
	if err != nil {
		return stdout.String(), Error(name, args, err, stderr.String())
	}
	return stdout.String(), nil
}

// Stream runs a command with its output going to out as it comes.
func Stream(ctx context.Context, dir string, out io.Writer, name string, args ...string) error {
	cmd := Command(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	EndTree(cmd)
	began := time.Now()
	log.Info("command", "cmd", line(name, args), "dir", dir)
	if err := cmd.Run(); err != nil {
		return Error(name, args, err, "")
	}
	log.Info("command ended", "cmd", line(name, args), "ms", time.Since(began).Milliseconds())
	return nil
}

func line(name string, args []string) []string { return append([]string{name}, args...) }

// Error is why a command failed, in words. It is written to the log too, with the whole command.
func Error(name string, args []string, err error, stderr string) error {
	if !errors.Is(err, context.Canceled) {
		log.Warn("command failed", "cmd", append(strings.Fields(name), args...), "err", err, "said", strings.TrimSpace(stderr))
	}
	line := name + " " + strings.Join(args, " ")
	if len(line) > 120 {
		line = line[:117] + "..."
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%s: %w: %s", line, err, msg)
	}
	return fmt.Errorf("%s: %w", line, err)
}

// ExtraEnv is what SetExtraEnv adds now: for a program that asks the same Docker.
func ExtraEnv() []string { return activeEnv() }
