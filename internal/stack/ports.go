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
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/port"
	"github.com/chtcngz/rihtim/internal/state"
)

// StartClashes are the ports of this computer the workspace at root publishes (those its profiles and
// switches leave on) that are held, and its compose project. The gateway's says the port it takes
// instead.
func StartClashes(ctx context.Context, root string) (project string, clashes []PortClash, err error) {
	c, st, err := (&Stack{Root: root, Store: state.NewStore(root)}).Load()
	if err != nil {
		return "", nil, err
	}
	ports, err := hostPorts(c, st)
	if err != nil {
		return c.Project, nil, err
	}
	containers, err := docker.Containers(ctx)
	if err != nil {
		return c.Project, nil, err
	}
	clashes = portClashes(containers, c.Project, ports)
	for i := range clashes {
		if c.Gateway.Kind != config.NoGateway && clashes[i].Port == c.Gateway.Port {
			clashes[i].Instead = freeGatewayPort(containers, c, st)
		}
	}
	return c.Project, clashes, nil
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
	// The server on which a program holds it, for a workspace that runs there.
	Server string `json:"server,omitempty"`
	// The gateway's: the free port it starts on instead (0: none, or not the gateway's).
	Instead int `json:"instead,omitempty"`
}

// Moves tells whether the clash needs no answer: a program holds the gateway's port, and the gateway
// starts on another one. (A container can be stopped for it, so that is asked.)
func (p PortClash) Moves() bool { return p.Container == "" && p.Instead > 0 }

func (p PortClash) String() string {
	if p.Server != "" {
		return fmt.Sprintf("port %d is held by a program on the server %s", p.Port, p.Server)
	}
	if p.Container == "" {
		return fmt.Sprintf("port %d is held by a program on this computer (%s)", p.Port, p.Reason)
	}
	if p.Project != "" {
		return fmt.Sprintf("port %d is held by the container %s (project %s)", p.Port, p.Container, p.Project)
	}
	return fmt.Sprintf("port %d is held by the container %s", p.Port, p.Container)
}

// portClashes are the ports of ports (hostPorts') that are held: by one of containers of a project
// other than project, or by a program on this computer, which docker compose cannot tell until the
// container fails ("ports are not available").
func portClashes(containers []docker.Container, project string, ports map[int]string) []PortClash {
	var out []PortClash
	seen := map[string]bool{}
	// Ports a running (or paused) container publishes: Docker holds them here, a program does not.
	published := map[int]bool{}
	for _, ct := range containers {
		if !ct.HoldsPorts() {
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
	// A server's ports are brought to this computer's localhost, so they have to be free here too.
	cl := onServer()
	if cl != nil || docker.EngineIsLocal() {
		for port, svc := range ports {
			if published[port] || cl != nil && cl.Forwards(port) {
				continue
			}
			reason := programHolds(port)
			if cl != nil {
				if cl.HeldThere(context.Background(), port) {
					out = append(out, PortClash{Port: port, Service: svc, Server: cl.Context().Name})
					continue
				}
				reason = cannotBring(port)
			}
			if reason != "" {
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
	return &clashes[0], freeGatewayPort(containers, c, state.State{}), nil
}

// freeGatewayPort is a port the gateway can have in place of its own: the first one from 8080 that
// nothing holds and the workspace does not publish; 0 if there is none.
func freeGatewayPort(containers []docker.Container, c *config.Config, st state.State) int {
	taken, _ := hostPorts(c, st)
	for port := 8080; port < 8200; port++ {
		if _, ok := taken[port]; ok || port == c.Gateway.DashboardPort {
			continue
		}
		if len(portClashes(containers, c.Project, map[int]string{port: c.GatewayName()})) == 0 {
			return port
		}
	}
	return 0
}

// applyGatewayMove gives the gateway of c the port it was moved to; a port changed in rihtim.yaml
// since then wins, and the move is dropped from st.
func applyGatewayMove(c *config.Config, st *state.State) {
	switch m := st.GatewayMoved; {
	case m == nil:
	case m.From == c.Gateway.Port:
		c.Gateway.Port = m.To
	default:
		st.GatewayMoved = nil
	}
}

// settleGatewayPort makes sure the gateway of c can start: when its port is held, it is moved to a
// free one, which out says and the state keeps. It moves back once its own port is free, at a start
// of the whole stack (whole): starting one service does not recreate a gateway that runs.
func (s *Stack) settleGatewayPort(c *config.Config, st state.State, containers []docker.Container, out io.Writer, whole bool) error {
	if c.Gateway.Kind == config.NoGateway {
		return nil
	}
	clash := func(port int) *PortClash {
		if clashes := portClashes(containers, c.Project, map[int]string{port: c.GatewayName()}); len(clashes) > 0 {
			return &clashes[0]
		}
		return nil
	}
	own := c.Gateway.Port
	if m := st.GatewayMoved; m != nil {
		own = m.From
	}
	held := clash(c.Gateway.Port)
	if own != c.Gateway.Port && (whole || held != nil) && clash(own) == nil {
		c.Gateway.Port = own
		fmt.Fprintf(out, "Port %d is free again: the gateway is back on it\n", own)
		_, err := s.Store.Update(func(st *state.State) { st.GatewayMoved = nil })
		return err
	}
	if held == nil {
		return nil
	}
	free := freeGatewayPort(containers, c, st)
	if free == 0 {
		return nil // heldPorts leaves the gateway out and says why
	}
	c.Gateway.Port = free
	fmt.Fprintf(out, "Warning: %s; the gateway starts on port %d instead: http://localhost:%d. It goes back to %d at a start of the stack once that is free. To choose the port yourself, set gateway.port in %s.\n", held, free, free, own, config.FileName)
	_, err := s.Store.Update(func(st *state.State) { st.GatewayMoved = &state.PortMove{From: own, To: free} })
	return err
}

// programHolds tells why a port cannot be published on this computer, "" if it can: Docker takes it
// on every address (0.0.0.0), so the same is tried here.
func programHolds(number int) string { return portReason(port.Try("0.0.0.0", number), false) }

// cannotBring tells why this program cannot listen on a port for a server's: here also because the
// port is not this user's to take.
func cannotBring(number int) string { return portReason(port.Try("127.0.0.1", number), true) }

func portReason(err error, mine bool) string {
	if err == nil {
		return ""
	}
	if !mine && runtime.GOOS != "windows" && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)) {
		// A port below 1024 is the engine's to take, not this user's: nothing is known.
		return ""
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		err = op.Err
	}
	const inUseOnWindows = syscall.Errno(10048) // WSAEADDRINUSE, whose text is a long English sentence
	if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, inUseOnWindows) {
		return i18n.T("address already in use")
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
