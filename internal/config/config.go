// Package config reads devenv.yaml: the one place that says which services the local stack runs,
// how each is built or pulled, where the gateway routes it and how it runs on the developer's
// machine. Everything else (compose file, gateway config, IDE environment) is generated from it.
package config

import (
	"bytes"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	FileName     = "devenv.yaml"
	EnvFile      = ".env"
	EnvExample   = ".env.example"
	DeveloperVar = "DEVELOPER"
)

type Config struct {
	// The directory devenv.yaml is in; relative paths are relative to it.
	Root     string             `yaml:"-"`
	Project  string             `yaml:"project"`
	Gateway  Gateway            `yaml:"gateway"`
	Switch   Switch             `yaml:"switch"`
	Repos    map[string]Repo    `yaml:"repos"`
	Builders map[string]Builder `yaml:"builders"`
	Services Services           `yaml:"services"`
	// Named volumes, as compose's top-level volumes.
	Volumes map[string]any `yaml:"volumes"`
	// The variables devenv.yaml was expanded with (process environment over .env over built-ins).
	Vars map[string]string `yaml:"-"`
}

type Gateway struct {
	Port  int    `yaml:"port"`
	Image string `yaml:"image"`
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
	// build behind a TLS-inspecting proxy. Paths are relative to devenv.yaml.
	Contexts map[string]string `yaml:"contexts"`
}

type Service struct {
	Name        string `yaml:"-"`
	Short       string `yaml:"short"`
	Group       string `yaml:"group"`
	Description string `yaml:"description"`
	// Off: not in the stack at all (the developer can turn it on, .dev/state.json).
	Enabled *bool  `yaml:"enabled"`
	Image   string `yaml:"image"`
	Build   *Build `yaml:"build"`
	// The port the service listens on in its container, where the gateway reaches it.
	Port int `yaml:"port"`
	// The port it listens on when run on the developer's machine; the gateway tries it first.
	LocalPort int `yaml:"local_port"`
	// The gateway path prefix, stripped before the request is passed on; "/" for the catch-all.
	Route string `yaml:"route"`
	// The switch stops the container while the service runs on the developer's machine.
	Switch bool `yaml:"switch"`
	// The container's environment.
	Env Pairs `yaml:"env"`
	// The environment of the service run on the developer's machine (IDE).
	HostEnv Pairs `yaml:"host_env"`
	// Anything else of the compose service, as it is (ports, volumes, depends_on, healthcheck...).
	Compose map[string]any `yaml:"compose"`
}

type Build struct {
	Repo string `yaml:"repo"`
	// Overrides the repo's ref for this service.
	Ref string `yaml:"ref"`
	// One of builders, or a Dockerfile path inside the repo.
	Builder    string `yaml:"builder"`
	Dockerfile string `yaml:"dockerfile"`
	// The build context inside the repo; the repo's root by default.
	Context string            `yaml:"context"`
	Args    map[string]string `yaml:"args"`
}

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

// Abs resolves a path of devenv.yaml against its directory.
func (c *Config) Abs(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(c.Root, filepath.FromSlash(path))
}

// Load reads root/devenv.yaml with root/.env and the process environment.
func Load(root string) (*Config, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(root, FileName))
	if err != nil {
		return nil, err
	}
	dotenv, err := ReadDotenv(filepath.Join(root, EnvFile))
	if err != nil {
		return nil, err
	}
	return Parse(data, root, Vars(dotenv, os.Environ()))
}

// Vars merges the variables devenv.yaml is expanded with: the process environment over .env over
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

// Parse reads devenv.yaml's content, expanding variables in every value (not in keys).
func Parse(data []byte, root string, vars map[string]string) (*Config, error) {
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	lookup := func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
	if err := interpolateNode(&doc, lookup); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	c := &Config{}
	if err := doc.Decode(c); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	c.Root = root
	c.Vars = vars
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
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

func (c *Config) applyDefaults() {
	if c.Gateway.Port == 0 {
		c.Gateway.Port = 80
	}
	if c.Gateway.Image == "" {
		c.Gateway.Image = "caddy:2.10-alpine"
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
	}
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Generated services; a service of devenv.yaml cannot take their names.
var reserved = map[string]bool{"gateway": true, "switch": true}

// Compose keys devenv.yaml owns; setting them under compose would be silently overwritten.
var ownedComposeKeys = []string{"image", "build", "environment", "container_name"}

func (c *Config) Validate() error {
	var errs []string
	fail := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }

	if !nameRe.MatchString(c.Project) {
		fail("project: %q must be lower case letters, digits, - and _", c.Project)
	}
	if c.Gateway.Port <= 0 || c.Gateway.Port > 65535 {
		fail("gateway.port: %d is not a port", c.Gateway.Port)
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
		if reserved[s.Name] || reserved[s.Short] {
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
		case s.Image != "" && s.Build != nil:
			fail("%s: has both an image and a build; keep one", at)
		}
		if b := s.Build; b != nil {
			if _, ok := c.Repos[b.Repo]; !ok {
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
			if other, taken := routes[s.Route]; taken && s.IsEnabled() {
				fail("%s.route: %s is also %s's", at, s.Route, other)
			}
			if s.IsEnabled() {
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
				fail("%s.compose.%s: set it outside compose (image, build, env)", at, key)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s:\n  %s", FileName, strings.Join(errs, "\n  "))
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
