// Package plugins is Rıhtım's catalog of extensions: services every workspace can use (AKHQ,
// RedisInsight…), installed from a ready compose file into a project of their own (rihtim-common),
// apart from any workspace. An extension that needs a service (Kafka, Redis) is connected to the
// open workspace's, found in its compose project, and to the ones added by hand; it joins the
// workspace's network to reach it, and follows the workspace when another one is opened.
package plugins

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/i18n"
	portpkg "github.com/chtcngz/rihtim/internal/port"
	"github.com/chtcngz/rihtim/internal/run"
)

// Project is the compose project the extensions run in.
const Project = "rihtim-common"

//go:embed catalog
var catalogFS embed.FS

// Plugin is an extension of the catalog (catalog/<id>/manifest.yaml).
type Plugin struct {
	ID            string   `yaml:"id" json:"id"`
	Name          string   `yaml:"name" json:"name"`
	Description   string   `yaml:"description" json:"description"`
	Homepage      string   `yaml:"homepage" json:"homepage"`
	Version       string   `yaml:"version" json:"version"`
	Needs         []string `yaml:"needs" json:"needs"`
	Service       string   `yaml:"service" json:"service"`
	Port          int      `yaml:"port" json:"port"`
	ContainerPort int      `yaml:"container_port" json:"containerPort"`
	// Config is the file Rıhtım writes into generated/ from the connections.
	Config string `yaml:"config" json:"configFile"`
}

// Services an extension connects to.
const (
	NeedKafka = "kafka"
	NeedRedis = "redis"
)

// need is the service the extension connects to ("": none).
func (p Plugin) need() string {
	for _, n := range p.Needs {
		if n == NeedKafka || n == NeedRedis {
			return n
		}
	}
	return ""
}

func (p Plugin) needsKafka() bool { return p.need() == NeedKafka }

// configFile is the extension's configuration, as Rıhtım writes it from the connections.
func (p Plugin) configFile(conns []Conn) ([]byte, error) {
	switch p.need() {
	case NeedKafka:
		return AKHQConfig(conns)
	case NeedRedis:
		return RedisInsightConfig(conns)
	}
	return nil, nil
}

// What a need is called, to tell it.
func needName(need string) string {
	switch need {
	case NeedKafka:
		return "Kafka"
	case NeedRedis:
		return "Redis"
	}
	return need
}

// Catalog is every extension Rıhtım can install, by name.
func Catalog() []Plugin {
	entries, _ := fs.ReadDir(catalogFS, "catalog")
	var out []Plugin
	for _, e := range entries {
		data, err := catalogFS.ReadFile(path.Join("catalog", e.Name(), "manifest.yaml"))
		if err != nil {
			continue
		}
		var p Plugin
		if yaml.Unmarshal(data, &p) == nil && p.ID != "" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func find(id string) (Plugin, error) {
	for _, p := range Catalog() {
		if p.ID == id {
			return p, nil
		}
	}
	return Plugin{}, fmt.Errorf("no extension %q in the catalog", id)
}

// Connection is a Kafka (or a Redis) an extension connects to.
type Connection struct {
	Name string `json:"name"`
	// host:port[,host:port…] as a container reaches it (a Redis: its host:port).
	Bootstrap string `json:"bootstrap"`
	// The Docker network joined to reach it ("": none, the broker is reached by its address).
	Network string `json:"network,omitempty"`
	// PLAINTEXT (""), SSL, SASL_PLAINTEXT, SASL_SSL; with SASL, a mechanism (PLAIN,
	// SCRAM-SHA-256, SCRAM-SHA-512) and its user.
	Protocol       string `json:"protocol,omitempty"`
	Mechanism      string `json:"mechanism,omitempty"`
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
	SchemaRegistry string `json:"schemaRegistry,omitempty"`
	// A Redis: TLS, and the database's index.
	TLS bool `json:"tls,omitempty"`
	DB  int  `json:"db,omitempty"`
}

// Installed is an installed extension's settings, kept in plugins.json.
type Installed struct {
	Version string `json:"version"`
	Port    int    `json:"port"`
	// The developer stopped it: it stays stopped, whatever the workspace.
	Stopped bool `json:"stopped,omitempty"`
	// Connections added by hand (brokers, Redis servers): always connected, whichever workspace is
	// open.
	Manual []Connection `json:"manual,omitempty"`
	// Each workspace's own Kafka (or Redis), by its folder, given by hand where none was found (or to correct
	// the one found). It is that workspace's alone.
	Workspaces map[string]Connection `json:"workspaces,omitempty"`
	// What went wrong the last time, shown on its card until the next change (a port that could
	// not be had…).
	Problem string `json:"problem,omitempty"`
	// PullFailed: the image could not be pulled the last time (the card offers to load it from a
	// file, or the registry settings).
	PullFailed bool `json:"pullFailed,omitempty"`
}

type stateFile struct {
	Plugins map[string]*Installed `json:"plugins"`
}

// Workspace is what an extension needs of the open workspace.
type Workspace struct {
	Root     string
	Project  string
	Clusters []Cluster
	// Redis are its Redis servers, one database each.
	Redis []Cluster
	// Networks are the Docker networks its compose project declares.
	Networks []string
}

// WorkspaceOf reads the workspace's Kafka, Redis and networks from its configuration.
func WorkspaceOf(root string, c *config.Config) *Workspace {
	if c == nil {
		return nil
	}
	return &Workspace{Root: root, Project: c.Project, Clusters: DiscoverKafka(c), Redis: DiscoverRedis(c), Networks: ProjectNetworks(c)}
}

// found is what the workspace runs of a need.
func (ws *Workspace) found(need string) []Cluster {
	if ws == nil {
		return nil
	}
	switch need {
	case NeedKafka:
		return ws.Clusters
	case NeedRedis:
		return ws.Redis
	}
	return nil
}

// Manager installs, runs and connects the extensions. Its files are in Dir: plugins.json and a
// folder for each extension (compose.yml, .env, generated/).
type Manager struct {
	Dir string
	// Ensure, where it is set, gets an extension's image before its container is made: through the
	// registries Rıhtım pulls from (internal/pull), with the progress the app shows. Without it,
	// docker compose pulls it.
	Ensure func(ctx context.Context, image, reason string, out io.Writer) error
	mu     sync.Mutex
}

// DefaultDir is %APPDATA%\rihtim\common (~/.config/rihtim/common).
func DefaultDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "common")
}

func New(dir string) *Manager { return &Manager{Dir: dir} }

func (m *Manager) statePath() string { return filepath.Join(m.Dir, "plugins.json") }

func (m *Manager) load() stateFile {
	st := stateFile{Plugins: map[string]*Installed{}}
	if data, err := os.ReadFile(m.statePath()); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	if st.Plugins == nil {
		st.Plugins = map[string]*Installed{}
	}
	return st
}

// save: the file holds the passwords of the brokers added by hand, for this user only.
func (m *Manager) save(st stateFile) error {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(m.statePath(), append(data, '\n'), 0o600)
}

func (m *Manager) pluginDir(id string) string { return filepath.Join(m.Dir, id) }

// --- connections ---------------------------------------------------------------------------------

// Kinds of a connection.
const (
	KindAuto      = "auto"      // found in the open workspace
	KindWorkspace = "workspace" // given by hand for the open workspace
	KindManual    = "manual"    // added by hand, for every workspace
)

// Conn is a connection as an extension uses it, with where it comes from.
type Conn struct {
	Connection
	Kind string `json:"kind"`
	// Found is what was found in the workspace, when a connection given by hand replaces it.
	Found string `json:"found,omitempty"`
	// Attached: the extension is on its network (or it needs none).
	Attached bool `json:"attached"`
	// NetworkMissing: its network does not exist yet (the workspace has not started).
	NetworkMissing bool `json:"networkMissing,omitempty"`
	// Service is the workspace's compose service it was found as.
	Service string `json:"service,omitempty"`
	// homebound: its broker tells its clients to come to localhost (Cluster.Homebound).
	homebound string
}

var nameRe = regexp.MustCompile(`[^a-z0-9._-]+`)

// ConnName makes a name AKHQ takes as a cluster's (in its URLs), RedisInsight as a database's id.
func ConnName(s string) string {
	s = strings.Trim(nameRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-")
	if s == "" {
		return "kafka"
	}
	return s
}

// connections: the open workspace's Kafka or Redis (the one given by hand for it, else the ones
// found), then the ones added by hand.
func connections(need string, inst *Installed, ws *Workspace) []Conn {
	var out []Conn
	if ws != nil {
		clusters := ws.found(need)
		found := ""
		if len(clusters) > 0 {
			found = clusters[0].Bootstrap
		}
		if own, ok := inst.Workspaces[ws.Root]; ok && strings.TrimSpace(own.Bootstrap) != "" {
			own.Name = ConnName("ws-" + ws.Project)
			own.Bootstrap = hostAddress(own.Bootstrap)
			out = append(out, Conn{Connection: own, Kind: KindWorkspace, Found: found})
		} else {
			for i, cl := range clusters {
				name := "ws-" + ws.Project
				if i > 0 {
					name += "-" + cl.Services[0]
				}
				conn := Conn{Kind: KindAuto, Service: cl.Services[0], Connection: Connection{
					Name: ConnName(name), Bootstrap: cl.Bootstrap, Network: cl.Network, Protocol: cl.Protocol, Password: cl.Password,
				}}
				if len(cl.Homebound) > 0 {
					conn.homebound = cl.Homebound[0]
				}
				out = append(out, conn)
			}
		}
	}
	taken := map[string]bool{}
	for _, c := range out {
		taken[c.Name] = true
	}
	for _, c := range inst.Manual {
		if strings.TrimSpace(c.Bootstrap) == "" {
			continue
		}
		c.Name = ConnName(c.Name)
		for taken[c.Name] {
			c.Name += "-manual"
		}
		taken[c.Name] = true
		c.Bootstrap = hostAddress(c.Bootstrap)
		out = append(out, Conn{Connection: c, Kind: KindManual})
	}
	return out
}

// hostAddress: localhost, from a container, is the container itself; the machine is
// host.docker.internal.
func hostAddress(bootstrap string) string {
	parts := strings.Split(bootstrap, ",")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		host, port, ok := strings.Cut(p, ":")
		if ok && (host == "localhost" || host == "127.0.0.1") {
			p = "host.docker.internal:" + port
		}
		parts[i] = p
	}
	return strings.Join(parts, ",")
}

// AKHQConfig is AKHQ's application.yml for the connections.
func AKHQConfig(conns []Conn) ([]byte, error) {
	type props = map[string]string
	clusters := map[string]any{}
	for _, c := range conns {
		p := props{"bootstrap.servers": c.Bootstrap}
		if c.Protocol != "" && c.Protocol != "PLAINTEXT" {
			p["security.protocol"] = c.Protocol
		}
		if strings.HasPrefix(c.Protocol, "SASL") {
			mech := c.Mechanism
			if mech == "" {
				mech = "PLAIN"
			}
			p["sasl.mechanism"] = mech
			module := "org.apache.kafka.common.security.plain.PlainLoginModule"
			if strings.HasPrefix(mech, "SCRAM") {
				module = "org.apache.kafka.common.security.scram.ScramLoginModule"
			}
			p["sasl.jaas.config"] = fmt.Sprintf(`%s required username="%s" password="%s";`, module, jaasQuote(c.Username), jaasQuote(c.Password))
		}
		cluster := map[string]any{"properties": p}
		if c.SchemaRegistry != "" {
			cluster["schema-registry"] = map[string]string{"url": c.SchemaRegistry}
		}
		clusters[c.Name] = cluster
	}
	doc := map[string]any{
		"micronaut": map[string]any{"server": map[string]any{"port": 8080}},
		"akhq":      map[string]any{"connections": clusters},
	}
	var b bytes.Buffer
	b.WriteString("# Written by Rıhtım from the extension's connections: edits here are overwritten.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func jaasQuote(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

// --- status --------------------------------------------------------------------------------------

// Status is an extension of the catalog as the Extensions page shows it.
type Status struct {
	Plugin
	Installed bool `json:"installed"`
	// running | stopped (by the developer) | waiting (no connection: not started) | created |
	// failed (its container was made and did not start, or stopped by itself) | absent
	State   string `json:"state"`
	URL     string `json:"url"`
	Port    int    `json:"port"`
	Problem string `json:"problem,omitempty"`
	// Image is the image its container runs (tchiotludo/akhq:0.29.2); PullFailed: it could not be
	// pulled the last time.
	Image      string `json:"image,omitempty"`
	PullFailed bool   `json:"pullFailed,omitempty"`
	// The open workspace's project ("" when none is open).
	Workspace   string `json:"workspace"`
	Connections []Conn `json:"connections"`
	// The workspace's Kafka (Redis) given by hand, and the ones found there.
	WorkspaceKafka *Connection  `json:"workspaceKafka,omitempty"`
	Found          []Cluster    `json:"found"`
	Manual         []Connection `json:"manual"`
	// The networks of the workspace, to pick from when its Kafka is given by hand.
	Networks []string `json:"networks"`
	Config   string   `json:"config,omitempty"`
}

// List tells every extension of the catalog: installed or not, its state and connections.
func (m *Manager) List(ctx context.Context, ws *Workspace) []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.load()
	var out []Status
	for _, p := range Catalog() {
		s := Status{Plugin: p, Port: p.Port, Found: []Cluster{}, Manual: []Connection{}, Networks: []string{}, Connections: []Conn{}}
		if ws != nil {
			s.Workspace = ws.Project
			s.Found = append(s.Found, ws.found(p.need())...)
			s.Networks = append(s.Networks, ws.Networks...)
		}
		inst := st.Plugins[p.ID]
		if inst == nil {
			s.State = "absent"
			out = append(out, s)
			continue
		}
		s.Installed = true
		s.Image = m.image(p)
		s.PullFailed = inst.PullFailed
		s.Port = inst.Port
		s.URL = fmt.Sprintf("http://localhost:%d", inst.Port)
		s.Manual = append(s.Manual, inst.Manual...)
		if ws != nil {
			if own, ok := inst.Workspaces[ws.Root]; ok {
				own := own
				s.WorkspaceKafka = &own
			}
		}
		conns := connections(p.need(), inst, ws)
		id, cstate := containerState(ctx, p.ID)
		running := cstate == "running" || cstate == "restarting"
		var on map[string]bool
		if id != "" {
			on = setOf(docker.ContainerNetworks(ctx, id))
		}
		for _, c := range conns {
			c.Attached = c.Network == "" || on[c.Network]
			if c.Network != "" && !networkExists(ctx, c.Network) {
				c.NetworkMissing = true
			}
			s.Connections = append(s.Connections, c)
		}
		if p.Config != "" {
			if data, err := os.ReadFile(filepath.Join(m.pluginDir(p.ID), "generated", p.Config)); err == nil {
				s.Config = string(data)
			}
		}
		if p.need() == NeedRedis && len(conns) > 0 {
			// RedisInsight opens on the workspace's database, not on its list.
			s.URL += "/" + riID(conns[0]) + "/browser"
		}
		s.Problem = inst.Problem
		switch {
		case running:
			s.State = "running"
		case inst.Stopped:
			s.State = "stopped"
		case p.need() != "" && len(conns) == 0:
			s.State = "waiting"
			redis := p.need() == NeedRedis
			switch {
			case ws == nil && redis:
				s.Problem = i18n.T("No workspace is open and no server was added by hand.")
			case ws == nil:
				s.Problem = i18n.T("No workspace is open and no broker was added by hand.")
			case redis:
				s.Problem = i18n.F("No Redis was found in the workspace %s. Give its address, or add a server by hand.", ws.Project)
			default:
				s.Problem = i18n.F("No %s was found in the workspace %s. Give its address, or add a broker by hand.", needName(p.need()), ws.Project)
			}
		case id != "" && (cstate == "exited" || cstate == "dead" || (cstate == "created" && startError(ctx, id) != "")):
			// Not "starting": docker made the container and could not start it (a port taken…),
			// or it stopped by itself.
			s.State = "failed"
			if s.Problem == "" {
				if why := startError(ctx, id); why != "" {
					s.Problem = i18n.F("Its container did not start: %s", i18n.Error(why))
				} else {
					s.Problem = i18n.F("Its container stopped by itself (%s): see its logs.", cstate)
				}
			}
		default:
			s.State = "created"
		}
		out = append(out, s)
	}
	return out
}

func setOf(items []string) map[string]bool {
	out := map[string]bool{}
	for _, i := range items {
		out[i] = true
	}
	return out
}

// container is the extension's container in the common project, and whether it runs.
func container(ctx context.Context, id string) (string, bool) {
	cid, state := containerState(ctx, id)
	return cid, state == "running" || state == "restarting"
}

// containerState is the extension's container in the common project and its state (created,
// running, exited…).
func containerState(ctx context.Context, id string) (string, string) {
	text, err := run.Output(ctx, "", "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+Project,
		"--filter", "label=com.docker.compose.service="+id,
		"--format", "{{.ID}} {{.State}}")
	if err != nil {
		return "", ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	cid, state, _ := strings.Cut(line, " ")
	return cid, state
}

// startError is why docker could not start the container ("" when it did not say).
func startError(ctx context.Context, cid string) string {
	text, err := run.Output(ctx, "", "docker", "inspect", "--format", "{{.State.Error}}", cid)
	if err != nil {
		return ""
	}
	return dockerReason(text)
}

func networkExists(ctx context.Context, name string) bool {
	_, err := run.Output(ctx, "", "docker", "network", "inspect", "--format", "{{.Name}}", name)
	return err == nil
}

// --- install, remove, start, stop ----------------------------------------------------------------

// Install copies the extension's compose file from the catalog into its folder and starts it,
// connected to the open workspace's Kafka or Redis.
func (m *Manager) Install(ctx context.Context, id string, ws *Workspace, out io.Writer) error {
	p, err := find(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	st := m.load()
	inst := st.Plugins[id]
	if inst == nil {
		inst = &Installed{Port: p.Port}
		st.Plugins[id] = inst
	}
	inst.Version = p.Version
	inst.Stopped = false
	inst.Problem = ""
	inst.PullFailed = false
	if err := m.writeFiles(p, inst); err != nil {
		m.mu.Unlock()
		return err
	}
	if err := m.save(st); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	fmt.Fprintf(out, "%s %s installed in %s\n", p.Name, p.Version, m.pluginDir(id))
	return m.Sync(ctx, ws, out)
}

// writeFiles writes compose.yml from the catalog and .env with the version and the port.
func (m *Manager) writeFiles(p Plugin, inst *Installed) error {
	dir := m.pluginDir(p.ID)
	if err := os.MkdirAll(filepath.Join(dir, "generated"), 0o755); err != nil {
		return err
	}
	compose, err := catalogFS.ReadFile(path.Join("catalog", p.ID, "compose.yml"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), compose, 0o644); err != nil {
		return err
	}
	env := fmt.Sprintf("# Written by Rıhtım.\n%s_VERSION=%s\n%s_PORT=%d\n", strings.ToUpper(p.ID), inst.Version, strings.ToUpper(p.ID), inst.Port)
	return os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o644)
}

func (m *Manager) compose(ctx context.Context, id string, out io.Writer, args ...string) error {
	full := append([]string{"compose", "-p", Project, "-f", "compose.yml"}, args...)
	// Each extension has its own file in the same project. Its siblings are
	// intentional, even on hosts configured to remove Compose orphans.
	cmd := run.Command(ctx, "docker", full...)
	cmd.Dir = m.pluginDir(id)
	cmd.Env = append(cmd.Environ(), "COMPOSE_REMOVE_ORPHANS=false", "COMPOSE_IGNORE_ORPHANS=true")
	cmd.Stdout, cmd.Stderr = out, out
	run.EndTree(cmd)
	if err := cmd.Run(); err != nil {
		return run.Error("docker", full, err, "")
	}
	return nil
}

// image is the image the extension's compose.yml runs, with its .env's version ("": unknown).
func (m *Manager) image(p Plugin) string {
	compose, err := os.ReadFile(filepath.Join(m.pluginDir(p.ID), "compose.yml"))
	if err != nil {
		return ""
	}
	envText, _ := os.ReadFile(filepath.Join(m.pluginDir(p.ID), ".env"))
	return composeImage(string(compose), p.Service, parseEnv(string(envText)))
}

// ensure gets the extension's image (Ensure) and keeps on its card whether that failed.
func (m *Manager) ensure(ctx context.Context, p Plugin, out io.Writer) error {
	image := m.image(p)
	if m.Ensure == nil || image == "" {
		return nil
	}
	err := m.Ensure(ctx, image, "extension "+p.Name, out)
	st := m.load()
	if inst := st.Plugins[p.ID]; inst != nil && (err != nil || inst.PullFailed) {
		inst.PullFailed, inst.Problem = err != nil, ""
		if err != nil {
			inst.Problem = i18n.F("Could not pull %s: %s", image, i18n.Error(err.Error()))
		}
		_ = m.save(st)
	}
	return err
}

// composeImage is the image: of the service in a compose file, ${NAME}, ${NAME:-default} and $NAME
// filled from env.
func composeImage(compose, service string, env map[string]string) string {
	in := false
	for _, line := range strings.Split(compose, "\n") {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 2 && strings.HasSuffix(trimmed, ":") {
			in = strings.TrimSuffix(trimmed, ":") == service
			continue
		}
		if in && strings.HasPrefix(trimmed, "image:") {
			v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "image:")), `"'`)
			return os.Expand(v, func(name string) string {
				key, def, hasDef := strings.Cut(name, ":-")
				if val := env[key]; val != "" {
					return val
				}
				if hasDef {
					return def
				}
				return ""
			})
		}
	}
	return ""
}

// parseEnv reads KEY=VALUE lines (.env), comments and blank lines left out.
func parseEnv(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

// Uninstall removes the extension's container and its folder; its settings go too.
func (m *Manager) Uninstall(ctx context.Context, id string, out io.Writer) error {
	p, err := find(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := os.Stat(filepath.Join(m.pluginDir(id), "compose.yml")); err == nil {
		if err := m.compose(ctx, id, out, "rm", "--stop", "--force", p.Service); err != nil {
			return err
		}
	} else if cid, _ := container(ctx, id); cid != "" {
		if _, err := run.Output(ctx, "", "docker", "rm", "--force", cid); err != nil {
			return err
		}
	}
	st := m.load()
	delete(st.Plugins, id)
	if err := m.save(st); err != nil {
		return err
	}
	if err := os.RemoveAll(m.pluginDir(id)); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s removed\n", p.Name)
	if len(st.Plugins) == 0 {
		removeNetwork(ctx, out)
	}
	return nil
}

// removeNetwork removes the common project's network once no extension is left: compose made it
// for them, and nothing else uses it.
func removeNetwork(ctx context.Context, out io.Writer) {
	name := Project + "_default"
	if !networkExists(ctx, name) {
		return
	}
	if _, err := run.Output(ctx, "", "docker", "network", "rm", name); err != nil {
		fmt.Fprintf(out, "warning: the network %s is left: %v\n", name, err)
		return
	}
	fmt.Fprintf(out, "network %s removed\n", name)
}

// SetStopped stops the extension and keeps it stopped (on: false), or lets it run again.
func (m *Manager) SetStopped(ctx context.Context, id string, stopped bool, ws *Workspace, out io.Writer) error {
	if err := m.update(id, func(inst *Installed) error { inst.Stopped = stopped; return nil }); err != nil {
		return err
	}
	return m.Sync(ctx, ws, out)
}

// SetWorkspaceConnection gives the workspace's Kafka or Redis by hand (nil: the one found is used
// again).
func (m *Manager) SetWorkspaceConnection(id, root string, c *Connection) error {
	return m.update(id, func(inst *Installed) error {
		if c == nil || strings.TrimSpace(c.Bootstrap) == "" {
			delete(inst.Workspaces, root)
			return nil
		}
		if root == "" {
			return errors.New("no workspace is open")
		}
		if inst.Workspaces == nil {
			inst.Workspaces = map[string]Connection{}
		}
		cc := *c
		cc.Bootstrap = strings.TrimSpace(cc.Bootstrap)
		inst.Workspaces[root] = cc
		return nil
	})
}

// SetManual replaces the connections added by hand.
func (m *Manager) SetManual(id string, conns []Connection) error {
	seen := map[string]bool{}
	var clean []Connection
	for _, c := range conns {
		c.Name = strings.TrimSpace(c.Name)
		c.Bootstrap = strings.TrimSpace(c.Bootstrap)
		if c.Bootstrap == "" {
			continue
		}
		if c.Name == "" {
			c.Name = c.Bootstrap
		}
		key := ConnName(c.Name)
		if seen[key] {
			return fmt.Errorf("two connections are named %s", c.Name)
		}
		seen[key] = true
		clean = append(clean, c)
	}
	return m.update(id, func(inst *Installed) error { inst.Manual = clean; return nil })
}

// CheckPort tells why the extension cannot move to port, nil when it can: not a port, or held by
// a container or a program on this machine. Its own container is not counted.
func (m *Manager) CheckPort(ctx context.Context, id string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("%d is not a port", port)
	}
	if _, err := find(id); err != nil {
		return err
	}
	self, _ := container(ctx, id)
	if why := portHolder(ctx, port, self); why != "" {
		return fmt.Errorf("port %d is %s: choose another one", port, why)
	}
	return nil
}

// PortCheck is what the port field shows while it is typed.
type PortCheck struct {
	Port int    `json:"port"`
	Free bool   `json:"free"`
	Why  string `json:"why,omitempty"`
	// A free port near it, when it is not (0: none found).
	Suggest int `json:"suggest,omitempty"`
}

// ProbePort tells whether the extension can move to port, and if not, a free port near it.
func (m *Manager) ProbePort(ctx context.Context, id string, port int) PortCheck {
	pc := PortCheck{Port: port}
	err := m.CheckPort(ctx, id, port)
	if err == nil {
		pc.Free = true
		return pc
	}
	pc.Why = err.Error()
	if port < 1 || port > 65535 {
		return pc
	}
	self, _ := container(ctx, id)
	current := 0
	m.mu.Lock()
	if inst := m.load().Plugins[id]; inst != nil {
		current = inst.Port
	}
	m.mu.Unlock()
	for p := port + 1; p <= 65535 && p <= port+100; p++ {
		if p != current && portHolder(ctx, p, self) == "" {
			pc.Suggest = p
			break
		}
	}
	return pc
}

// SetPort changes the port on this machine, after CheckPort, and makes the container again on it.
// When it does not start there, the old port is put back, the container is made again on it, and
// the card says what happened.
func (m *Manager) SetPort(ctx context.Context, id string, port int, ws *Workspace, out io.Writer) error {
	if err := m.CheckPort(ctx, id, port); err != nil {
		return err
	}
	p, _ := find(id)
	old := 0
	if err := m.update(id, func(inst *Installed) error {
		old = inst.Port
		inst.Port = port
		return m.writeFiles(p, inst)
	}); err != nil {
		return err
	}
	if old == port {
		return nil
	}
	fmt.Fprintf(out, "%s: moving from port %d to %d\n", p.Name, old, port)
	tail := &tailWriter{}
	err := m.Recreate(ctx, id, ws, io.MultiWriter(out, tail))
	if err == nil {
		return nil
	}
	why := tail.reason()
	if why == "" {
		why = err.Error()
	}
	fmt.Fprintf(out, "%s: it did not start on port %d (%s); going back to port %d\n", p.Name, port, why, old)
	if uerr := m.update(id, func(inst *Installed) error {
		inst.Port = old
		inst.Problem = i18n.F("Could not move to port %d: %s. It is back on port %d.", port, i18n.Error(why), old)
		return m.writeFiles(p, inst)
	}); uerr != nil {
		return errors.Join(err, uerr)
	}
	if rerr := m.Recreate(ctx, id, ws, out); rerr != nil {
		return fmt.Errorf("port %d: %s; going back to port %d failed too: %w", port, why, old, rerr)
	}
	return fmt.Errorf("port %d: %s; it is back on port %d", port, why, old)
}

// portHolder tells what holds port on this machine ("" when nothing): a container publishing it
// (other than self), or a program listening on it. A variable for the tests.
var portHolder = holderOf

func holderOf(ctx context.Context, port int, self string) string {
	text, err := run.Output(ctx, "", "docker", "ps", "--filter", "publish="+strconv.Itoa(port), "--format", "{{.ID}} {{.Names}}")
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
			cid, name, _ := strings.Cut(strings.TrimSpace(line), " ")
			if cid == "" || (self != "" && (strings.HasPrefix(self, cid) || strings.HasPrefix(cid, self))) {
				continue
			}
			return "used by the container " + name
		}
	}
	// Docker takes it on 127.0.0.1; a program on every address (0.0.0.0) holds it there too.
	for _, addr := range []string{"127.0.0.1", "0.0.0.0"} {
		err := portpkg.Try(addr, port)
		if err == nil {
			continue
		}
		if runtime.GOOS != "windows" && port < 1024 && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)) {
			// A port below 1024 is the engine's to take, not this user's: nothing is known.
			return ""
		}
		msg := err.Error()
		if strings.Contains(msg, "access permissions") || strings.Contains(msg, "forbidden by its access") {
			return "reserved on this machine (Windows keeps some ports for Hyper-V and WSL)"
		}
		return "used by another program"
	}
	return ""
}

// tailWriter keeps the end of what a command wrote, to tell why it failed.
type tailWriter struct{ buf []byte }

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 8192 {
		t.buf = t.buf[len(t.buf)-8192:]
	}
	return len(p), nil
}

// reason is the last error docker wrote, said briefly.
func (t *tailWriter) reason() string {
	lines := strings.Split(strings.TrimSpace(string(t.buf)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(strings.ToLower(lines[i]), "error") {
			return dockerReason(lines[i])
		}
	}
	return ""
}

// dockerReason says a docker error briefly: a port taken is "the port is already in use".
func dockerReason(msg string) string {
	msg = strings.TrimSpace(msg)
	low := strings.ToLower(msg)
	switch {
	case msg == "":
		return ""
	case strings.Contains(low, "port is already allocated") || strings.Contains(low, "address already in use") || strings.Contains(low, "only one usage"):
		return "the port is already in use"
	case strings.Contains(low, "access permissions") || strings.Contains(low, "forbidden by its access"):
		return "the port is reserved on this machine"
	}
	if len(msg) > 240 {
		msg = msg[:237] + "..."
	}
	return msg
}

// update changes the extension's settings; the problem shown on its card goes with any change.
func (m *Manager) update(id string, change func(*Installed) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.load()
	inst := st.Plugins[id]
	if inst == nil {
		return fmt.Errorf("%s is not installed", id)
	}
	inst.Problem = ""
	if err := change(inst); err != nil {
		return err
	}
	return m.save(st)
}

// --- following the workspace ---------------------------------------------------------------------

// plan is what Sync does to an extension.
type plan struct {
	p          Plugin
	inst       *Installed
	conns      []Conn
	config     []byte
	writeConf  bool
	stop       bool
	up         bool // created or started (compose up -d: also recreates it when compose.yml changed)
	connect    []string
	disconnect []string
	restart    bool
	why        []string
}

func (pl *plan) empty() bool {
	return !pl.writeConf && !pl.stop && !pl.up && len(pl.connect) == 0 && len(pl.disconnect) == 0 && !pl.restart
}

func (m *Manager) plans(ctx context.Context, ws *Workspace) ([]*plan, error) {
	st := m.load()
	var out []*plan
	for _, p := range Catalog() {
		inst := st.Plugins[p.ID]
		if inst == nil {
			continue
		}
		pl, err := m.planOf(ctx, p, inst, ws)
		if err != nil {
			return nil, err
		}
		out = append(out, pl)
	}
	return out, nil
}

func (m *Manager) planOf(ctx context.Context, p Plugin, inst *Installed, ws *Workspace) (*plan, error) {
	pl := &plan{p: p, inst: inst}
	cid, running := container(ctx, p.ID)
	if inst.Stopped {
		pl.stop = running
		return pl, nil
	}
	if need := p.need(); need != "" {
		pl.conns = connections(need, inst, ws)
		if len(pl.conns) == 0 {
			pl.stop = running
			if running {
				pl.why = append(pl.why, "no "+needName(need)+" to connect to")
			}
			return pl, nil
		}
		conf, err := p.configFile(pl.conns)
		if err != nil {
			return nil, err
		}
		pl.config = conf
		old, _ := os.ReadFile(filepath.Join(m.pluginDir(p.ID), "generated", p.Config))
		if !bytes.Equal(old, conf) {
			pl.writeConf = true
			pl.why = append(pl.why, "its connections changed")
		}
	}
	if _, err := os.Stat(filepath.Join(m.pluginDir(p.ID), "compose.yml")); err != nil {
		if err := m.writeFiles(p, inst); err != nil {
			return nil, err
		}
	}
	// The networks of the workspace's Kafka (Redis); the ones of a workspace no longer open are left.
	want := map[string]bool{}
	for _, c := range pl.conns {
		if c.Network != "" && networkExists(ctx, c.Network) {
			want[c.Network] = true
		}
	}
	var on map[string]bool
	if cid != "" {
		on = setOf(docker.ContainerNetworks(ctx, cid))
	}
	if !running {
		pl.up = true
		pl.why = append(pl.why, "it is not running")
	}
	for n := range want {
		if !on[n] {
			pl.connect = append(pl.connect, n)
		}
	}
	for n := range on {
		if !want[n] && n != Project+"_default" {
			pl.disconnect = append(pl.disconnect, n)
		}
	}
	sort.Strings(pl.connect)
	sort.Strings(pl.disconnect)
	if running && (pl.writeConf || len(pl.connect) > 0) {
		pl.restart = true
	}
	return pl, nil
}

// Pending tells what Sync would do now ("" when nothing): a workspace opened, started or stopped.
func (m *Manager) Pending(ctx context.Context, ws *Workspace) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	pls, err := m.plans(ctx, ws)
	if err != nil {
		return err.Error()
	}
	var why []string
	for _, pl := range pls {
		if !pl.empty() {
			why = append(why, pl.p.Name+": "+strings.Join(pl.why, ", "))
		}
	}
	return strings.Join(why, "; ")
}

// Sync brings every installed extension in line with the open workspace: its configuration
// written from the connections, its container on the networks of the workspace's Kafka or Redis (and off
// the ones of the workspace left), started, restarted when its connections changed, stopped when
// it has none.
func (m *Manager) Sync(ctx context.Context, ws *Workspace, out io.Writer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	pls, err := m.plans(ctx, ws)
	if err != nil {
		return err
	}
	var errs []error
	for _, pl := range pls {
		if err := m.apply(ctx, pl, ws, out); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", pl.p.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) apply(ctx context.Context, pl *plan, ws *Workspace, out io.Writer) error {
	id := pl.p.ID
	if pl.stop {
		fmt.Fprintf(out, "%s: stopping (%s)\n", pl.p.Name, reason(pl, "stopped by you"))
		return m.compose(ctx, id, out, "stop", pl.p.Service)
	}
	if pl.empty() {
		return nil
	}
	if pl.writeConf {
		for _, c := range pl.conns {
			fmt.Fprintf(out, "%s: %s → %s (%s)\n", pl.p.Name, c.Name, c.Bootstrap, c.Kind)
		}
		if err := os.MkdirAll(filepath.Join(m.pluginDir(id), "generated"), 0o755); err != nil {
			return err
		}
		// Readable by the container's own user (AKHQ and RedisInsight do not run as root).
		if err := os.WriteFile(filepath.Join(m.pluginDir(id), "generated", pl.p.Config), pl.config, 0o644); err != nil {
			return err
		}
	}
	if pl.up {
		if err := m.ensure(ctx, pl.p, out); err != nil {
			return err
		}
		if err := m.compose(ctx, id, out, "up", "-d", pl.p.Service); err != nil {
			return err
		}
	}
	cid, _ := container(ctx, id)
	if cid == "" {
		return errors.New("its container was not made")
	}
	for _, n := range pl.disconnect {
		fmt.Fprintf(out, "%s: leaving the network %s\n", pl.p.Name, n)
		if _, err := run.Output(ctx, "", "docker", "network", "disconnect", "--force", n, cid); err != nil {
			fmt.Fprintf(out, "warning: %v\n", err)
		}
	}
	for _, n := range pl.connect {
		fmt.Fprintf(out, "%s: joining the network %s\n", pl.p.Name, n)
		if _, err := run.Output(ctx, "", "docker", "network", "connect", n, cid); err != nil {
			return err
		}
	}
	if pl.restart {
		target := "the connections added by hand"
		for _, c := range pl.conns {
			if c.Kind != KindManual && ws != nil {
				target = ws.Project + "'s " + needName(pl.p.need())
			}
		}
		fmt.Fprintf(out, "%s: restarting to connect to %s\n", pl.p.Name, target)
		if _, err := run.Output(ctx, "", "docker", "restart", cid); err != nil {
			return err
		}
	}
	return nil
}

func reason(pl *plan, fallback string) string {
	if len(pl.why) > 0 {
		return strings.Join(pl.why, ", ")
	}
	return fallback
}

// Recreate makes the extension's container again from compose.yml and .env (a new port), then
// joins its networks again.
func (m *Manager) Recreate(ctx context.Context, id string, ws *Workspace, out io.Writer) error {
	p, err := find(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	cid, _ := container(ctx, id)
	if cid != "" {
		err = m.compose(ctx, id, out, "up", "-d", "--force-recreate", p.Service)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.Sync(ctx, ws, out)
}
