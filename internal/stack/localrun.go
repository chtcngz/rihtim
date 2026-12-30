package stack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// LocalRun is how a service runs on the developer's machine: the port it listens on there
// (local_port), whether its container stops meanwhile (switch), and its environment there (host_env),
// as its entry in rihtim.yaml says and the app's Switch tab set over it. What the tab sets is kept in
// Rıhtım's own state (state.Local); it writes nothing into rihtim.yaml or the project.
type LocalRun struct {
	Service string `json:"service"`
	Switch  bool   `json:"switch"`
	// local_port as rihtim.yaml sets it; 0: not set, the service has DefaultPort.
	LocalPort int `json:"localPort"`
	// What the service has without local_port: its container port, unless that cannot be used
	// (NoDefault says why); 0: none.
	DefaultPort int    `json:"defaultPort"`
	NoDefault   string `json:"noDefault"`
	// Its port in the container, its route on the gateway.
	Port  int    `json:"port"`
	Route string `json:"route"`
	// The host name its route is opened by, when it has one: a dev server has to answer to it.
	Host string `json:"host"`
	// Something on this machine listens on the port it has (LocalPort, else DefaultPort).
	Listening bool `json:"listening"`
	Pinned    bool `json:"pinned"`
	// Ports of this machine it cannot have: the stack publishes them (Docker holds them), or another
	// service has them as its local port; each with that service.
	Published map[int]string `json:"published"`
	Taken     map[int]string `json:"taken"`
	Env       []LocalEnv     `json:"env"`
	// The stack's services its environment names, and where this machine reaches them.
	Reach []LocalReach `json:"reach"`
	// Its environment there has localhost for the services of Reach by itself (IDEValues).
	Auto bool `json:"auto"`
	// What that environment leaves to the developer.
	Needs []LocalNeed `json:"needs"`
	// The service's entry in rihtim.yaml when the tab's settings differ from it: what "back to
	// rihtim.yaml" gives.
	File *LocalRunFile `json:"file,omitempty"`
	// rihtim.yaml and the tab's settings as they were read (Stamp): a save over newer ones is refused.
	Stamp string `json:"stamp"`
}

// LocalRunFile are the settings rihtim.yaml gives.
type LocalRunFile struct {
	Switch    bool           `json:"switch"`
	LocalPort int            `json:"localPort"`
	Env       []LocalEnvPair `json:"env"`
}

// LocalEnv is one variable of the service: its value in the container, and on the developer's
// machine (host_env), and a value for there when the container's names another service.
type LocalEnv struct {
	Key      string `json:"key"`
	Docker   string `json:"docker"`
	InDocker bool   `json:"inDocker"`
	Host     string `json:"host"`
	InHost   bool   `json:"inHost"`
	Suggest  string `json:"suggest"`
}

// LocalReach is a service of the stack a service's environment names (Keys), and where the
// developer's machine reaches it: HostPort, published by the stack itself (Published) or by rihtim
// for it; 0: not reached (host_port: 0).
type LocalReach struct {
	Service   string   `json:"service"`
	Port      int      `json:"port"`
	HostPort  int      `json:"hostPort"`
	Published bool     `json:"published"`
	Keys      []string `json:"keys"`
	// A Kafka that sends its clients on to this address, which only containers resolve.
	SendsTo string `json:"sendsTo"`
}

// LocalRunInput is what the Switch tab saves. Env is host_env, in order; a variable not in it is
// not in host_env.
type LocalRunInput struct {
	Switch    bool           `json:"switch"`
	LocalPort int            `json:"localPort"`
	Env       []LocalEnvPair `json:"env"`
	// The Stamp the input was made from.
	Stamp string `json:"stamp"`
}

type LocalEnvPair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ErrStale: rihtim.yaml changed since the input was read.
var ErrStale = errors.New("rihtim.yaml changed meanwhile (in the YAML tab, Configuration or an editor): reload and make the change again")

// ConfigStamp is a fingerprint of the workspace's rihtim.yaml as it is on disk, with what the Switch
// tab set over it.
func (s *Stack) ConfigStamp() string {
	data, err := os.ReadFile(config.FileIn(s.Root))
	if err != nil {
		return ""
	}
	local, _ := state.ReadLocal(s.Root)
	return stampOf(data, local)
}

func stampOf(data []byte, local map[string]state.Local) string {
	h := sha256.New()
	h.Write(data)
	if len(local) > 0 {
		b, _ := json.Marshal(local)
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// LocalRun reads a service's settings for the Switch tab.
func (s *Stack) LocalRun(name string) (LocalRun, error) {
	c, st, err := s.Load()
	if err != nil {
		return LocalRun{}, err
	}
	if c.IsVariant() {
		return LocalRun{}, errors.New("a variant: its services' settings are its base workspace's rihtim.yaml")
	}
	svc, err := service(c, name)
	if err != nil {
		return LocalRun{}, err
	}
	data, err := os.ReadFile(c.File)
	if err != nil {
		return LocalRun{}, err
	}
	written, err := serviceSettings(data, svc.Name)
	if err != nil {
		return LocalRun{}, err
	}
	set := withLocal(written, st.Local[svc.Name])
	out := LocalRun{Service: svc.Name, Switch: set.Switch, Port: svc.Port, Route: svc.Route,
		Pinned: st.IsPinned(svc.Name), Stamp: stampOf(data, st.Local), Published: map[int]string{}, Taken: map[int]string{}}
	if carried, _ := generate.CarriedRouters(c, st); carried[svc.Name] {
		out.Route, out.Host = svc.Routers.Route, svc.Routers.Host
	}
	if set.LocalPort != nil {
		out.LocalPort = *set.LocalPort
	}
	if _, over := st.Local[svc.Name]; over {
		out.File = &LocalRunFile{Switch: written.Switch, LocalPort: portOf(written), Env: pairsOf(written.HostEnv)}
	}

	// The default: what the workspace gives the service once local_port (and switch, which needs
	// it) is not in its entry.
	out.DefaultPort = svc.LocalPort
	if set.LocalPort != nil {
		bare := maps.Clone(st.Local)
		if bare == nil {
			bare = map[string]state.Local{}
		}
		off, none := false, 0
		bare[svc.Name] = state.Local{Switch: &off, Port: &none, Env: st.Local[svc.Name].Env}
		if c2, err := config.ParseWith(data, c.FileDir(), c.Vars, bare); err == nil {
			if s2 := c2.Service(svc.Name); s2 != nil {
				out.DefaultPort = s2.LocalPort
			}
		}
	}
	if ports, err := hostPorts(c, st); err == nil {
		out.Published = ports
	}
	for _, o := range c.Services {
		if o.Name != svc.Name && o.LocalPort > 0 {
			out.Taken[o.LocalPort] = o.Name
		}
	}
	if out.DefaultPort == 0 {
		switch {
		case svc.Route == "" && !svc.HasRouterLabels():
			out.NoDefault = i18n.T("it has no route on the gateway: give the port your process listens on")
		case svc.Port == 0:
			out.NoDefault = i18n.T("its container has no single port: give the port your process listens on")
		case svc.Port < 1024:
			out.NoDefault = i18n.F("its container port %d is below 1024: give another one", svc.Port)
		case out.Published[svc.Port] != "":
			out.NoDefault = i18n.F("its container port %d is published by %s: Docker holds it on this machine, give another one", svc.Port, out.Published[svc.Port])
		case out.Taken[svc.Port] != "":
			out.NoDefault = i18n.F("its container port %d is %s's local port: give another one", svc.Port, out.Taken[svc.Port])
		default:
			out.NoDefault = i18n.T("give the port your process listens on")
		}
	}
	port := out.LocalPort
	if port == 0 {
		port = out.DefaultPort
	}
	out.Listening = port > 0 && Listening(port)

	// The container's variables, then those only host_env has. A value naming another service of
	// the stack has one for this machine: localhost, on the port it reaches that service on.
	docker := svc.Env.With(st.Env[svc.Name])
	reach := map[string]*LocalReach{}
	for _, r := range c.HostEnvRefs(svc, docker) {
		k := fmt.Sprintf("%s:%d", r.Service, r.Port)
		if reach[k] == nil {
			n := c.HostAddress(r.Service, r.Port)
			published := false
			if o := c.Service(r.Service); o != nil && o.Published(r.Port) == n && n > 0 {
				published = true
			}
			reach[k] = &LocalReach{Service: r.Service, Port: r.Port, HostPort: n, Published: published, SendsTo: c.KafkaNames[k]}
		}
		if !slices.Contains(reach[k].Keys, r.Key) {
			reach[k].Keys = append(reach[k].Keys, r.Key)
		}
	}
	for _, r := range reach {
		out.Reach = append(out.Reach, *r)
	}
	sort.Slice(out.Reach, func(i, j int) bool {
		a, b := out.Reach[i], out.Reach[j]
		return a.Service < b.Service || a.Service == b.Service && a.Port < b.Port
	})
	out.Auto = c.IsCompose()
	out.Needs = localNeeds(c, svc, docker, set.HostEnv, port)
	suggest := machineValues(c, svc, docker)
	seen := map[string]bool{}
	for _, p := range docker {
		e := LocalEnv{Key: p.Key, Docker: p.Value, InDocker: true, Suggest: suggest[p.Key]}
		e.Host, e.InHost = set.HostEnv.Get(p.Key)
		seen[p.Key] = true
		out.Env = append(out.Env, e)
	}
	for _, p := range set.HostEnv {
		if !seen[p.Key] {
			out.Env = append(out.Env, LocalEnv{Key: p.Key, Host: p.Value, InHost: true})
		}
	}
	return out, nil
}

// SaveLocalRun keeps a service's switch, local_port and host_env in Rıhtım's own state, where they are
// not as rihtim.yaml has them; neither that file nor the project's is written. ApplyLocalRun brings a
// running stack up to it.
func (s *Stack) SaveLocalRun(name string, in LocalRunInput) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	if c.IsVariant() {
		return errors.New("a variant: its services' settings are its base workspace's rihtim.yaml")
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	if in.Stamp != "" && in.Stamp != stampOf(data, st.Local) {
		return ErrStale
	}
	keys := map[string]bool{}
	for _, p := range in.Env {
		if !envKeyRe.MatchString(p.Key) {
			return fmt.Errorf("%q is not a variable name (letters, digits, _)", p.Key)
		}
		if keys[p.Key] {
			return fmt.Errorf("%s is given twice", p.Key)
		}
		keys[p.Key] = true
	}
	if in.LocalPort < 0 || in.LocalPort > 65535 {
		return fmt.Errorf("%d is not a port", in.LocalPort)
	}
	written, err := serviceSettings(data, svc.Name)
	if err != nil {
		return err
	}
	set := func(all map[string]state.Local) map[string]state.Local {
		if all == nil {
			all = map[string]state.Local{}
		}
		if l := localOver(written, in); l.Empty() {
			delete(all, svc.Name)
		} else {
			all[svc.Name] = l
		}
		return all
	}
	if _, err := config.ParseWith(data, c.FileDir(), c.Vars, set(maps.Clone(st.Local))); err != nil {
		return err
	}
	_, err = s.Store.Update(func(st *state.State) { st.Local = set(st.Local) })
	return err
}

func portOf(set config.ServiceSettings) int {
	if set.LocalPort == nil {
		return 0
	}
	return *set.LocalPort
}

// localOver is what of in is not as rihtim.yaml has it (written).
func localOver(written config.ServiceSettings, in LocalRunInput) state.Local {
	var l state.Local
	if in.Switch != written.Switch {
		l.Switch = &in.Switch
	}
	if in.LocalPort != portOf(written) {
		l.Port = &in.LocalPort
	}
	env := map[string]*string{}
	for _, p := range written.HostEnv {
		env[p.Key] = nil
	}
	for _, p := range in.Env {
		if v, ok := written.HostEnv.Get(p.Key); ok && v == p.Value {
			delete(env, p.Key)
		} else {
			env[p.Key] = &p.Value
		}
	}
	if len(env) > 0 {
		l.Env = env
	}
	return l
}

// withLocal is a service's entry with l over it.
func withLocal(set config.ServiceSettings, l state.Local) config.ServiceSettings {
	if l.Switch != nil {
		set.Switch = *l.Switch
	}
	if l.Port != nil {
		if set.LocalPort = l.Port; *l.Port == 0 {
			set.LocalPort = nil
		}
	}
	values := map[string]string{}
	var env config.Pairs
	for _, p := range set.HostEnv {
		if v, over := l.Env[p.Key]; !over || v != nil {
			env = append(env, p)
		}
	}
	for k, v := range l.Env {
		if v != nil {
			values[k] = *v
		}
	}
	set.HostEnv = env.With(values)
	return set
}

// SwitchSettings are what of rihtim.yaml the switch and the gateway's routes follow, by service:
// switch, local_port, route. ApplyLocalRun is needed when they change.
func SwitchSettings(c *config.Config) map[string]string {
	out := map[string]string{}
	for _, svc := range c.Services {
		out[svc.Name] = fmt.Sprintf("%t %d %s", svc.Switch, svc.LocalPort, svc.Route)
		if svc.Routers != nil {
			out[svc.Name] += svc.Routers.Route
		}
		for _, a := range c.HostAccessOf(svc.Name) {
			out[svc.Name] += fmt.Sprintf(" 127.0.0.1:%d:%d", a.HostPort, a.Port)
		}
	}
	return out
}

// ApplyLocalRun brings a running stack up to rihtim.yaml's switch settings: the switch and the
// gateway, the containers of services switched no more (unswitched) that the switch had left
// stopped, and the running containers of services whose ports published for the developer's
// machine changed (reached), made again with them. Nothing starts that was not running.
func (s *Stack) ApplyLocalRun(ctx context.Context, out io.Writer, unswitched, reached []string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	var restart []string
	for _, name := range unswitched {
		svc := c.Service(name)
		if svc == nil || svc.Switch {
			continue
		}
		if st.IsPinned(svc.Name) {
			if st, err = s.Store.Update(func(st *state.State) { st.Pinned = state.Set(st.Pinned, svc.Name, false) }); err != nil {
				return err
			}
		}
		if generate.Enabled(svc, st) && !st.IsStopped(svc.Name) {
			restart = append(restart, svc.Name)
		}
	}
	if err := s.refreshGenerated(ctx, c, st, out); err != nil {
		return err
	}
	stackUp := false
	for _, g := range generated(c) {
		stackUp = stackUp || s.running(ctx, c.Project, g)
	}
	if !stackUp {
		fmt.Fprintln(out, "The stack is not running: it takes it when it starts.")
		return nil
	}
	remade, err := s.remakeForRouters(ctx, c, st, out)
	if err != nil {
		return err
	}
	for _, name := range restart {
		if !s.running(ctx, c.Project, name) {
			fmt.Fprintf(out, "%s is switched no more: its container starts again\n", name)
			if err := s.compose(ctx, c, st, out, "up", "-d", name); err != nil {
				return err
			}
		}
	}
	for _, name := range reached {
		svc := c.Service(name)
		if svc == nil || slices.Contains(restart, name) || slices.Contains(remade, name) || !s.running(ctx, c.Project, name) {
			continue
		}
		var ports []string
		for _, a := range c.HostAccessOf(name) {
			ports = append(ports, fmt.Sprintf("localhost:%d", a.HostPort))
		}
		if len(ports) > 0 {
			fmt.Fprintf(out, "%s is reached from this machine on %s: its container is made again\n", name, strings.Join(ports, ", "))
		} else {
			fmt.Fprintf(out, "%s is reached from this machine no more: its container is made again\n", name)
		}
		if err := s.compose(ctx, c, st, out, "up", "-d", "--no-deps", name); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "The switch and the gateway have it now.")
	return nil
}

// remakeForRouters makes again the containers whose Traefik routers the switch carries since (the
// service got a port on this machine), or no more: the labels are the container's otherwise, and a
// container cannot change its own. A stopped one stays stopped.
func (s *Stack) remakeForRouters(ctx context.Context, c *config.Config, st state.State, out io.Writer) ([]string, error) {
	if c.Gateway.Kind != config.Traefik {
		return nil, nil
	}
	list, err := run.Output(ctx, "", "docker", "ps", "-a", "--filter", "label=com.docker.compose.project="+c.Project,
		"--format", `{{.Label "com.docker.compose.service"}}	{{.State}}	{{.Labels}}`)
	if err != nil {
		return nil, err
	}
	carried, _ := generate.CarriedRouters(c, st)
	var remade []string
	for _, line := range strings.Split(strings.TrimSpace(list), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 {
			continue
		}
		svc := c.Service(f[0])
		if svc == nil || !generate.Enabled(svc, st) || slices.Contains(remade, svc.Name) {
			continue
		}
		if has := strings.Contains(f[2], "traefik.http.routers."); has == (svc.HasRouterLabels() && !carried[svc.Name] && len(svc.RouteLabels) == 0) {
			continue
		}
		fmt.Fprintf(out, "%s: its container is made again, for its Traefik routers\n", svc.Name)
		args := []string{"up", "-d", "--no-deps", svc.Name}
		if f[1] != "running" {
			args = []string{"up", "--no-start", "--no-deps", svc.Name}
		}
		if err := s.compose(ctx, c, st, out, args...); err != nil {
			return remade, err
		}
		remade = append(remade, svc.Name)
	}
	return remade, nil
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// serviceSettings is a service's entry of rihtim.yaml.
func serviceSettings(data []byte, name string) (config.ServiceSettings, error) {
	var set config.ServiceSettings
	text, err := config.Section(data, "services", name)
	if errors.Is(err, config.ErrNoSection) {
		return set, nil
	}
	if err != nil {
		return set, err
	}
	var entry map[string]config.ServiceSettings
	doc, err := config.ParseSection(data, text)
	if err == nil {
		err = doc.Decode(&entry)
	}
	if err != nil {
		return set, fmt.Errorf("services.%s of rihtim.yaml: %w", name, err)
	}
	return entry[name], nil
}

func pairsOf(p config.Pairs) []LocalEnvPair {
	out := make([]LocalEnvPair, 0, len(p))
	for _, x := range p {
		out = append(out, LocalEnvPair{Key: x.Key, Value: x.Value})
	}
	return out
}
