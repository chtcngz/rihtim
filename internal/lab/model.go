// Package lab implements the on-demand workspace tools.
package lab

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

type Model struct {
	Root, Project, Revision string
	Services                []Service
}
type Service struct {
	ContainerPorts []int
	Name           string
	Enabled        bool
	Ports          []int
	Links          []Link
	Env            []Variable
}
type Link struct{ Target, Source string }
type Variable struct{ Key, Docker, IDE, Comparison, Warning string }

// Keep revisions opaque even for workspaces with low-entropy secrets.
var revisionKey = []byte(rand.Text())

func Inspect(c *config.Config, st state.State) (Model, error) {
	m := Model{Root: c.HomeDir(), Project: c.Project, Services: []Service{}}
	h := hmac.New(sha256.New, revisionKey)
	enc := json.NewEncoder(h)
	if err := enc.Encode(st); err != nil {
		return Model{}, err
	}
	hosts := make(map[string]string, len(c.Services))
	ports := make(map[string][]int, len(c.Services))
	for _, s := range c.Services {
		hosts[s.Name] = s.Name
		ports[s.Name] = s.ContainerPorts()
	}
	for _, s := range c.Services {
		v := Service{Name: s.Name, Enabled: generate.Enabled(s, st), Ports: []int{}, Links: []Link{}, Env: []Variable{}}
		v.ContainerPorts = ports[s.Name]
		add := func(p int) {
			if p > 0 && p <= 65535 && !slices.Contains(v.Ports, p) {
				v.Ports = append(v.Ports, p)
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
		slices.Sort(v.Ports)
		docker := s.Env.With(st.Env[s.Name])
		ide := stack.IDEValues(c, st, s)
		for _, x := range []any{docker, ide, s.Image, s.Route} {
			if err := enc.Encode(x); err != nil {
				return Model{}, err
			}
		}
		links := map[Link]bool{}
		dep := func(n string) { links[Link{n, "depends_on"}] = true }
		switch d := s.Compose["depends_on"].(type) {
		case map[string]any:
			for n := range d {
				dep(n)
			}
		case []any:
			for _, n := range d {
				if name, ok := n.(string); ok {
					dep(name)
				} else {
					return Model{}, fmt.Errorf("invalid dependency in %s", s.Name)
				}
			}
		case []string:
			for _, n := range d {
				dep(n)
			}
		case nil:
		default:
			return Model{}, fmt.Errorf("unsupported dependencies in %s", s.Name)
		}
		for _, r := range config.EnvRefs(docker, hosts, func(name string) []int { return ports[name] }) {
			if r.Service != s.Name {
				links[Link{r.Service, "env: " + r.Key}] = true
			}
		}
		for l := range links {
			v.Links = append(v.Links, l)
		}
		slices.SortFunc(v.Links, func(a, b Link) int {
			if a.Target == b.Target {
				return strings.Compare(a.Source, b.Source)
			}
			return strings.Compare(a.Target, b.Target)
		})
		var err error
		v.Env, err = comparePairs(c, docker, ide)
		if err != nil {
			return Model{}, err
		}
		m.Services = append(m.Services, v)
	}
	if err := enc.Encode(m); err != nil {
		return Model{}, err
	}
	m.Revision = fmt.Sprintf("%x", h.Sum(nil))
	return m, nil
}

func mask(value string, present bool) string {
	if !present {
		return "absent"
	}
	if value == "" {
		return "empty"
	}
	return "••••"
}

func (m Model) Allows(name string, port int) bool {
	found := false
	for _, s := range m.Services {
		if slices.Contains(s.Ports, port) {
			if found || s.Name != name {
				return false
			}
			found = true
		}
	}
	return found
}
