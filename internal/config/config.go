// Package config reads rihtim.yaml: the one place that says which services a workspace runs, how
// each is built or pulled, where the gateway routes it and how it runs on the developer's machine.
// Everything else (compose file, gateway config, IDE environment) is generated from it. A workspace
// made before the rename has devenv.yaml instead, read the same way.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/state"
)

const (
	FileName     = "rihtim.yaml"
	LegacyName   = "devenv.yaml"
	EnvFile      = ".env"
	EnvExample   = ".env.example"
	DeveloperVar = "DEVELOPER"
)

type Config struct {
	// The directory relative paths are relative to: rihtim.yaml's, or the project's own when the
	// workspace is linked to it (linked.go).
	Root     string             `yaml:"-"`
	Project  string             `yaml:"project"`
	Gateway  Gateway            `yaml:"gateway"`
	Switch   Switch             `yaml:"switch"`
	Repos    map[string]Repo    `yaml:"repos"`
	Builders map[string]Builder `yaml:"builders"`
	Services Services           `yaml:"services"`
	// Named volumes, as compose's top-level volumes.
	Volumes map[string]any `yaml:"volumes"`
	// Networks, as compose's top-level networks; the gateway and the switch join every one of them.
	Networks map[string]any `yaml:"networks"`
	// A compose project's workspace: its compose files, which docker compose reads (compose.go).
	// Its services, volumes and networks are then the project's, and rihtim.yaml says only what
	// compose has no word for.
	Compose *ComposeProject `yaml:"compose"`
	// A compose workspace's services with neither image nor build: bases of extends.
	Templates []string `yaml:"-"`
	// A compose workspace: the file each service is written in (absolute), and every compose file
	// docker compose reads (the -f ones, their includes, the files of their extends).
	ServiceFiles  map[string]string `yaml:"-"`
	ComposeInputs []string          `yaml:"-"`
	// The folder a compose file's relative paths are read from (see scanCompose).
	ComposeDirs map[string]string `yaml:"-"`
	// Worth telling, not stopping for: a service of rihtim.yaml the project lacks; and what was
	// made of the project's Traefik labels (a router kept as labels, and why).
	Warnings []string `yaml:"-"`
	// Ports of the stack's containers published on 127.0.0.1 for the services run on the
	// developer's machine (a compose workspace's).
	HostAccess []HostAccess `yaml:"-"`
	// Variables of a Kafka broker's container that give it a listener for the developer's machine
	// (kafkahost.go), by service.
	HostListeners map[string]Pairs `yaml:"-"`
	// "service:port" of a broker: this machine's port that reaches it, on another listener.
	hostVia map[string]int
	// "service:port" of a broker that sends the developer's machine on to a name only containers
	// resolve, and that rihtim cannot give a listener: the address it advertises.
	KafkaNames map[string]string `yaml:"-"`
	Notes      []string          `yaml:"-"`
	// The file it was read from (rihtim.yaml, or devenv.yaml in an older workspace).
	File string `yaml:"-"`
	// The variables rihtim.yaml was expanded with (process environment over .env over built-ins).
	Vars map[string]string `yaml:"-"`

	// Where the workspace's own things are (.rihtim: state, generated files): Root, or a variant's
	// folder. For a variant Root is the base's (its paths are read there), Base is too, and
	// VariantFile is the variant's rihtim.yaml; BaseProject is the base's project.
	Home        string `yaml:"-"`
	Base        string `yaml:"-"`
	BaseProject string `yaml:"-"`
	VariantFile string `yaml:"-"`
}

// HomeDir is where the workspace's own things are: Home, or Root when no one said.
func (c *Config) HomeDir() string {
	if c.Home != "" {
		return c.Home
	}
	return c.Root
}

// FileDir is the folder of the rihtim.yaml that defines the services: what Load reads again. Root,
// but for a linked workspace.
func (c *Config) FileDir() string {
	if c.File != "" {
		return filepath.Dir(c.File)
	}
	return c.Root
}

// IsVariant tells whether the workspace is a variant of another.
func (c *Config) IsVariant() bool { return c.Base != "" }

// Gateway kinds.
const (
	Traefik   = "traefik"
	Caddy     = "caddy"
	NoGateway = "none"
)

type Gateway struct {
	// traefik (the default), caddy, or none: no gateway, the services' own ports only.
	Kind string `yaml:"kind"`
	// A compose workspace: the project's Traefik service, run as the gateway; found by itself
	// (traefik), "none" for rihtim's own gateway.
	Service string `yaml:"service"`
	Port    int    `yaml:"port"`
	Image   string `yaml:"image"`
	// traefik: its dashboard on this port of localhost; 0 keeps it off.
	DashboardPort int `yaml:"dashboard_port"`
	// traefik: static configuration merged under what rihtim needs (entryPoints, certificates,
	// log...), as traefik.yml takes it.
	Static map[string]any `yaml:"static"`
	// traefik: the project's own static configuration file (a path of the workspace), read
	// first; static goes over it.
	StaticFile string `yaml:"static_file"`
	// Anything else of the gateway's compose service: ports, volumes, labels, environment.
	Compose map[string]any `yaml:"compose"`
}

type Switch struct {
	// Seconds a service's host port stays closed before its container starts again.
	Grace int `yaml:"grace"`
	// docker stop's timeout for a switched container: its shutdown budget.
	StopTimeout int    `yaml:"stop_timeout"`
	Image       string `yaml:"image"`
}

// A git repository services are built from. Dir is a checkout on this machine; Ref is what is built
// unless a service or the developer names another (a branch, tag or commit; "." for the checkout's
// working tree as it is).
type Repo struct {
	Dir string `yaml:"dir"`
	Ref string `yaml:"ref"`
}

// A shared Dockerfile, for services built the same way (one per Maven module, say).
type Builder struct {
	Dockerfile string `yaml:"dockerfile"`
	// More build contexts by name, for COPY --from=<name>: a company's CA certificates, say, for a
	// build behind a TLS-inspecting proxy. Paths are relative to rihtim.yaml.
	Contexts map[string]string `yaml:"contexts"`
}

type Service struct {
	Name        string `yaml:"-"`
	Short       string `yaml:"short"`
	Group       string `yaml:"group"`
	Description string `yaml:"description"`
	// Off: not in the stack at all (the developer can turn it on, .rihtim/state.json).
	Enabled *bool `yaml:"enabled"`
	// Compose profiles: a service with profiles is in the stack while one of them is on (the
	// developer turns them on, .rihtim/state.json), as docker compose --profile does.
	Profiles []string `yaml:"profiles"`
	// A compose service it is built on (compose's extends), read again each time.
	Extends *Extends `yaml:"extends"`
	// The base's environment: over the env files, under env.
	baseEnv Pairs
	Image   string `yaml:"image"`
	Build   *Build `yaml:"build"`
	// A variant's image replaces the base's: BaseImage is the base's.
	BaseImage string `yaml:"-"`
	// The port the service listens on in its container, where the gateway reaches it.
	Port int `yaml:"port"`
	// The port it listens on when run on the developer's machine; the gateway tries it first.
	LocalPort int `yaml:"local_port"`
	// The gateway path prefix, stripped before the request is passed on; "/" for the catch-all.
	Route string `yaml:"route"`
	// false: the prefix is passed on as it is (the service serves under it itself).
	StripPrefix *bool `yaml:"strip_prefix"`
	// Traefik: the route's router as the project had it, on its entry points, with TLS, through its
	// middlewares.
	Router *Router `yaml:"router"`
	// The switch stops the container while the service runs on the developer's machine.
	Switch bool `yaml:"switch"`
	// A compose workspace: rihtim.yaml's host_port (HostAccess).
	HostPort *int `yaml:"-"`
	// Files of KEY=value lines (paths of the workspace) read into the container's environment, in
	// order; env goes over them.
	EnvFiles []string `yaml:"env_files"`
	// The container's environment.
	Env Pairs `yaml:"env"`
	// Where each variable of Env comes from: an env file's path, or the config file.
	EnvSources map[string]string `yaml:"-"`
	// The environment of the service run on the developer's machine (IDE).
	HostEnv Pairs `yaml:"host_env"`
	// Anything else of the compose service, as it is (ports, volumes, depends_on, healthcheck...).
	Compose map[string]any `yaml:"compose"`
	// A compose workspace: the compose file it is written in (absolute), and the Traefik labels of
	// its router, taken off its container while rihtim's route stands in for them.
	File        string   `yaml:"-"`
	RouteLabels []string `yaml:"-"`
	// Its Traefik routers when they are not a route of rihtim's (Route is "" then): the switch
	// carries them while the service has a port on the developer's machine.
	Routers *Routers `yaml:"-"`
}

// Router is the Traefik router of a service's route, as the project's router was: rihtim keeps its
// entry points, TLS and middlewares while it sends the route to the container or to the
// developer's machine.
type Router struct {
	// The entry points it is on (websecure); none: the gateway's :80 one.
	EntryPoints []string `yaml:"entrypoints"`
	// true, or Traefik's TLS settings: certresolver, options.
	TLS any `yaml:"tls"`
	// Traefik middlewares by their full names (simple-chain@file), after the route's prefix strip.
	Middlewares []string `yaml:"middlewares"`
}

// TLSSettings tells whether the router is on TLS, with Traefik's settings when given as a mapping.
func (r *Router) TLSSettings() (bool, map[string]string, error) {
	if r == nil || r.TLS == nil {
		return false, nil, nil
	}
	switch t := r.TLS.(type) {
	case bool:
		return t, nil, nil
	case string:
		on, err := strconv.ParseBool(t)
		if err != nil {
			return false, nil, fmt.Errorf("tls: %q is not true or false", t)
		}
		return on, nil, nil
	case map[string]any:
		out := map[string]string{}
		for k, v := range t {
			switch strings.ToLower(k) {
			case "certresolver":
				out["certResolver"] = fmt.Sprint(v)
			case "options":
				out["options"] = fmt.Sprint(v)
			default:
				return false, nil, fmt.Errorf("tls.%s: only certresolver and options", k)
			}
		}
		return true, out, nil
	}
	return false, nil, errors.New("tls: true, false, or certresolver and options")
}

// A build: from a repository (repos) at a ref, or from a plain directory (context, no repo).
type Build struct {
	Repo string `yaml:"repo"`
	// Overrides the repo's ref for this service.
	Ref string `yaml:"ref"`
	// One of builders, or a Dockerfile path inside the repo.
	Builder    string `yaml:"builder"`
	Dockerfile string `yaml:"dockerfile"`
	// The build context inside the repo, the repo's root by default; without a repo, a directory
	// of the workspace (or an absolute path).
	Context string            `yaml:"context"`
	Args    map[string]string `yaml:"args"`
	// A stage of a multi-stage Dockerfile.
	Target string `yaml:"target"`
	// A compose workspace: built from a git URL by compose itself; with an inline Dockerfile.
	Remote bool `yaml:"-"`
	Inline bool `yaml:"-"`
}

// Plain: built from a directory as it is, not from a repository's ref.
func (b *Build) Plain() bool { return b != nil && b.Repo == "" }

// Strips tells whether the gateway strips the route's prefix (the default).
func (s *Service) Strips() bool { return s.StripPrefix == nil || *s.StripPrefix }

// RouteOfLabels tells whether the route is the one of the service's Traefik router in the compose
// files, not one rihtim.yaml gives it.
func (s *Service) RouteOfLabels() bool { return s.Route != "" && len(s.RouteLabels) > 0 }

func (s *Service) IsEnabled() bool {
	return s.Enabled == nil || *s.Enabled
}

// Label is the name shown for the service: its short name if it has one.
func (s *Service) Label() string {
	if s.Short != "" {
		return s.Short
	}
	return s.Name
}

// Services keeps the order the file gives them in: it is the order they are listed.
type Services []*Service

func (l *Services) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: services must be a mapping", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		s := &Service{}
		if n.Content[i+1].Kind != yaml.ScalarNode || n.Content[i+1].Tag != "!!null" {
			if err := n.Content[i+1].Decode(s); err != nil {
				return fmt.Errorf("service %s: %w", n.Content[i].Value, err)
			}
		}
		s.Name = n.Content[i].Value
		*l = append(*l, s)
	}
	return nil
}

// Pairs is an ordered string map: environments are shown in the order they are written.
type Pairs []Pair

type Pair struct {
	Key   string
	Value string
}

func (p *Pairs) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected KEY: value pairs", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		v := n.Content[i+1]
		if v.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: %s must be a single value", v.Line, n.Content[i].Value)
		}
		value := v.Value
		if v.Tag == "!!null" {
			value = ""
		}
		*p = append(*p, Pair{Key: n.Content[i].Value, Value: value})
	}
	return nil
}

func (p Pairs) Get(key string) (string, bool) {
	for _, pair := range p {
		if pair.Key == key {
			return pair.Value, true
		}
	}
	return "", false
}

// With returns the pairs with overrides applied: replaced in place, new keys appended in key order.
func (p Pairs) With(overrides map[string]string) Pairs {
	out := make(Pairs, 0, len(p)+len(overrides))
	seen := map[string]bool{}
	for _, pair := range p {
		if v, ok := overrides[pair.Key]; ok {
			pair.Value = v
		}
		seen[pair.Key] = true
		out = append(out, pair)
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, Pair{Key: k, Value: overrides[k]})
	}
	return out
}

func (c *Config) Service(nameOrShort string) *Service {
	for _, s := range c.Services {
		if s.Name == nameOrShort || (s.Short != "" && s.Short == nameOrShort) {
			return s
		}
	}
	return nil
}

// Abs resolves a path of rihtim.yaml against its directory.
func (c *Config) Abs(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(c.Root, filepath.FromSlash(path))
}

// FileIn is the config file of a workspace directory: rihtim.yaml, else an older workspace's
// devenv.yaml; "" if it has neither.
func FileIn(dir string) string {
	for _, name := range []string{FileName, LegacyName} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// Load reads root/rihtim.yaml with root/.env and the process environment.
func Load(root string) (*Config, error) { return load(root, 0) }

func load(root string, depth int) (*Config, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	file := FileIn(root)
	if file == "" {
		return nil, fmt.Errorf("no %s in %s", FileName, root)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if v, ok, err := ReadVariant(data); err != nil {
		return nil, err
	} else if ok {
		return loadVariant(root, v, depth)
	}
	dotenv, err := ReadDotenv(filepath.Join(projectDir(root, data), EnvFile))
	if err != nil {
		return nil, err
	}
	return Parse(data, root, Vars(dotenv, os.Environ()))
}

// Vars merges the variables rihtim.yaml is expanded with: the process environment over .env over
// the built-ins (DEVELOPER: the user name, usable in group and folder names).
func Vars(dotenv map[string]string, environ []string) map[string]string {
	vars := map[string]string{DeveloperVar: Developer()}
	for k, v := range dotenv {
		vars[k] = v
	}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && validName(k) {
			vars[k] = v
		}
	}
	if vars[DeveloperVar] == "" {
		vars[DeveloperVar] = Developer()
	}
	return vars
}

// Parse reads rihtim.yaml's content, expanding variables in every value (not in keys), with what the
// Switch tab set over it (.rihtim/state.json). Settings that do not go with rihtim.yaml any more (it
// was edited since, and gives another service the same port) are left aside with a warning: they are
// not in a file the developer would look at.
func Parse(data []byte, root string, vars map[string]string) (*Config, error) {
	local, err := state.ReadLocal(root)
	if err != nil {
		return nil, err
	}
	c, err := ParseWith(data, root, vars, local)
	if err == nil || len(local) == 0 {
		return c, err
	}
	bare, bareErr := ParseWith(data, root, vars, nil)
	if bareErr != nil {
		return nil, bareErr
	}
	bare.Warnings = append(bare.Warnings, i18n.F("The settings of the Switch tab do not fit %s and are left aside: %v", FileName, err))
	return bare, nil
}

// ParseWith is Parse with the Switch tab's settings given.
func ParseWith(data []byte, root string, vars map[string]string, local map[string]state.Local) (*Config, error) {
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s is empty", FileName)
	} else if err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	added := applyLocal(&doc, local)
	lookup := func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
	if err := interpolateNode(&doc, lookup); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if hasKey(&doc, "compose") {
		return parseCompose(&doc, root, vars, added)
	}
	c := &Config{}
	if err := doc.Decode(c); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	c.Root = root
	c.Home = root
	c.Vars = vars
	if c.File = FileIn(root); c.File == "" {
		c.File = filepath.Join(root, FileName)
	}
	if err := c.resolveExtends(lookup); err != nil {
		return nil, err
	}
	c.applyDefaults()
	if err := c.readEnvFiles(lookup); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// hasKey tells whether a document's top mapping has key.
func hasKey(doc *yaml.Node, key string) bool {
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == key {
			return true
		}
	}
	return false
}

func interpolateNode(n *yaml.Node, lookup Lookup) error {
	if n.Kind == yaml.ScalarNode {
		if !strings.Contains(n.Value, "$") {
			return nil
		}
		v, err := Interpolate(n.Value, lookup)
		if err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		n.Value = v
		// A plain scalar is typed by what it expands to: ${PORT:-80} is a number.
		if n.Style == 0 {
			n.Tag = ""
		}
		return nil
	}
	for i, child := range n.Content {
		// Mapping keys are names, not values.
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			continue
		}
		if err := interpolateNode(child, lookup); err != nil {
			return err
		}
	}
	return nil
}

// readEnvFiles puts the services' env files under their env: file by file, then env over them.
// Values are expanded as compose expands an env_file's; one that does not expand is kept as written.
func (c *Config) readEnvFiles(lookup Lookup) error {
	var errs []string
	for _, s := range c.Services {
		s.EnvSources = map[string]string{}
		var merged Pairs
		index := map[string]int{}
		put := func(p Pair, source string) {
			s.EnvSources[p.Key] = source
			if i, ok := index[p.Key]; ok {
				merged[i].Value = p.Value
				return
			}
			index[p.Key] = len(merged)
			merged = append(merged, p)
		}
		for _, file := range s.EnvFiles {
			f, err := os.Open(c.Abs(file))
			if err != nil {
				errs = append(errs, fmt.Sprintf("services.%s.env_files: %s: %v", s.Name, file, errors.Unwrap(err)))
				continue
			}
			pairs, err := ParseDotenvPairs(f)
			f.Close()
			if err != nil {
				errs = append(errs, fmt.Sprintf("services.%s.env_files: %s: %v", s.Name, file, err))
				continue
			}
			for _, p := range pairs {
				if v, err := Interpolate(p.Value, lookup); err == nil {
					p.Value = v
				}
				put(p, file)
			}
		}
		for _, p := range s.baseEnv {
			put(p, s.Extends.File)
		}
		for _, p := range s.Env {
			put(p, filepath.Base(c.File))
		}
		s.Env = merged
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s:\n  %s", filepath.Base(c.File), strings.Join(errs, "\n  "))
	}
	return nil
}

func (c *Config) applyDefaults() {
	if c.Gateway.Kind == "" {
		c.Gateway.Kind = Traefik
	}
	if c.Gateway.Port == 0 {
		c.Gateway.Port = 80
	}
	if c.Gateway.Image == "" {
		switch c.Gateway.Kind {
		case Caddy:
			c.Gateway.Image = "caddy:2.10-alpine"
		default:
			c.Gateway.Image = "traefik:v3.6"
		}
	}
	if c.Switch.Grace == 0 {
		c.Switch.Grace = 20
	}
	if c.Switch.StopTimeout == 0 {
		c.Switch.StopTimeout = 30
	}
	if c.Switch.Image == "" {
		c.Switch.Image = "docker:27-cli"
	}
	for _, s := range c.Services {
		if s.Group == "" {
			s.Group = "services"
		}
		if s.Build != nil && s.Build.Repo != "" && s.Build.Ref == "" {
			s.Build.Ref = c.Repos[s.Build.Repo].Ref
		}
		if s.Build.Plain() && s.Build.Builder == "" && s.Build.Dockerfile == "" && !s.Build.Inline {
			s.Build.Dockerfile = "Dockerfile"
		}
	}
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Generated services; a service of rihtim.yaml cannot take their names.
var reserved = map[string]bool{"gateway": true, "switch": true}

// Compose keys rihtim.yaml owns; setting them under compose would be silently overwritten.
var ownedComposeKeys = []string{"image", "build", "environment", "env_file", "profiles", "extends"}

var profileRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// An entry point's, a middleware's or a certificate resolver's name: it goes into the switch's
// route list as it is.
var traefikNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)

func (c *Config) Validate() error {
	var errs []string
	fail := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }

	if !nameRe.MatchString(c.Project) {
		fail("project: %q must be lower case letters, digits, - and _", c.Project)
	}
	if c.Gateway.Port <= 0 || c.Gateway.Port > 65535 {
		fail("gateway.port: %d is not a port", c.Gateway.Port)
	}
	switch c.Gateway.Kind {
	case Traefik, Caddy, NoGateway:
	default:
		fail("gateway.kind: %q is not traefik, caddy or none", c.Gateway.Kind)
	}
	if c.Gateway.StaticFile != "" && c.Gateway.Kind != Traefik {
		fail("gateway.static_file: only for kind traefik")
	}
	for name, r := range c.Repos {
		if r.Dir == "" {
			fail("repos.%s.dir: the checkout's directory is missing", name)
		}
	}
	for name, b := range c.Builders {
		if strings.TrimSpace(b.Dockerfile) == "" {
			fail("builders.%s.dockerfile is empty", name)
		}
	}
	if len(c.Services) == 0 {
		fail("services: none defined")
	}
	names := map[string]string{}
	routes := map[string]string{}
	localPorts := map[int]string{}
	for _, s := range c.Services {
		at := "services." + s.Name
		if !nameRe.MatchString(s.Name) {
			fail("%s: the name must be lower case letters, digits, - and _", at)
		}
		if !c.IsCompose() && (reserved[s.Name] || reserved[s.Short]) {
			fail("%s: %q is the generated gateway or switch", at, s.Name)
		}
		for _, n := range []string{s.Name, s.Short} {
			if n == "" {
				continue
			}
			if other, taken := names[n]; taken && other != s.Name {
				fail("%s: %q is also %s's name", at, n, other)
			}
			names[n] = s.Name
		}
		switch {
		case s.Image == "" && s.Build == nil:
			fail("%s: needs an image or a build", at)
		case s.Image != "" && s.Build != nil && !c.IsCompose():
			fail("%s: has both an image and a build; keep one", at)
		}
		if b := s.Build; b != nil && !c.IsCompose() {
			if b.Plain() && b.Context == "" {
				fail("%s.build: needs a repo, or a directory to build (context)", at)
			} else if _, ok := c.Repos[b.Repo]; !ok && !b.Plain() {
				fail("%s.build.repo: %q is not in repos", at, b.Repo)
			}
			switch {
			case b.Builder == "" && b.Dockerfile == "":
				fail("%s.build: needs a builder or a dockerfile", at)
			case b.Builder != "" && b.Dockerfile != "":
				fail("%s.build: has both a builder and a dockerfile; keep one", at)
			case b.Builder != "":
				if _, ok := c.Builders[b.Builder]; !ok {
					fail("%s.build.builder: %q is not in builders", at, b.Builder)
				}
			}
		}
		if s.Route != "" {
			if !strings.HasPrefix(s.Route, "/") || (s.Route != "/" && strings.HasSuffix(s.Route, "/")) {
				fail("%s.route: %q must start with / and not end with one", at, s.Route)
			}
			if s.Port == 0 {
				fail("%s: a route needs the container's port (port)", at)
			}
			// Only rihtim.yaml's own routes must differ: services of the compose files may have the
			// same Traefik rule (variants of a service), and share the route (generate.RouteOrder).
			if s.IsEnabled() && !s.RouteOfLabels() {
				if other, taken := routes[s.Route]; taken {
					fail("%s.route: %s is also %s's", at, s.Route, other)
				}
				routes[s.Route] = s.Name
			}
		}
		if s.Switch && s.LocalPort == 0 {
			fail("%s: switch needs local_port, the port the service listens on on your machine", at)
		}
		if s.LocalPort != 0 {
			if other, taken := localPorts[s.LocalPort]; taken {
				fail("%s.local_port: %d is also %s's", at, s.LocalPort, other)
			}
			localPorts[s.LocalPort] = s.Name
		}
		for _, key := range ownedComposeKeys {
			if _, set := s.Compose[key]; set {
				fail("%s.compose.%s: set it outside compose (image, build, env, profiles, extends)", at, key)
			}
		}
		for _, p := range s.Profiles {
			if !profileRe.MatchString(p) {
				fail("%s.profiles: %q is not a profile name", at, p)
			}
		}
		if r := s.Router; r != nil {
			if s.Route == "" {
				fail("%s.router: only with a route", at)
			}
			if c.Gateway.Kind != Traefik {
				fail("%s.router: only with the traefik gateway", at)
			}
			names := append(append([]string{}, r.EntryPoints...), r.Middlewares...)
			_, opts, err := r.TLSSettings()
			if err != nil {
				fail("%s.router.%v", at, err)
			}
			for _, v := range opts {
				names = append(names, v)
			}
			for _, n := range names {
				if !traefikNameRe.MatchString(n) {
					fail("%s.router: %q is not a Traefik name", at, n)
				}
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s:\n  %s", filepath.Base(c.File), strings.Join(errs, "\n  "))
	}
	return nil
}

var nonName = regexp.MustCompile(`[^a-z0-9-]+`)

// Developer is the user name, made fit for consumer group, folder and container names: Windows
// gives DOMAIN\Name or "First Last".
func Developer() string {
	name := os.Getenv("USER")
	if name == "" {
		name = os.Getenv("USERNAME")
	}
	if name == "" {
		if u, err := user.Current(); err == nil {
			name = u.Username
		}
	}
	if k := strings.LastIndexAny(name, `\/`); k >= 0 {
		name = name[k+1:]
	}
	name = strings.Trim(nonName.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if name == "" {
		return "dev"
	}
	return name
}
