package stack

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// SetActuator gives a service libraries from outside, an Actuator or springdoc (nil: takes them away), with
// the variables that open them, and makes its container again; start: also where it does not run now.
func (s *Stack) SetActuator(ctx context.Context, out io.Writer, name string, add *state.Actuator, env map[string]*string, start bool) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if _, err := s.Store.Update(func(st *state.State) {
		if add == nil {
			delete(st.Actuators, svc.Name)
			return
		}
		if st.Actuators == nil {
			st.Actuators = map[string]*state.Actuator{}
		}
		add.From = generate.ActuatorFrom(c, svc)
		st.Actuators[svc.Name] = add
	}); err != nil {
		return err
	}
	if err := s.setEnv(ctx, out, svc.Name, env, start); err != nil {
		return err
	}
	dir := state.ActuatorDir(c.HomeDir(), svc.Name)
	if add == nil {
		return os.RemoveAll(dir)
	}
	// What was left from a part that is gone.
	files, err := os.ReadDir(dir)
	if err != nil || len(add.Parts) == 0 {
		return nil
	}
	for _, f := range files {
		if !add.Uses(f.Name()) {
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkActuators drops the ones added for another image than the service has now: its Spring Boot may
// be another version, which would not start with them.
func (s *Stack) checkActuators(ctx context.Context, c *config.Config, st state.State, out io.Writer) (state.State, error) {
	var gone []string
	for name, a := range st.Actuators {
		svc := c.Service(name)
		if svc != nil {
			id, err := run.Output(ctx, "", "docker", "image", "inspect", "--format", "{{.Id}}", generate.ImageOf(c, svc))
			if ctx.Err() != nil {
				return st, ctx.Err()
			}
			if err == nil && strings.TrimSpace(id) == a.Image {
				continue
			}
		}
		gone = append(gone, name)
		fmt.Fprintln(out, i18n.F("%s has a new image: what Rıhtım added to it is left out, and can be added again from its page", name))
	}
	if len(gone) == 0 {
		return st, nil
	}
	// st may hold what is not in the file (the gateway's port): only the entries go.
	drop := func(st *state.State) {
		kept := map[string]*state.Actuator{}
		for k, v := range st.Actuators {
			kept[k] = v
		}
		for _, name := range gone {
			delete(kept, name)
		}
		st.Actuators = kept
	}
	if _, err := s.Store.Update(drop); err != nil {
		return st, err
	}
	for _, name := range gone {
		_ = os.RemoveAll(state.ActuatorDir(c.HomeDir(), name))
	}
	drop(&st)
	return st, nil
}
