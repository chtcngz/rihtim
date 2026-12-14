package docker

import (
	"context"
	"encoding/json"
	"strings"
)

// PluginLabel marks the containers of Rıhtım's extensions (AKHQ…): they run in a project of their
// own and join a workspace's networks to reach its services.
const PluginLabel = "rihtim.plugin"

// DetachPlugins disconnects the extensions' containers from the given networks, so the project
// that owns them can remove them (docker refuses to remove a network a container is still on). It
// returns the networks it took a container off; a workspace's start joins them again.
func DetachPlugins(ctx context.Context, networks []string) []string {
	if len(networks) == 0 {
		return nil
	}
	ids, err := output(ctx, "ps", "-aq", "--filter", "label="+PluginLabel)
	if err != nil {
		return nil
	}
	want := map[string]bool{}
	for _, n := range networks {
		want[n] = true
	}
	var done []string
	for _, id := range strings.Fields(ids) {
		for _, n := range ContainerNetworks(ctx, id) {
			if !want[n] {
				continue
			}
			if _, err := output(ctx, "network", "disconnect", "--force", n, id); err == nil {
				done = append(done, n)
			}
		}
	}
	return done
}

// ContainerNetworks are the names of the networks a container is on.
func ContainerNetworks(ctx context.Context, id string) []string {
	text, err := output(ctx, "inspect", "--format", "{{json .NetworkSettings.Networks}}", id)
	if err != nil {
		return nil
	}
	var nets map[string]json.RawMessage
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &nets) != nil {
		return nil
	}
	out := make([]string, 0, len(nets))
	for n := range nets {
		out = append(out, n)
	}
	return out
}
