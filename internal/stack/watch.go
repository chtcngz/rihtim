package stack

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

// docker compose watch: the services whose compose entry has develop.watch follow their source files,
// which compose copies into the container, or rebuilds the image for, as they change.

// watched tells whether compose has something to watch for the service.
func watched(svc *config.Service) bool {
	dev, _ := svc.Compose["develop"].(map[string]any)
	rules, _ := dev["watch"].([]any)
	return len(rules) > 0
}

func watchable(c *config.Config, st state.State) []string {
	names := []string{}
	for _, svc := range c.Services {
		if watched(svc) && generate.Enabled(svc, st) {
			names = append(names, svc.Name)
		}
	}
	return names
}

// Watchable are the services that are on and have develop.watch.
func (s *Stack) Watchable() ([]string, error) {
	c, st, err := s.Load()
	if err != nil {
		return nil, err
	}
	return watchable(c, st), nil
}

// Watch starts the services given (every one there is to watch, when none is) and watches their files
// until ctx ends, which is not an error. They are started as Up does, so what the developer keeps on
// their machine stays there: compose itself starts nothing.
func (s *Stack) Watch(ctx context.Context, out io.Writer, names ...string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	all := watchable(c, st)
	can := map[string]bool{}
	for _, n := range all {
		can[n] = true
	}
	var targets []string
	for _, name := range names {
		svc, err := service(c, name)
		if err != nil {
			return err
		}
		if !can[svc.Name] {
			return fmt.Errorf("%s has nothing to watch: give it develop.watch in its compose file, and turn it on", svc.Name)
		}
		targets = append(targets, svc.Name)
	}
	if len(names) == 0 {
		targets = all
	}
	if len(targets) == 0 {
		return errors.New("no service has develop.watch in its compose file: there is nothing to watch")
	}
	if err := s.Up(ctx, out, targets...); err != nil {
		return err
	}
	// Up may have changed the state (a stopped service is looked after again).
	if c, st, err = s.Load(); err != nil {
		return err
	}
	err = s.compose(ctx, c, st, out, append([]string{"watch", "--no-up"}, targets...)...)
	if ctx.Err() != nil {
		fmt.Fprintln(out, "Watching stopped; the services go on running.")
		return nil
	}
	return err
}
