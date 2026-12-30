package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// A workspace of a compose project: rihtim.yaml names the project's compose files (compose: files:)
// and docker compose itself reads them, with `docker compose config`: includes, extends, anchors,
// .env and every other rule are compose's own. rihtim.yaml holds only what compose has no word for
// (routes to the developer's machine, switch, groups, which services start on); rihtim runs the
// project with `docker compose -f <the project's files> -f .rihtim/generated/override.yaml`, the
// override adding the gateway, the switch and the developer's choices. The project's files are never
// rewritten by a run.

// ComposeProject is rihtim.yaml's compose: the files docker compose reads, as -f gives them.
type ComposeProject struct {
	// The project's own folder, absolute, when rihtim.yaml is not in it (a project opened where it
	// is, linked.go): its files are read and edited there, Rıhtım's own stay next to rihtim.yaml.
	Dir string `yaml:"dir"`
	// Relative to the project's folder (Dir, else rihtim.yaml's), in order; none: compose's own default
	// (compose.yaml, docker-compose.yml ... of the folder).
	Files []string `yaml:"files"`
	// As --env-file: the files compose takes its variables from; none: the folder's .env.
	EnvFiles []string `yaml:"env_files"`
}

// OffProfile is the profile rihtim puts a service it keeps out of the stack in: never activated.
const OffProfile = "rihtim-off"

// IsCompose tells whether the workspace is a compose project's (compose: in rihtim.yaml), not one
// whose services rihtim.yaml defines itself.
func (c *Config) IsCompose() bool { return c.Compose != nil }

// ComposeFiles are the project's compose files, absolute.
func (c *Config) ComposeFiles() []string {
	if c.Compose == nil {
		return nil
	}
	files := c.Compose.Files
	if len(files) == 0 {
		for _, n := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
			if _, err := os.Stat(filepath.Join(c.Root, n)); err == nil {
				files = []string{n}
				break
			}
		}
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = c.Abs(f)
	}
	return out
}

// ComposeArgs start a docker compose command on the project: its name, folder, files and env files.
// More files (rihtim's override) go after the project's.
func (c *Config) ComposeArgs(more ...string) []string {
	args := []string{"compose", "-p", c.Project, "--project-directory", c.Root}
	for _, f := range append(c.ComposeFiles(), more...) {
		args = append(args, "-f", f)
	}
	if c.Compose != nil {
		for _, f := range c.Compose.EnvFiles {
			args = append(args, "--env-file", c.Abs(f))
		}
	}
	return args
}

// ComposeEnv is the environment of a docker compose command on the project: the process's (with
// the Docker context's), DEVELOPER set, and COMPOSE_PROFILES emptied: which services run is
// rihtim's word (the override's profiles), not a variable's.
func ComposeEnv() []string { return ComposeEnvOf(context.Background()) }

// ComposeEnvOf is ComposeEnv on the Docker engine pinned in ctx (run.PinDocker).
func ComposeEnvOf(ctx context.Context) []string {
	env := run.DockerEnvOf(ctx)
	out := make([]string, 0, len(env)+2)
	hasDeveloper := false
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.EqualFold(k, "COMPOSE_PROFILES"):
			continue
		case k == DeveloperVar:
			hasDeveloper = true
		}
		out = append(out, kv)
	}
	if !hasDeveloper {
		out = append(out, DeveloperVar+"="+Developer())
	}
	return append(out, "COMPOSE_PROFILES=")
}

// ReadingEnv is env for a docker compose that only tells the project: its mounts with this computer's
// paths, whatever COMPOSE_CONVERT_WINDOWS_PATHS says. With it compose writes D:\proje\web as
// /d/proje/web, for the engine; Rıhtım opens these files.
func ReadingEnv(env []string) []string {
	const convert = "COMPOSE_CONVERT_WINDOWS_PATHS"
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, convert) {
			out = append(out, kv)
		}
	}
	// Not only left out: the project's .env may set it too.
	return append(out, convert+"=0")
}

// ServiceSettings is a service's entry in rihtim.yaml of a compose workspace: only what compose has
// no word for. The service itself (image, build, environment, volumes...) is the compose file's.
type ServiceSettings struct {
	Short       string `yaml:"short"`
	Group       string `yaml:"group"`
	Description string `yaml:"description"`
	// false: kept out of the stack (turned on in the app).
	Enabled *bool `yaml:"enabled"`
	// The gateway's path prefix to the service; by default the one of its Traefik router (a plain
	// PathPrefix rule). "none": no route, its labels as they are.
	Route     *string `yaml:"route"`
	Port      *int    `yaml:"port"`
	LocalPort *int    `yaml:"local_port"`
	// The port on 127.0.0.1 the developer's machine reaches the service's container on; 0: none,
	// not even the one rihtim publishes when a service run there names this one.
	HostPort    *int    `yaml:"host_port"`
	StripPrefix *bool   `yaml:"strip_prefix"`
	Router      *Router `yaml:"router"`
	Switch      bool    `yaml:"switch"`
	HostEnv     Pairs   `yaml:"host_env"`
	// Built from a git checkout at a ref, not from the compose file's context as it is.
	Build *BuildSettings `yaml:"build"`
}

// BuildSettings: the git checkout a service's build context is in, for building a branch of it.
type BuildSettings struct {
	// The checkout's folder (absolute, or relative to the workspace); by default the one the compose
	// file's build context is in, if it is in one.
	Repo string `yaml:"repo"`
	// The build context in the checkout; by default the compose context's place in it.
	Context string `yaml:"context"`
	// What is built unless the developer picks another: "." (the working tree as it is, the
	// default), a branch, a tag or a commit.
	Ref string `yaml:"ref"`
}

// sidecar is rihtim.yaml of a compose workspace.
type sidecar struct {
	Project  string                      `yaml:"project"`
	Compose  *ComposeProject             `yaml:"compose"`
	Gateway  Gateway                     `yaml:"gateway"`
	Switch   Switch                      `yaml:"switch"`
	Services map[string]*ServiceSettings `yaml:"services"`
}

// parseCompose reads rihtim.yaml of a compose workspace (doc: interpolated already) and the project
// it names. added are the services that are not in the file, only in the Switch tab's settings.
func parseCompose(doc *yaml.Node, root string, vars map[string]string, added map[string]bool) (*Config, error) {
	var sc sidecar
	var buf bytes.Buffer
	if err := yaml.NewEncoder(&buf).Encode(doc); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(&buf)
	dec.KnownFields(true)
	if err := dec.Decode(&sc); err != nil {
		return nil, fmt.Errorf("%s: %w (a compose workspace: project, compose, gateway, switch, services with route, port, local_port, switch, group...; the services themselves are the compose files')", FileName, err)
	}
	c := &Config{Root: root, Home: root, Vars: vars, Project: sc.Project, Compose: sc.Compose, Gateway: sc.Gateway, Switch: sc.Switch}
	if c.Compose != nil && c.Compose.Dir != "" {
		c.Root = filepath.Clean(filepath.FromSlash(c.Compose.Dir))
		if !filepath.IsAbs(c.Root) {
			return nil, fmt.Errorf("%s: compose.dir: %s is not an absolute path", FileName, c.Compose.Dir)
		}
		if info, err := os.Stat(c.Root); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("the project's folder %s is not there: bring it back, or write its new place as compose.dir in %s", c.Root, filepath.Join(root, FileName))
		}
	}
	if c.File = FileIn(root); c.File == "" {
		c.File = filepath.Join(root, FileName)
	}
	var errs []string
	if len(c.Gateway.Compose) > 0 {
		errs = append(errs, "gateway.compose: set the gateway's ports and mounts on its service in the compose file")
	}
	if c.Project == "" {
		errs = append(errs, "project: the compose project's name is missing")
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s:\n  %s", FileName, strings.Join(errs, "\n  "))
	}
	model, err := readComposeModel(c)
	if err != nil {
		return nil, err
	}
	for name := range sc.Services {
		// One the project lost since: nothing in rihtim.yaml to tell the developer of.
		if added[name] && mapOf(model.Resolved["services"])[name] == nil {
			delete(sc.Services, name)
		}
	}
	if err := c.fromModel(model, sc.Services); err != nil {
		return nil, err
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if err := c.hostAccessFor(); err != nil {
		return nil, err
	}
	return c, nil
}

// --- reading the project with docker compose -------------------------------------------------------

// composeModel is what docker compose made of the project: the resolved model (env files read into
// the environment), the same without the env files read (which variables are whose), and where
// each service is written.
type composeModel struct {
	Resolved   map[string]any
	Unresolved map[string]any
	Scan       scan
}

var modelCache struct {
	sync.Mutex
	entries map[string]cachedModel
	// The runs of docker compose config under way, by project: a load that comes meanwhile waits
	// for the run's result instead of starting docker compose again (the app loads the workspace
	// from several places at once, and after a save all of them miss the cache together).
	flights map[string]*modelFlight
	// gen moves with ForgetModel: a run started before it is not joined, nor kept, after it.
	gen uint64
}

// modelFlight is a run of docker compose config under way; done closes once model or err is set.
type modelFlight struct {
	gen   uint64
	done  chan struct{}
	model []byte
	err   error
}

type cachedModel struct {
	key    string
	model  []byte // the model as JSON: each load gets its own copy
	inputs []string
}

// minComposeVersion is the oldest docker compose rihtim works with: the override file needs
// !reset and !override (2.24.4), and before 2.27 docker compose cannot override an included
// service (2.24.4, 2.24.5) or resolves the env_file paths of included and extended services from
// the wrong folder (2.24.7 to 2.26).
const minComposeVersion = "2.27.0"

// readComposeModel runs docker compose config on the project, or takes the last run's result while
// none of the files it read changed.
func readComposeModel(c *Config) (*composeModel, error) {
	files := c.ComposeFiles()
	if len(files) == 0 {
		return nil, fmt.Errorf("%s: compose: no compose file (files:), and none of compose's default names in %s", FileName, c.Root)
	}
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			return nil, fmt.Errorf("%s: compose.files: %s: %w", FileName, c.relPath(f), errors.Unwrap(err))
		}
	}
	sc := scanCompose(c.Root, files)
	cacheID := c.Root + "\x00" + c.Project + "\x00" + strings.Join(files, "\x00")
	modelCache.Lock()
	cached, ok := modelCache.entries[cacheID]
	modelCache.Unlock()
	envHash := hashEnv()
	if ok && cached.key == inputsKey(cached.inputs, envHash) {
		if m, err := modelOf(cached.model, sc); err == nil {
			return m, nil
		}
	}

	// One run of docker compose for the loads that come together.
	modelCache.Lock()
	if f, ok := modelCache.flights[cacheID]; ok && f.gen == modelCache.gen {
		modelCache.Unlock()
		<-f.done
		if f.err != nil {
			return nil, f.err
		}
		return modelOf(f.model, sc)
	}
	if modelCache.flights == nil {
		modelCache.flights = map[string]*modelFlight{}
	}
	f := &modelFlight{gen: modelCache.gen, done: make(chan struct{})}
	modelCache.flights[cacheID] = f
	modelCache.Unlock()
	defer func() {
		modelCache.Lock()
		if modelCache.flights[cacheID] == f {
			delete(modelCache.flights, cacheID)
		}
		modelCache.Unlock()
		close(f.done)
	}()
	m, inputs, err := runComposeModel(c, sc)
	if err != nil {
		f.err = err
		return nil, err
	}
	data, err := json.Marshal(struct {
		Resolved   map[string]any
		Unresolved map[string]any
	}{m.Resolved, m.Unresolved})
	if err != nil {
		// Not shareable (it does not happen: the model came from JSON): the ones waiting get why.
		f.err = err
		return m, nil
	}
	f.model = data
	modelCache.Lock()
	// Read before a ForgetModel: the files may have changed under it, it is not kept.
	if f.gen == modelCache.gen {
		if modelCache.entries == nil {
			modelCache.entries = map[string]cachedModel{}
		}
		modelCache.entries[cacheID] = cachedModel{key: inputsKey(inputs, envHash), model: data, inputs: inputs}
	}
	modelCache.Unlock()
	return m, nil
}

// modelOf is a copy of a model kept as JSON, with the caller's scan.
func modelOf(data []byte, sc scan) (*composeModel, error) {
	var m composeModel
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	m.Scan = sc
	return &m, nil
}

// runComposeModel runs docker compose config on the project: the model, and the files compose read.
func runComposeModel(c *Config, sc scan) (*composeModel, []string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A docker compose too old says so in words, not with an error of a flag it does not know.
	if err := composeNewEnough(ctx); err != nil {
		return nil, nil, err
	}
	profiles, err := composeOutput(ctx, c, "config", "--profiles")
	if err != nil {
		return nil, nil, err
	}
	base := []string{}
	for _, p := range strings.Fields(profiles) {
		base = append(base, "--profile", p)
	}
	base = append(base, "config", "--format", "json", "--no-consistency")
	var resolved, unresolved string
	var errResolved, errUnresolved error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		resolved, errResolved = composeOutput(ctx, c, base...)
	}()
	withEnvFiles := composeKeepsEnvFiles(ctx)
	go func() {
		defer wg.Done()
		if withEnvFiles {
			unresolved, errUnresolved = composeOutput(ctx, c, append(append([]string{}, base...), "--no-env-resolution")...)
		}
	}()
	wg.Wait()
	if errUnresolved != nil {
		return nil, nil, errUnresolved
	}
	if errResolved != nil {
		return nil, nil, errResolved
	}
	m := &composeModel{Scan: sc}
	if m.Resolved, err = decodeModel(resolved); err != nil {
		return nil, nil, err
	}
	if withEnvFiles {
		if m.Unresolved, err = decodeModel(unresolved); err != nil {
			return nil, nil, err
		}
	} else {
		// docker compose before 5.0 does not tell the env files: they and the inline environment
		// are read from the compose files themselves.
		m.Unresolved = unresolvedFromFiles(sc, mapOf(m.Resolved["services"]), composeLookup(c))
	}

	// What compose read: the files, the env files, the folder's .env.
	inputs := append([]string{}, sc.files...)
	for _, f := range c.Compose.EnvFiles {
		inputs = append(inputs, c.Abs(f))
	}
	inputs = append(inputs, filepath.Join(c.Root, EnvFile))
	for _, svc := range mapOf(m.Unresolved["services"]) {
		for _, f := range envFilesOf(mapOf(svc)["env_file"]) {
			inputs = append(inputs, f.path)
		}
	}
	return m, inputs, nil
}

// ForgetModel drops what was read of the workspace's compose project: the next load reads it again.
// For a change rihtim made itself (its mtime may not move within the clock's resolution).
func ForgetModel() {
	modelCache.Lock()
	modelCache.entries = nil
	modelCache.gen++
	modelCache.Unlock()
}

// ForgetModelOf is ForgetModel for a change of one file: only when docker compose read it (a compose
// file, an env file). A file compose does not read (one a container mounts) keeps the model, so
// saving it does not cost a run of docker compose.
func ForgetModelOf(path string) {
	path = filepath.Clean(path)
	modelCache.Lock()
	defer modelCache.Unlock()
	// A run under way may read the file either way: it is not kept.
	forget := len(modelCache.flights) > 0
	for _, e := range modelCache.entries {
		for _, f := range e.inputs {
			if samePathName(f, path) {
				forget = true
			}
		}
	}
	if forget {
		modelCache.entries = nil
		modelCache.gen++
	}
}

// samePathName tells whether two cleaned paths name the same file (Windows and macOS: case aside).
func samePathName(a, b string) bool {
	a = filepath.Clean(a)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func inputsKey(files []string, envHash string) string {
	h := sha256.New()
	h.Write([]byte(envHash))
	for _, f := range files {
		h.Write([]byte(f))
		if fi, err := os.Stat(f); err == nil {
			fmt.Fprintf(h, "\x00%d\x00%d\x00", fi.Size(), fi.ModTime().UnixNano())
		} else {
			h.Write([]byte("\x00missing\x00"))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hashEnv() string {
	env := ComposeEnv()
	sort.Strings(env)
	h := sha256.Sum256([]byte(strings.Join(env, "\x00")))
	return hex.EncodeToString(h[:])
}

// ErrNoDocker is why a compose project cannot be read on a computer without the docker command.
var ErrNoDocker = errors.New("docker is not installed (or not on PATH): Rıhtım reads the compose project with docker compose")

// composeOutput runs docker compose on the project and gives its output; its error is compose's.
func composeOutput(ctx context.Context, c *Config, args ...string) (string, error) {
	full := append(c.ComposeArgs(), args...)
	cmd := run.Command(ctx, "docker", full...)
	cmd.Dir = c.Root
	cmd.Env = ReadingEnv(ComposeEnv())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		msg := strings.TrimSpace(stderr.String())
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return "", ErrNoDocker
		case errors.As(err, &exitErr) && msg != "":
			return "", fmt.Errorf("docker compose could not read the project:\n  %s", strings.ReplaceAll(msg, "\n", "\n  "))
		}
		return "", fmt.Errorf("docker compose: %w %s", err, msg)
	}
	return stdout.String(), nil
}

// Merged is the project as docker compose runs it with rihtim's override over it: every variable
// and env file resolved, every path absolute.
func (c *Config) Merged(ctx context.Context, override string) ([]byte, error) {
	cmd := run.Command(ctx, "docker", append(c.ComposeArgs(override), "config", "--format", "yaml")...)
	cmd.Dir = c.Root
	cmd.Env = ComposeEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("docker compose config: %w\n  %s", err, strings.ReplaceAll(strings.TrimSpace(stderr.String()), "\n", "\n  "))
	}
	return stdout.Bytes(), nil
}

// composeVersionOK is the version docker compose last answered that is new enough, for where the
// plugin was found (key): a docker compose is not made older while the app runs, so it is not asked
// again (each Docker check asked it).
var composeVersionOK struct {
	sync.Mutex
	key, v string
}

func composeVersionKey() string { return os.Getenv("DOCKER_CONFIG") + "\x00" + os.Getenv("PATH") }

// ComposeVersion checks that docker compose is new enough for rihtim's override file.
func ComposeVersion(ctx context.Context) (string, error) {
	key := composeVersionKey()
	composeVersionOK.Lock()
	v := composeVersionOK.v
	known := composeVersionOK.key == key
	composeVersionOK.Unlock()
	if known && v != "" {
		return v, nil
	}
	cmd := run.Command(ctx, "docker", "compose", "version", "--short")
	cmd.Env = ComposeEnv()
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker compose is missing: it comes with Docker Desktop (%v)", err)
	}
	v, err = validateComposeVersion(string(out))
	if err == nil {
		composeVersionOK.Lock()
		composeVersionOK.key, composeVersionOK.v = key, v
		composeVersionOK.Unlock()
	}
	return v, err
}

// ComposeIsOld tells whether a docker compose of that version (docker compose version --short) is older
// than Rıhtım needs, and which it needs.
func ComposeIsOld(version string) (bool, string) {
	return versionLess(strings.TrimPrefix(strings.TrimSpace(version), "v"), minComposeVersion), minComposeVersion
}

func validateComposeVersion(raw string) (string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if versionLess(v, minComposeVersion) {
		return v, fmt.Errorf("docker compose %s is too old: Rıhtım needs %s or newer (update Docker Desktop)", v, minComposeVersion)
	}
	return v, nil
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(strings.SplitN(a, "-", 2)[0], "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// decodeModel reads compose's JSON, numbers as integers where they are whole: written back in an
// override they are what compose wrote.
func decodeModel(s string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("docker compose config: %w", err)
	}
	return normalizeNumbers(m).(map[string]any), nil
}

func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return int(i)
		}
		f, _ := t.Float64()
		return f
	case map[string]any:
		for k, x := range t {
			t[k] = normalizeNumbers(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = normalizeNumbers(x)
		}
		return t
	}
	return v
}

func (m *composeModel) UnmarshalJSON(data []byte) error {
	var raw struct {
		Resolved   json.RawMessage
		Unresolved json.RawMessage
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var err error
	if m.Resolved, err = decodeModel(string(raw.Resolved)); err != nil {
		return err
	}
	m.Unresolved, err = decodeModel(string(raw.Unresolved))
	return err
}

// --- where the services are written --------------------------------------------------------------

// scan is where the project's services are written: the compose files compose reads (the -f ones,
// what they include, the files their extends name), each service's first file, and the order
// services are written in. Read without interpreting anything (compose does that): it says which
// file to edit for a service and what to watch for changes.
type scan struct {
	files []string
	// The files whose services are the project's: the -f ones and what they include (not the
	// files only extends names).
	model []string
	// The folder each file's relative paths are read from: the project's for the -f files, an
	// include's project_directory (else its own folder), an extends file's own.
	dirs    map[string]string
	order   []string
	file    map[string]string
	extends map[string]Extends
}

func scanCompose(root string, files []string) scan {
	s := scan{file: map[string]string{}, extends: map[string]Extends{}, dirs: map[string]string{}}
	seen := map[string]bool{}
	var visit func(path, projectDir string, depth int)
	visit = func(path, projectDir string, depth int) {
		path = filepath.Clean(path)
		if seen[path] || depth > 8 {
			return
		}
		seen[path] = true
		s.files = append(s.files, path)
		s.model = append(s.model, path)
		s.dirs[path] = projectDir
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return
		}
		top := doc.Content[0]
		dir := filepath.Dir(path)
		for i := 0; i+1 < len(top.Content); i += 2 {
			key, val := top.Content[i].Value, top.Content[i+1]
			switch key {
			case "include":
				if val.Kind != yaml.SequenceNode {
					continue
				}
				for _, inc := range val.Content {
					var paths []string
					pd := ""
					switch inc.Kind {
					case yaml.ScalarNode:
						paths = []string{inc.Value}
					case yaml.MappingNode:
						for j := 0; j+1 < len(inc.Content); j += 2 {
							switch inc.Content[j].Value {
							case "path":
								p := inc.Content[j+1]
								if p.Kind == yaml.ScalarNode {
									paths = append(paths, p.Value)
								}
								for _, x := range p.Content {
									paths = append(paths, x.Value)
								}
							case "project_directory":
								pd = inc.Content[j+1].Value
							}
						}
					}
					for _, p := range paths {
						if strings.Contains(p, "$") {
							continue
						}
						full := existing(projectDir, dir, p)
						next := filepath.Dir(full)
						if pd != "" && !strings.Contains(pd, "$") {
							next = joinPath(projectDir, pd)
						}
						visit(full, next, depth+1)
					}
				}
			case "services":
				if val.Kind != yaml.MappingNode {
					continue
				}
				for j := 0; j+1 < len(val.Content); j += 2 {
					name := val.Content[j].Value
					if _, ok := s.file[name]; !ok {
						s.file[name] = path
						s.order = append(s.order, name)
					}
					svc := val.Content[j+1]
					if svc.Kind != yaml.MappingNode {
						continue
					}
					for k := 0; k+1 < len(svc.Content); k += 2 {
						if svc.Content[k].Value != "extends" {
							continue
						}
						ext := Extends{}
						e := svc.Content[k+1]
						if e.Kind == yaml.ScalarNode {
							ext.Service = e.Value
						}
						for l := 0; l+1 < len(e.Content); l += 2 {
							switch e.Content[l].Value {
							case "file":
								ext.File = e.Content[l+1].Value
							case "service":
								ext.Service = e.Content[l+1].Value
							}
						}
						if ext.File != "" && !strings.Contains(ext.File, "$") {
							ext.File = existing(dir, projectDir, ext.File)
							if f := filepath.Clean(ext.File); !seen[f] {
								seen[f] = true
								s.files = append(s.files, f)
								s.dirs[f] = filepath.Dir(f)
							}
						} else if ext.File == "" {
							ext.File = path
						}
						if _, ok := s.extends[name]; !ok {
							s.extends[name] = ext
						}
					}
				}
			}
		}
	}
	for _, f := range files {
		// Like docker compose -f a -f b: the first file's folder is the project's.
		visit(f, root, 0)
	}
	return s
}

// existing is p from the first folder it is found in (the first one if none).
func existing(first, second, p string) string {
	a := joinPath(first, p)
	if _, err := os.Stat(a); err == nil {
		return a
	}
	if b := joinPath(second, p); b != a {
		if _, err := os.Stat(b); err == nil {
			return b
		}
	}
	return a
}

func joinPath(dir, p string) string {
	if strings.HasPrefix(p, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	if filepath.IsAbs(p) || (len(p) > 1 && p[1] == ':') {
		return filepath.Clean(p)
	}
	return filepath.Join(dir, filepath.FromSlash(p))
}

// --- the model, made rihtim's ---------------------------------------------------------------------

// Compose keys of a service rihtim reads into its own fields; the rest stays in Service.Compose.
var modelOwnKeys = []string{"image", "build", "environment", "env_file", "profiles", "extends"}

func (c *Config) fromModel(m *composeModel, settings map[string]*ServiceSettings) error {
	resolvedServices := mapOf(m.Resolved["services"])
	unresolvedServices := mapOf(m.Unresolved["services"])
	c.Volumes = mapOf(m.Resolved["volumes"])
	c.Networks = mapOf(m.Resolved["networks"])
	c.ServiceFiles = m.Scan.file
	c.ComposeInputs = m.Scan.files
	c.ComposeDirs = m.Scan.dirs

	order := append([]string{}, m.Scan.order...)
	listed := map[string]bool{}
	for _, n := range order {
		listed[n] = true
	}
	var rest []string
	for n := range resolvedServices {
		if !listed[n] {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	order = append(order, rest...)

	var errs []string
	for name := range settings {
		if _, ok := resolvedServices[name]; !ok {
			c.Warnings = append(c.Warnings, i18n.F("%s: services.%s: the compose project has no such service; left aside", FileName, name))
		}
	}

	ports := publishedPortsOf(resolvedServices)
	// The gateway first: its entry points say which routers become routes.
	gatewayName := c.gatewayServiceOf(order, resolvedServices)
	if gatewayName != "" {
		if err := c.gatewayFromModel(gatewayName, mapOf(resolvedServices[gatewayName]), ports); err != nil {
			errs = append(errs, err.Error())
		}
	}

	for _, name := range order {
		raw := mapOf(resolvedServices[name])
		if raw == nil {
			continue
		}
		img, _ := raw["image"].(string)
		if img == "" && raw["build"] == nil {
			// A base of extends: no container of its own.
			c.Templates = append(c.Templates, name)
			continue
		}
		if name == gatewayName {
			continue
		}
		set := settings[name]
		if set == nil {
			set = &ServiceSettings{}
		}
		s := &Service{
			Name: name, Short: set.Short, Group: set.Group, Description: set.Description,
			Enabled: set.Enabled, Switch: set.Switch, HostEnv: set.HostEnv, Router: set.Router,
			StripPrefix: set.StripPrefix, Image: img, File: m.Scan.file[name], HostPort: set.HostPort,
		}
		if s.Group == "" {
			s.Group = GroupOfFile(s.File)
		}
		if ext, ok := m.Scan.extends[name]; ok {
			e := ext
			s.Extends = &e
		}
		s.Profiles = stringList(raw["profiles"])
		if err := c.buildFromModel(s, raw, set.Build); err != nil {
			errs = append(errs, fmt.Sprintf("services.%s.build: %v", name, err))
		}
		c.envFromModel(s, raw, mapOf(unresolvedServices[name]))

		compose := map[string]any{}
		for k, v := range raw {
			compose[k] = v
		}
		for _, k := range modelOwnKeys {
			delete(compose, k)
		}
		for _, k := range []string{"command", "entrypoint"} {
			if compose[k] == nil {
				delete(compose, k)
			}
		}
		s.Compose = compose

		// The route: rihtim.yaml's, else the one of the service's Traefik router.
		if set.Route != nil {
			if r := strings.TrimSpace(*set.Route); r != "" && r != "none" {
				s.Route = r
			}
		} else if r, ok := routeFromLabels(name, raw, c.webEntryPoints()); ok {
			s.Route, s.Port, s.RouteLabels = r.path, r.port, r.drop
			if s.StripPrefix == nil && !r.strip && r.path != "/" {
				no := false
				s.StripPrefix = &no
			}
			if s.Router == nil && (len(r.entryPoints) > 0 || r.tls != nil || len(r.middlewares) > 0) {
				s.Router = &Router{EntryPoints: r.entryPoints, TLS: r.tls, Middlewares: r.middlewares}
			}
			c.Notes = append(c.Notes, r.notes...)
		} else if own, why := c.ownRouters(name, raw, set); own != nil {
			s.Routers, s.Port = own, own.Port
		} else if why != "" {
			c.Notes = append(c.Notes, why)
		} else {
			c.Notes = append(c.Notes, r.notes...)
		}
		if set.Port != nil {
			s.Port = *set.Port
		}
		if s.Route != "" && s.Port == 0 {
			s.Port = singlePort(raw)
		}
		if set.LocalPort != nil {
			s.LocalPort = *set.LocalPort
		} else if s.Route != "" {
			s.LocalPort = localPortFor(s.Port, ports, c.Services)
		}
		c.Services = append(c.Services, s)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s:\n  %s", FileName, strings.Join(errs, "\n  "))
	}
	c.Notes = append(c.Notes, sharedRouteNotes(c.Services)...)
	return nil
}

// ownRouters are the service's Traefik routers for the switch to carry: only of a service that has a
// port on the developer's machine. The others' labels are left alone.
func (c *Config) ownRouters(name string, raw map[string]any, set *ServiceSettings) (*Routers, string) {
	if set.LocalPort == nil || *set.LocalPort == 0 || (c.Gateway.Kind != "" && c.Gateway.Kind != Traefik) {
		return nil, ""
	}
	r, why := routersFromLabels(name, raw, c.dockerConstraints())
	if r != nil && set.Port != nil {
		r.Port = *set.Port
	}
	if r != nil && r.Port == 0 {
		return nil, i18n.F("%s: Traefik router %s has no port (loadbalancer.server.port); kept as labels", name, r.Route)
	}
	return r, why
}

// sharedRouteNotes tell of the services whose Traefik routers have the same path prefix: the
// gateway sends it to one of them at a time (generate.RouteOrder).
func sharedRouteNotes(services Services) []string {
	byRoute := map[string][]string{}
	labels := map[string]bool{}
	var order []string
	for _, s := range services {
		if s.Route == "" {
			continue
		}
		if byRoute[s.Route] == nil {
			order = append(order, s.Route)
		}
		byRoute[s.Route] = append(byRoute[s.Route], s.Name)
		labels[s.Route] = labels[s.Route] || s.RouteOfLabels()
	}
	var notes []string
	for _, r := range order {
		if names := byRoute[r]; len(names) > 1 && labels[r] {
			notes = append(notes, i18n.F("%s have the same route, %s: the gateway sends it to the one that is on (its profile, or the service itself). To run them together, give one of them another route in %s (services.<name>.route).",
				strings.Join(names, ", "), r, FileName))
		}
	}
	return notes
}

// GroupOfFile is a service's group by the file it is written in: core for the main file's, else
// the file's name (ymls/train.yml: train).
func GroupOfFile(file string) string {
	if file == "" {
		return "services"
	}
	stem := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	switch strings.ToLower(stem) {
	case "compose", "docker-compose":
		return "core"
	}
	return stem
}

// buildFromModel: a built service's build. Built from its context as it is (compose's way) unless
// the context is in a git checkout (rihtim.yaml's build.repo, or found): then a branch can be built.
func (c *Config) buildFromModel(s *Service, raw map[string]any, set *BuildSettings) error {
	b := mapOf(raw["build"])
	if b == nil {
		if set != nil {
			return errors.New("the service is not built (no build: in its compose file)")
		}
		return nil
	}
	ctxDir, _ := b["context"].(string)
	if strings.Contains(ctxDir, "://") {
		// A git URL: compose fetches and builds it itself.
		s.Build = &Build{Context: ctxDir, Dockerfile: str(b["dockerfile"]), Target: str(b["target"]), Remote: true}
		return nil
	}
	build := &Build{Context: ctxDir, Dockerfile: str(b["dockerfile"]), Target: str(b["target"])}
	if build.Dockerfile == "" {
		build.Dockerfile = "Dockerfile"
	}
	if _, inline := b["dockerfile_inline"]; inline {
		build.Inline = true
	}
	if args := mapOf(b["args"]); len(args) > 0 {
		build.Args = map[string]string{}
		for k, v := range args {
			build.Args[k] = str(v)
		}
	}
	repoDir, rel := "", ""
	if set != nil && set.Repo != "" {
		repoDir = c.Abs(set.Repo)
		rel = set.Context
	} else if root := gitRoot(ctxDir); root != "" {
		repoDir = root
		if r, err := filepath.Rel(root, ctxDir); err == nil && r != "." {
			rel = filepath.ToSlash(r)
		}
	}
	if repoDir != "" {
		name := c.repoName(repoDir)
		ref := WorkingTreeRef
		if set != nil && set.Ref != "" {
			ref = set.Ref
		}
		build.Repo, build.Context, build.Ref = name, rel, ref
	} else if set != nil && set.Ref != "" && set.Ref != WorkingTreeRef {
		return fmt.Errorf("ref %s: %s is not in a git checkout; give build.repo", set.Ref, ctxDir)
	}
	s.Build = build
	return nil
}

// WorkingTreeRef builds a checkout's files as they are.
const WorkingTreeRef = "."

func (c *Config) repoName(dir string) string {
	for n, r := range c.Repos {
		if strings.EqualFold(filepath.Clean(r.Dir), filepath.Clean(dir)) {
			return n
		}
	}
	base := strings.ToLower(filepath.Base(dir))
	name := strings.Trim(nonName.ReplaceAllString(base, "-"), "-")
	if name == "" {
		name = "repo"
	}
	for i := 2; ; i++ {
		if _, taken := c.Repos[name]; !taken {
			break
		}
		name = fmt.Sprintf("%s-%d", strings.Trim(nonName.ReplaceAllString(base, "-"), "-"), i)
	}
	if c.Repos == nil {
		c.Repos = map[string]Repo{}
	}
	c.Repos[name] = Repo{Dir: dir, Ref: WorkingTreeRef}
	return name
}

func gitRoot(dir string) string {
	if dir == "" {
		return ""
	}
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// envFromModel: the container's environment as compose makes it, and where each variable is
// written: the service's compose file, or the last of its env files that has it.
func (c *Config) envFromModel(s *Service, resolved, unresolved map[string]any) {
	s.EnvSources = map[string]string{}
	inline := mapOf(unresolved["environment"])
	for _, f := range envFilesOf(unresolved["env_file"]) {
		if _, err := os.Stat(f.path); err != nil && !f.required {
			continue
		}
		s.EnvFiles = append(s.EnvFiles, c.relPath(f.path))
	}
	sources := map[string]string{}
	for _, f := range s.EnvFiles {
		file, err := os.Open(c.Abs(f))
		if err != nil {
			continue
		}
		pairs, _ := ParseDotenvPairs(file)
		file.Close()
		for _, p := range pairs {
			sources[p.Key] = f
		}
	}
	// In the order the env files write them, then the compose file's.
	var order []string
	seen := map[string]bool{}
	for _, f := range s.EnvFiles {
		file, err := os.Open(c.Abs(f))
		if err != nil {
			continue
		}
		pairs, _ := ParseDotenvPairs(file)
		file.Close()
		for _, p := range pairs {
			if !seen[p.Key] {
				seen[p.Key] = true
				order = append(order, p.Key)
			}
		}
	}
	env := mapOf(resolved["environment"])
	var inlineKeys []string
	for k := range env {
		if !seen[k] {
			inlineKeys = append(inlineKeys, k)
		}
	}
	sort.Strings(inlineKeys)
	order = append(order, inlineKeys...)
	where := "compose"
	if s.File != "" {
		where = c.relPath(s.File)
	}
	for _, k := range order {
		v, ok := env[k]
		if !ok {
			continue
		}
		s.Env = append(s.Env, Pair{Key: k, Value: str(v)})
		if _, own := inline[k]; own {
			s.EnvSources[k] = where
		} else if f, ok := sources[k]; ok {
			s.EnvSources[k] = f
		} else {
			s.EnvSources[k] = where
		}
	}
}

type envFile struct {
	path     string
	required bool
}

func envFilesOf(v any) []envFile {
	var out []envFile
	switch t := v.(type) {
	case string:
		out = append(out, envFile{t, true})
	case []any:
		for _, x := range t {
			switch e := x.(type) {
			case string:
				out = append(out, envFile{e, true})
			case map[string]any:
				p, _ := e["path"].(string)
				req, set := e["required"].(bool)
				if p != "" {
					out = append(out, envFile{p, !set || req})
				}
			}
		}
	}
	return out
}

// --- helpers for compose's model ------------------------------------------------------------------

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func str(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(t)
	}
}

func stringList(v any) []string {
	var out []string
	switch t := v.(type) {
	case string:
		if t != "" {
			out = append(out, t)
		}
	case []any:
		for _, x := range t {
			if s := str(x); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// PortParts reads a compose port, short ("127.0.0.1:8080:80/tcp") or long ({target, published}).
func PortParts(v any) (hostIP, published, target, protocol string) {
	switch t := v.(type) {
	case map[string]any:
		return str(t["host_ip"]), str(t["published"]), str(t["target"]), str(t["protocol"])
	default:
		s := str(t)
		if p, proto, ok := strings.Cut(s, "/"); ok {
			s, protocol = p, proto
		}
		parts := strings.Split(s, ":")
		target = parts[len(parts)-1]
		if len(parts) >= 2 {
			published = parts[len(parts)-2]
		}
		if len(parts) >= 3 {
			hostIP = strings.Join(parts[:len(parts)-2], ":")
		}
		return
	}
}

// publishedPortsOf are the host ports the project's services publish.
func publishedPortsOf(services map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, svc := range services {
		list, _ := mapOf(svc)["ports"].([]any)
		for _, p := range list {
			if _, pub, _, _ := PortParts(p); pub != "" {
				out[pub] = true
			}
		}
	}
	return out
}

// singlePort is the one port a service exposes or publishes (its container side), 0 if not one.
func singlePort(svc map[string]any) int {
	seen := map[string]bool{}
	var ports []string
	for _, key := range []string{"expose", "ports"} {
		list, _ := svc[key].([]any)
		for _, p := range list {
			_, _, target, _ := PortParts(p)
			if target != "" && !seen[target] {
				seen[target] = true
				ports = append(ports, target)
			}
		}
	}
	if len(ports) != 1 {
		return 0
	}
	n, _ := strconv.Atoi(ports[0])
	return n
}

// localPortFor proposes the port a service listens on when run on the developer's machine: its
// container port, unless the stack publishes it (the gateway would take the container for it) or
// another service has it already.
func localPortFor(port int, published map[string]bool, services Services) int {
	if port < 1024 || published[strconv.Itoa(port)] {
		return 0
	}
	for _, s := range services {
		if s.LocalPort == port {
			return 0
		}
	}
	return port
}

// ComposeFilesRead are the files docker compose reads for a project of these -f files (root: the
// project's folder): them, what they include, the files their extends name.
func ComposeFilesRead(root string, files []string) []string {
	return scanCompose(root, files).files
}
