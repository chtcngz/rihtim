// Package lab reads a workspace for the desktop app's Workspace Tools: what uses what, how a
// service's environments differ, the HTTP API it serves on this machine, and how a client bears a
// slow or cut connection to it. It changes nothing of the workspace; what it tells of an
// environment never holds a value.
package lab

import (
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

type Model struct {
	Project  string
	Services []Service
}

type Service struct {
	Name    string
	Enabled bool
	Ports   []int // the TCP ports of this machine it is configured on
	Inner   []int // the ports its container listens on
	Links   []Link
	Env     []Variable // its container's against the one for the IDE
}

// Link is a use of another service, with what tells it: depends_on, or an environment variable.
type Link struct{ Target, Source string }

// Variable compares one key; the sides say absent, empty or masked, never the value.
type Variable struct{ Key, Docker, IDE, Comparison, Warning string }

// Inspect is the workspace as its configuration tells it.
func Inspect(c *config.Config, st state.State) Model {
	m := Model{Project: c.Project, Services: []Service{}}
	hosts := c.HostNames()
	ports := make(map[string][]int, len(c.Services))
	for _, s := range c.Services {
		ports[s.Name] = s.ContainerPorts()
	}
	for _, s := range c.Services {
		docker := s.Env.With(st.Env[s.Name])
		m.Services = append(m.Services, Service{
			Name:    s.Name,
			Enabled: generate.Enabled(s, st),
			Ports:   localPorts(c, s),
			Inner:   append([]int{}, ports[s.Name]...),
			Links:   links(s, docker, hosts, ports),
			Env:     comparePairs(hosts, docker, stack.IDEValues(c, st, s)),
		})
	}
	return m
}

func localPorts(c *config.Config, s *config.Service) []int {
	out := []int{}
	add := func(p int) {
		if p > 0 && p <= 65535 && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	add(s.LocalPort)
	published, _ := s.Compose["ports"].([]any)
	for _, p := range published {
		ip, host, _, protocol := config.PortParts(p)
		if (ip == "" || ip == "0.0.0.0" || ip == "127.0.0.1") && (protocol == "" || protocol == "tcp") {
			if n, err := strconv.Atoi(host); err == nil {
				add(n)
			}
		}
	}
	for _, a := range c.HostAccess {
		if a.Service == s.Name {
			add(a.HostPort)
		}
	}
	slices.Sort(out)
	return out
}

func links(s *config.Service, env config.Pairs, hosts map[string]string, ports map[string][]int) []Link {
	seen := map[Link]bool{}
	switch d := s.Compose["depends_on"].(type) {
	case map[string]any:
		for n := range d {
			seen[Link{n, "depends_on"}] = true
		}
	case []any:
		for _, n := range d {
			if name, ok := n.(string); ok {
				seen[Link{name, "depends_on"}] = true
			}
		}
	}
	for _, r := range config.EnvRefs(env, hosts, func(name string) []int { return ports[name] }) {
		if r.Service != s.Name {
			seen[Link{r.Service, "env: " + r.Key}] = true
		}
	}
	out := make([]Link, 0, len(seen))
	for l := range seen {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b Link) int {
		if a.Target == b.Target {
			return strings.Compare(a.Source, b.Source)
		}
		return strings.Compare(a.Target, b.Target)
	})
	return out
}

// Allows tells whether port is configured for the service and for no other one.
func Allows(c *config.Config, name string, port int) bool {
	found := false
	for _, s := range c.Services {
		if slices.Contains(localPorts(c, s), port) {
			if s.Name != name {
				return false
			}
			found = true
		}
	}
	return found
}
