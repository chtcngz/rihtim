package run

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// An operation of many docker commands stays on the engine it started on, whatever context the
// app is switched to meanwhile.
func TestPinDockerKeepsTheEngine(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	engine := "tcp://first:2375"
	SetExtraEnv(func() []string { return []string{"DOCKER_HOST=" + engine} })
	t.Cleanup(func() { SetExtraEnv(nil) })

	pinned := PinDocker(context.Background())
	engine = "tcp://second:2375"

	if env := Command(pinned, "docker", "ps").Env; !slices.Contains(env, "DOCKER_HOST=tcp://first:2375") || slices.Contains(env, "DOCKER_HOST=tcp://second:2375") {
		t.Error("the pinned command followed the context switch")
	}
	if env := Command(PinDocker(context.WithoutCancel(pinned)), "docker", "ps").Env; !slices.Contains(env, "DOCKER_HOST=tcp://first:2375") {
		t.Error("pinning again or detaching from cancellation lost the engine")
	}
	if env := Command(context.Background(), "docker", "ps").Env; !slices.Contains(env, "DOCKER_HOST=tcp://second:2375") {
		t.Error("an unpinned command should use the active context")
	}
}

// The local engine needs no variables of its own: that, too, is pinned.
func TestWithDockerPinsTheLocalEngine(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	SetExtraEnv(func() []string { return []string{"DOCKER_HOST=tcp://remote:2375"} })
	t.Cleanup(func() { SetExtraEnv(nil) })
	if slices.Contains(Command(WithDocker(context.Background(), nil), "docker", "ps").Env, "DOCKER_HOST=tcp://remote:2375") {
		t.Error("the command went to the active context")
	}
}

func TestLook(t *testing.T) {
	const key = "DOCKER_CUSTOM_HEADERS"
	header := func(ctx context.Context) string {
		for _, kv := range Command(ctx, "docker", "ps").Env {
			if v, ok := strings.CutPrefix(kv, key+"="); ok {
				return v
			}
		}
		return ""
	}
	t.Setenv(key, "")
	if got := header(t.Context()); got != "" {
		t.Errorf("a command of the person's: %q", got)
	}
	ctx := Look(WithDocker(t.Context(), []string{"DOCKER_HOST=x"}))
	if got := header(ctx); got != "X-Rihtim-Look=1" {
		t.Errorf("%q", got)
	}
	if env := Command(ctx, "docker", "ps").Env; !slices.Contains(env, "DOCKER_HOST=x") {
		t.Error("the engine it is for is gone")
	}
	t.Setenv(key, "a=b")
	if got := header(ctx); got != "a=b,X-Rihtim-Look=1" {
		t.Errorf("the person's own headers: %q", got)
	}
}
