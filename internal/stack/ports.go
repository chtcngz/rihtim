package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

// HostPorts are the ports of this computer a workspace's services publish (those its profiles and
// switches leave on), each with the service that takes it, and the workspace's compose project.
func HostPorts(root string) (project string, ports map[int]string, err error) {
	c, err := config.Load(root)
	if err != nil {
		return "", nil, err
	}
	st, err := state.NewStore(root).Load()
	if err != nil {
		return "", nil, err
	}
	ports, err = hostPorts(c, st)
	return c.Project, ports, err
}

func hostPorts(c *config.Config, st state.State) (map[int]string, error) {
	text, _, err := generate.Compose(c, st, "", "")
	if err != nil {
		return nil, err
	}
	ports, err := composePorts(text)
	// That file names the gateway and the switch so; the stack, as GatewayName and SwitchName do.
	for port, svc := range ports {
		switch svc {
		case "gateway":
			ports[port] = c.GatewayName()
		case "switch":
			ports[port] = c.SwitchName()
		}
	}
	return ports, err
}

// PortClash: Port, which the workspace's Service publishes, is held, so Service cannot start: by a
// running container of another compose project, or (no Container) by a program on this computer.
type PortClash struct {
	Port        int    `json:"port"`
	Service     string `json:"service"`
	Container   string `json:"container"`
	ContainerID string `json:"containerId"`
	Project     string `json:"project"`
	// A program's: why the port cannot be taken, in the system's words.
	Reason string `json:"reason,omitempty"`
}

func (p PortClash) String() string {
	if p.Container == "" {
		return fmt.Sprintf("port %d is held by a program on this computer (%s)", p.Port, p.Reason)
	}
	if p.Project != "" {
		return fmt.Sprintf("port %d is held by the container %s (project %s)", p.Port, p.Container, p.Project)
	}
	return fmt.Sprintf("port %d is held by the container %s", p.Port, p.Container)
}

// PortClashes are the ports of ports (HostPorts') that are held: by a running container of a
// project other than project, or by a program on this computer, which docker compose cannot tell
// until the container fails ("ports are not available").
func PortClashes(ctx context.Context, project string, ports map[int]string) ([]PortClash, error) {
	containers, err := docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	return portClashes(containers, project, ports), nil
}

func portClashes(containers []docker.Container, project string, ports map[int]string) []PortClash {
	var out []PortClash
	seen := map[string]bool{}
	// Ports a running container publishes: Docker holds them here, a program does not.
	published := map[int]bool{}
	for _, ct := range containers {
		if ct.State != "running" && ct.State != "restarting" {
			continue
		}
		for _, p := range ct.Ports {
			published[p.Public] = true
		}
		if project != "" && ct.Project == project {
			continue
		}
		for _, p := range ct.Ports {
			svc, taken := ports[p.Public]
			key := fmt.Sprint(p.Public, ct.ID)
			if !taken || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, PortClash{Port: p.Public, Service: svc, Container: ct.Name, ContainerID: ct.ID, Project: ct.Project})
		}
	}
	if docker.EngineIsLocal() {
		for port, svc := range ports {
			if published[port] {
				continue
			}
			if reason := programHolds(port); reason != "" {
				out = append(out, PortClash{Port: port, Service: svc, Reason: reason})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Container < out[j].Container
	})
	return out
}

// GatewayPortHeld tells whether the gateway's port of c (a workspace not yet started) is held, and
// by what; and if so a free port the gateway can have instead, 0 if none is found.
func GatewayPortHeld(ctx context.Context, c *config.Config) (*PortClash, int, error) {
	containers, err := docker.Containers(ctx)
	if err != nil {
		return nil, 0, err
	}
	gateway := c.GatewayName()
	clashes := portClashes(containers, c.Project, map[int]string{c.Gateway.Port: gateway})
	if len(clashes) == 0 {
		return nil, 0, nil
	}
	taken, _ := hostPorts(c, state.State{})
	for port := 8080; port < 8200; port++ {
		if _, ok := taken[port]; ok || port == c.Gateway.DashboardPort {
			continue
		}
		if len(portClashes(containers, c.Project, map[int]string{port: gateway})) == 0 {
			return &clashes[0], port, nil
		}
	}
	return &clashes[0], 0, nil
}

// programHolds tells why port cannot be published on this computer, "" if it can: Docker takes it
// on every address (0.0.0.0), so the same is tried here.
func programHolds(port int) string {
	l, err := net.Listen("tcp", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
	if err == nil {
		l.Close()
		return ""
	}
	if runtime.GOOS != "windows" && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)) {
		// A port below 1024 is the engine's to take, not this user's: nothing is known.
		return ""
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		err = op.Err
	}
	msg := err.Error()
	if _, after, ok := strings.Cut(msg, "bind: "); ok {
		msg = after
	}
	return msg
}

// heldServices are the services of here that cannot start: one whose port is held, and one that
// depends on such a service (compose would give up on it), each with why.
func heldServices(c *config.Config, here []string, clashes []PortClash) map[string]string {
	why := map[string]string{}
	for _, p := range clashes {
		if _, done := why[p.Service]; !done {
			why[p.Service] = p.String()
		}
	}
	for changed := true; changed; {
		changed = false
		for _, name := range here {
			if _, done := why[name]; done {
				continue
			}
			for _, dep := range requiredDeps(c, name) {
				if _, held := why[dep]; held {
					why[name] = "depends on " + dep
					changed = true
					break
				}
			}
		}
	}
	return why
}

// requiredDeps are the services name depends on and does not start without.
func requiredDeps(c *config.Config, name string) []string {
	var compose map[string]any
	if svc := c.Service(name); svc != nil && svc.Name == name {
		compose = svc.Compose
	} else if name == c.GatewayName() {
		compose = c.Gateway.Compose
	}
	var out []string
	switch deps := compose["depends_on"].(type) {
	case map[string]any:
		for dep, d := range deps {
			if m, ok := d.(map[string]any); ok && m["required"] == false {
				continue
			}
			out = append(out, dep)
		}
	case []any:
		for _, d := range deps {
			if dep, ok := d.(string); ok {
				out = append(out, dep)
			}
		}
	}
	sort.Strings(out)
	return out
}

// composePorts reads the host ports out of a compose file: short syntax ("8080:80",
// "127.0.0.1:5432:5432/tcp", "8000-8002:8000-8002") and long syntax (published:). A port with no
// host side is published at random and cannot clash.
func composePorts(text string) (map[int]string, error) {
	var doc struct {
		Services map[string]struct {
			Ports []any `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, err
	}
	out := map[int]string{}
	for name, svc := range doc.Services {
		for _, p := range svc.Ports {
			var published string
			switch v := p.(type) {
			case string:
				spec, _, _ := strings.Cut(v, "/")
				parts := strings.Split(spec, ":")
				switch {
				case len(parts) >= 3:
					published = parts[len(parts)-2]
				case len(parts) == 2:
					published = parts[0]
				}
			case int:
				// a bare container port: published at random
			case map[string]any:
				published = fmt.Sprint(v["published"])
			}
			for _, port := range portRange(published) {
				out[port] = name
			}
		}
	}
	return out, nil
}

func portRange(s string) []int {
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if s == "" || s == "<nil>" {
		return nil
	}
	lo, hi, isRange := strings.Cut(s, "-")
	a, err := strconv.Atoi(lo)
	if err != nil || a <= 0 {
		return nil
	}
	b := a
	if isRange {
		if b, err = strconv.Atoi(hi); err != nil || b < a || b-a > 1000 {
			return []int{a}
		}
	}
	var out []int
	for p := a; p <= b; p++ {
		out = append(out, p)
	}
	return out
}

// StopAll stops the workspace's containers and keeps them: they start again as they were.
func (s *Stack) StopAll(ctx context.Context, out io.Writer) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	return s.compose(ctx, c, st, out, "stop")
}
