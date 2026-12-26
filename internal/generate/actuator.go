package generate

import (
	"encoding/json"
	"os"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

// ActuatorFrom tells apart what a service's own files start: an Actuator added from outside was made
// for one of it, and is left out when the files say otherwise since.
func ActuatorFrom(c *config.Config, s *config.Service) string {
	b, _ := json.Marshal([]any{ImageOf(c, s), s.Compose["entrypoint"], s.Compose["command"], s.Compose["working_dir"]})
	return hash(string(b))
}

// actuator is the one added to the service, nil if there is none to use now.
func actuator(c *config.Config, st state.State, s *config.Service) *state.Actuator {
	a := st.Actuators[s.Name]
	if a == nil || len(a.Command) < 2 || a.From != ActuatorFrom(c, s) {
		return nil
	}
	if files, err := os.ReadDir(state.ActuatorDir(c.HomeDir(), s.Name)); err != nil || len(files) == 0 {
		return nil
	}
	return a
}

func actuatorMount(c *config.Config, s *config.Service) map[string]any {
	return bind(state.ActuatorDir(c.HomeDir(), s.Name), state.ActuatorTarget)
}
