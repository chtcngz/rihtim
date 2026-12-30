package stack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/wayhome"
)

// The switch of a workspace on a server: host.docker.internal is this computer there too. A helper
// container has that name on the workspace's networks and passes what comes to a switched service's port
// on to the IDE here (internal/wayhome), as long as Rıhtım runs.

const (
	homeName        = "host.docker.internal"
	homeNetworkEnv  = "SWITCH_HOME_NETWORK"
	standinProject  = "rihtim.standin.project"
	homeHelperLabel = docker.HelperLabel + "=home"
)

// homeHelper is the helper's container, and the network of its own that stand-ins start on.
func homeHelper(project string) string { return project + "-rihtim-home" }

// comeHome takes the name of this computer off the containers' own lists of names, where it would be the
// server itself, so that the helper answers to it.
func comeHome(c *config.Config, model map[string]any) {
	services, _ := model["services"].(map[string]any)
	for name, v := range services {
		svc, _ := v.(map[string]any)
		if hosts, ok := svc["extra_hosts"].([]any); ok {
			hosts = slices.DeleteFunc(hosts, func(h any) bool {
				s, _ := h.(string)
				return strings.HasPrefix(s, homeName+"=") || strings.HasPrefix(s, homeName+":")
			})
			svc["extra_hosts"] = hosts
			if len(hosts) == 0 {
				delete(svc, "extra_hosts")
			}
		}
		if name == c.SwitchName() {
			env, _ := svc["environment"].(map[string]any)
			if env == nil {
				env = map[string]any{}
				svc["environment"] = env
			}
			env[homeNetworkEnv] = homeHelper(c.Project)
		}
	}
}

// Projects being taken down: their helper is not made again meanwhile.
var (
	leavingMu sync.Mutex
	leaving   = map[string]int{}
)

// leaveHome removes the helper before the project's networks are, and lets it come back once the
// returned function is called.
func leaveHome(ctx context.Context, project string) func() {
	leavingMu.Lock()
	leaving[project]++
	leavingMu.Unlock()
	_, _ = run.Output(ctx, "", "docker", "rm", "-f", homeHelper(project))
	return func() {
		_, _ = run.Output(ctx, "", "docker", "network", "rm", homeHelper(project))
		leavingMu.Lock()
		leaving[project]--
		leavingMu.Unlock()
	}
}

func isLeaving(project string) bool {
	leavingMu.Lock()
	defer leavingMu.Unlock()
	return leaving[project] > 0
}

// BringHome runs the helper of a workspace on a server until ctx or the helper ends. It returns at once,
// without an error, while there is nothing to do: the workspace is on this computer, has no service with
// a port in the IDE, or its switch does not run. image gives the helper's image on that engine.
func (s *Stack) BringHome(ctx context.Context, image func(context.Context) (string, error)) error {
	cl := onServer()
	if cl == nil {
		return nil
	}
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	if st.Engine != "" && st.Engine != cl.Context().ID || isLeaving(c.Project) {
		return nil
	}
	if len(idePorts(c)) == 0 {
		return nil
	}
	ctx = run.PinDocker(ctx)
	nets, runs, err := homeNetworks(ctx, c)
	if err != nil || !runs {
		return err
	}
	ref, err := image(ctx)
	if err != nil {
		return err
	}
	name := homeHelper(c.Project)
	if _, err := run.Output(ctx, "", "docker", "network", "inspect", "-f", "{{.Name}}", name); err != nil {
		if _, err := run.Output(ctx, "", "docker", "network", "create", "--label", homeHelperLabel, name); err != nil {
			return err
		}
	}
	// One that an earlier Rıhtım left.
	_, _ = run.Output(ctx, "", "docker", "rm", "-f", name)
	life, end := context.WithCancel(ctx)
	defer end()
	cmd := run.Command(life, "docker", "run", "--rm", "-i", "--pull", "never", "--name", name,
		"--label", homeHelperLabel, "--label", "traefik.enable=false", "--network", name, "--network-alias", homeName,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--memory", "128m", "--pids-limit", "64",
		"--log-driver", "none", ref, "home")
	var said bytes.Buffer
	cmd.Stderr = &said
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		joined := map[string]bool{}
		for {
			for _, n := range nets {
				if joined[n] {
					continue
				}
				if _, err := run.Output(life, "", "docker", "network", "connect", "--alias", homeName, n, name); err == nil || strings.Contains(err.Error(), "already exists") {
					joined[n] = true
				}
			}
			select {
			case <-life.Done():
				return
			case <-time.After(3 * time.Second):
			}
			if again, runs, err := homeNetworks(life, c); err == nil {
				if !runs { // the workspace was stopped
					end()
					return
				}
				for n := range joined {
					if !slices.Contains(again, n) {
						delete(joined, n) // made anew
					}
				}
				nets = again
			}
		}
	}()
	err = wayhome.Keep(life, out, in, func() []int {
		var on []int
		// rihtim.yaml may have changed meanwhile.
		if now, _, err := s.Load(); err == nil {
			c = now
		}
		for _, p := range idePorts(c) {
			// A port that was brought from the server is Rıhtım's own here, not the IDE's.
			if !cl.Forwards(p) && Listening(p) {
				on = append(on, p)
			}
		}
		return on
	})
	stopped := life.Err() != nil
	end()
	_ = cmd.Wait()
	_, _ = run.Output(context.WithoutCancel(ctx), "", "docker", "rm", "-f", name)
	if stopped || isLeaving(c.Project) {
		return nil
	}
	if text := strings.TrimSpace(said.String()); text != "" {
		return errors.New(text)
	}
	return fmt.Errorf("the switch's way from the server to this computer: %w", err)
}

func idePorts(c *config.Config) []int {
	var out []int
	for _, svc := range c.Services {
		if svc.Switch && svc.LocalPort > 0 {
			out = append(out, svc.LocalPort)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// homeNetworks are the networks the workspace's running containers are on, and whether its switch runs.
func homeNetworks(ctx context.Context, c *config.Config) (nets []string, runs bool, err error) {
	list, err := docker.Containers(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, ct := range list {
		if ct.Project != c.Project || ct.State != "running" {
			continue
		}
		runs = runs || ct.Service == c.SwitchName()
		for _, n := range ct.Networks {
			if n != "host" && n != "none" && n != "bridge" && !slices.Contains(nets, n) {
				nets = append(nets, n)
			}
		}
	}
	return nets, runs, nil
}
