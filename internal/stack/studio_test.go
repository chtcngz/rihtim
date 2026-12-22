package stack

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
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

// What is saved but left out of the gateway is told apart: the window must not call it in effect.
func TestStudioSettingsNameWhatIsNotInEffect(t *testing.T) {
	root := t.TempDir()
	yaml := "project: p\ngateway: {port: 80, static: {accessLog: {filePath: /x}}}\nservices:\n  api: {image: x, port: 8000}\n"
	if err := os.WriteFile(filepath.Join(root, config.FileName), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	rule := func(name, target string, off bool) generate.StudioRule {
		return generate.StudioRule{Name: name, Path: "/" + name, Mode: "docker", Target: target, Priority: 1, Disabled: off}
	}
	b, _ := json.Marshal(generate.StudioStore{Revision: 1, Current: generate.StudioPolicy{Access: true,
		Rules: []generate.StudioRule{rule("gone", "removed", false), rule("works", "api", false), rule("off", "removed", true)}}})
	path := generate.StudioPath(c)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.StudioSettings()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"JSON access log", "gone"}; !slices.Equal(got.LeftOut, want) {
		t.Errorf("left out: %q, want %q", got.LeftOut, want)
	}
	if r := got.Store.Current.Rules[0]; r.Disabled || r.Target != "removed" {
		t.Errorf("the saved route is changed: %+v", r)
	}
}
