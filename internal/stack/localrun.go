package stack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// LocalRun is how a service runs on the developer's machine, as its entry in rihtim.yaml says:
// the port it listens on there (local_port), whether its container stops meanwhile (switch), and
// its environment there (host_env). The app's Switch tab shows and edits it.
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
	// rihtim.yaml as it was read (Stamp): a save over a newer one is refused.
	Stamp string `json:"stamp"`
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

// ConfigStamp is a fingerprint of the workspace's rihtim.yaml as it is on disk.
func (s *Stack) ConfigStamp() string {
	data, err := os.ReadFile(config.FileIn(s.Root))
	if err != nil {
		return ""
	}
	return stampOf(data)
}

func stampOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// LocalRun reads a service's entry of rihtim.yaml for the Switch tab.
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
	set, err := serviceSettings(data, svc.Name)
	if err != nil {
		return LocalRun{}, err
	}
	out := LocalRun{Service: svc.Name, Switch: set.Switch, Port: svc.Port, Route: svc.Route,
		Pinned: st.IsPinned(svc.Name), Stamp: stampOf(data), Published: map[int]string{}, Taken: map[int]string{}}
	if carried, _ := generate.CarriedRouters(c, st); carried[svc.Name] {
		out.Route, out.Host = svc.Routers.Route, svc.Routers.Host
	}
	if set.LocalPort != nil {
		out.LocalPort = *set.LocalPort
	}

	// The default: what the workspace gives the service once local_port (and switch, which needs
	// it) is not in its entry.
	out.DefaultPort = svc.LocalPort
	if set.LocalPort != nil {
		if bare, err := writeLocalRun(data, svc.Name, LocalRunInput{Env: pairsOf(set.HostEnv)}); err == nil {
			if c2, err := config.Parse(bare, c.FileDir(), c.Vars); err == nil {
				if s2 := c2.Service(svc.Name); s2 != nil {
					out.DefaultPort = s2.LocalPort
				}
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

// SaveLocalRun writes a service's switch, local_port and host_env into its entry of rihtim.yaml;
// the rest of the file stays as it is. ApplyLocalRun brings a running stack up to it.
func (s *Stack) SaveLocalRun(name string, in LocalRunInput) error {
	c, _, err := s.Load()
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
	if in.Stamp != "" && in.Stamp != stampOf(data) {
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
	updated, err := writeLocalRun(data, svc.Name, in)
	if err != nil {
		return err
	}
	if _, err := config.Parse(updated, c.FileDir(), c.Vars); err != nil {
		return err
	}
	if bytes.Equal(updated, data) {
		return nil
	}
	return files.Overwrite(c.File, updated, 0o644)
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

// writeLocalRun sets switch, local_port and host_env in the service's entry of rihtim.yaml (data),
// leaving its other keys, their comments and the rest of the file as they are; one that is off
// (false, 0, no variables) is taken out.
func writeLocalRun(data []byte, name string, in LocalRunInput) ([]byte, error) {
	text, err := config.Section(data, "services", name)
	if errors.Is(err, config.ErrNoSection) {
		text = name + ":\n"
	} else if err != nil {
		return nil, err
	}
	doc, err := config.ParseSection(data, text)
	if err != nil {
		return nil, fmt.Errorf("services.%s of rihtim.yaml: %w", name, err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || len(doc.Content[0].Content) != 2 {
		return nil, fmt.Errorf("services.%s of rihtim.yaml is not an entry", name)
	}
	entry := doc.Content[0].Content[1]
	if entry.Kind != yaml.MappingNode {
		if entry.Kind == yaml.ScalarNode && (entry.Tag == "!!null" || entry.Value == "") {
			*entry = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: entry.HeadComment, LineComment: entry.LineComment}
		} else {
			return nil, fmt.Errorf("services.%s of rihtim.yaml is not a mapping", name)
		}
	}
	if in.Switch {
		setKey(entry, "switch", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	} else {
		deleteKey(entry, "switch")
	}
	if in.LocalPort > 0 {
		setKey(entry, "local_port", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(in.LocalPort)})
	} else {
		deleteKey(entry, "local_port")
	}
	if len(in.Env) > 0 {
		env := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		old := childNode(entry, "host_env")
		for _, p := range in.Env {
			k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p.Key}
			v := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p.Value}
			// A variable kept keeps its comments.
			if old != nil && old.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(old.Content); i += 2 {
					if old.Content[i].Value == p.Key {
						k.HeadComment, k.LineComment, k.FootComment = old.Content[i].HeadComment, old.Content[i].LineComment, old.Content[i].FootComment
						v.LineComment = old.Content[i+1].LineComment
					}
				}
			}
			env.Content = append(env.Content, k, v)
		}
		setKey(entry, "host_env", env)
	} else {
		deleteKey(entry, "host_env")
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return config.ReplaceSection(data, buf.String(), "services", name)
}

func childNode(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setKey sets key's value in the mapping, in its place (with its comments) if it is there, else at
// the end.
func setKey(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			if v.Kind == yaml.ScalarNode {
				v.LineComment = m.Content[i+1].LineComment
			}
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

func deleteKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}
