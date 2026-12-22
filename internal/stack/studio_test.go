package stack

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/generate"
)

func TestStudioPatience(t *testing.T) {
	cases := map[string]struct {
		rule generate.StudioRule
		want time.Duration
	}{
		"no chain":           {generate.StudioRule{}, 0},
		"file":               {generate.StudioRule{Chain: "auth@file"}, 0},
		"docker":             {generate.StudioRule{Chain: "auth@docker"}, 30 * time.Second},
		"docker among files": {generate.StudioRule{Chain: "auth@file audit@docker gzip@file"}, 30 * time.Second},
		"disabled":           {generate.StudioRule{Chain: "auth@docker", Disabled: true}, 0},
	}
	for name, c := range cases {
		if got := studioPatience(generate.StudioPolicy{Rules: []generate.StudioRule{{}, c.rule}}); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestAwaitStudio(t *testing.T) {
	ctx := context.Background()
	missing := errors.New("missing")
	// liveAfter is a check that passes from the nth call on.
	liveAfter := func(n int) (func() error, *int) {
		calls := 0
		return func() error {
			if calls++; calls < n {
				return missing
			}
			return nil
		}, &calls
	}
	check, calls := liveAfter(1000)
	if err := awaitStudio(ctx, 0, time.Millisecond, check); !errors.Is(err, missing) || *calls != 15 {
		t.Errorf("without patience: %v after %d checks, want 15", err, *calls)
	}
	check, calls = liveAfter(20)
	if err := awaitStudio(ctx, 10*time.Second, time.Millisecond, check); err != nil || *calls != 20 {
		t.Errorf("a late middleware: %v after %d checks", err, *calls)
	}
	check, _ = liveAfter(1 << 30)
	start := time.Now()
	if err := awaitStudio(ctx, 200*time.Millisecond, time.Millisecond, check); !errors.Is(err, missing) || time.Since(start) < 200*time.Millisecond {
		t.Errorf("patience has to end with the last error: %v after %v", err, time.Since(start))
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if err := awaitStudio(done, time.Minute, time.Minute, check); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
