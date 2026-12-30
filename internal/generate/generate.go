// Package generate turns rihtim.yaml and the developer's state into what Docker runs: a compose
// file, the gateway's configuration (Traefik's traefik.yml or Caddy's Caddyfile) and the switch's
// script, under .rihtim/generated. They are written
// again before every compose call, so a change to rihtim.yaml or .env needs no extra step.
package generate

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/source"
	"github.com/chtcngz/rihtim/internal/state"
)

//go:embed switch.sh
var switchScript string

const (
	// Resolves to the developer's machine from a container: Docker Desktop (Windows, macOS) knows
	// the name, on Linux this entry is what makes it resolve.
	hostGateway = "host.docker.internal:host-gateway"
	hostName    = "host.docker.internal"
	// Labels a built image with what it was built from.
	LabelRef      = "dev.ref"
	LabelRevision = "dev.revision"
)

// Files are the generated files' paths.
type Files struct {
	Dir     string
	Compose string
	// A compose workspace's: what rihtim puts over the project's compose files.
	Override  string
	EnvFile   string
	Caddyfile string
	Traefik   string
	Switch    string
}

func FilesOf(root string) Files {
	dir := filepath.Join(root, state.Dir, "generated")
	return Files{
		Dir:       dir,
		Compose:   filepath.Join(dir, "compose.yaml"),
		Override:  filepath.Join(dir, "override.yaml"),
		EnvFile:   filepath.Join(dir, "compose.env"),
		Caddyfile: filepath.Join(dir, "gateway", "Caddyfile"),
		Traefik:   filepath.Join(dir, "traefik", "traefik.yml"),
		Switch:    filepath.Join(dir, "switch", "switch.sh"),
	}
}

// ImageOf is the image a built service is tagged with.
func ImageOf(c *config.Config, s *config.Service) string {
	if c.IsCompose() {
		// Compose's own naming: the image the service names, else <project>-<service>.
		if s.Image != "" {
			return s.Image
		}
		return c.Project + "-" + s.Name
	}
	if s.Build != nil {
		return c.Project + "/" + s.Name + ":local"
	}
	return s.Image
}

// Enabled tells whether a service is in the stack: rihtim.yaml's word unless the developer changed it.
func Enabled(s *config.Service, st state.State) bool {
	if on, set := st.Enabled[s.Name]; set {
		return on
	}
	if len(s.Profiles) > 0 && !st.ProfileOn(s.Profiles...) {
		return false
	}
	return s.IsEnabled()
}

// RouteOrder are the services with a route in the order they get it when several have the same one:
// those that are on before those that are off, and a route rihtim.yaml gives before one of the
// compose files' labels.
func RouteOrder(c *config.Config, st state.State) []*config.Service {
	var out []*config.Service
	for _, s := range c.Services {
		if s.Route != "" {
			out = append(out, s)
		}
	}
	rank := func(s *config.Service) int {
		n := 0
		if !Enabled(s, st) {
			n += 2
		}
		if s.RouteOfLabels() {
			n++
		}
		return n
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// RouteOwners is the service each route goes to, by route. A service that is off and has no port
// on the developer's machine has nothing to send requests to: it owns its route only when no other
// service can take it.
func RouteOwners(c *config.Config, st state.State) map[string]string {
	owners := map[string]string{}
	order := RouteOrder(c, st)
	for _, s := range order {
		if owners[s.Route] == "" && (Enabled(s, st) || s.LocalPort != 0) {
			owners[s.Route] = s.Name
		}
	}
	for _, s := range order {
		if owners[s.Route] == "" {
			owners[s.Route] = s.Name
		}
	}
	return owners
}

// CarriedRouters are the services whose own Traefik routers the switch's container carries
// (config.Routers): those that are on. One whose middleware another defines differently keeps its
// labels, as Traefik would refuse both; the warnings say so.
func CarriedRouters(c *config.Config, st state.State) (map[string]bool, []string) {
	out := map[string]bool{}
	if c.Gateway.Kind != config.Traefik {
		return out, nil
	}
	var warnings []string
	all := map[string]string{}
	for _, s := range c.Services {
		if s.Routers == nil || !Enabled(s, st) {
			continue
		}
		clash := ""
		for k, v := range s.Routers.Labels {
			if old, set := all[k]; set && old != v && (clash == "" || k < clash) {
				clash = k
			}
		}
		if clash != "" {
			warnings = append(warnings, i18n.F("%s: another service has the label %s with another value: its Traefik routers cannot go to your machine", s.Name, clash))
			continue
		}
		for k, v := range s.Routers.Labels {
			all[k] = v
		}
		out[s.Name] = true
	}
	return out, warnings
}

// SharedRouteWarnings name the services that are on at the same time with the same route (two
// profiles of variants turned on together, say): only one of them gets it.
func SharedRouteWarnings(c *config.Config, st state.State) []string {
	on := map[string][]string{}
	var routes []string
	for _, s := range RouteOrder(c, st) {
		if !Enabled(s, st) {
			continue
		}
		if len(on[s.Route]) == 1 {
			routes = append(routes, s.Route)
		}
		on[s.Route] = append(on[s.Route], s.Name)
	}
	var warnings []string
	for _, r := range routes {
		warnings = append(warnings, i18n.F("%s are on together with the same route, %s: the gateway sends it to %s only. Turn off the others (or their profile), or give them another route in %s",
			strings.Join(on[r], ", "), r, on[r][0], config.FileName))
	}
	return warnings
}

// Write generates every file and returns warnings worth showing (a dependency on a service that is
// off, say).
// DockerSocket is the engine's socket on the host, mounted into the switch and Traefik as
// /var/run/docker.sock. Docker Desktop maps /var/run/docker.sock to its engine on every system; a
// Linux engine elsewhere (rootless: /run/user/<uid>/docker.sock) is set by stack.Open from the
// docker context.
var DockerSocket = "/var/run/docker.sock"

func Write(c *config.Config, st state.State) ([]string, error) {
	files := FilesOf(c.HomeDir())
	script := strings.ReplaceAll(switchScript, "\r\n", "\n")
	written := map[string]string{
		files.Switch: script,
		// Empty on purpose: compose reads .env from the project directory otherwise, and rihtim has
		// already expanded every variable.
		files.EnvFile: "",
	}
	gatewayHash := ""
	switch c.Gateway.Kind {
	case config.Caddy:
		caddyfile := Caddyfile(c, st)
		written[files.Caddyfile] = caddyfile
		gatewayHash = hash(caddyfile)
	case config.Traefik:
		plan, err := PlanTraefik(c)
		if err != nil {
			return nil, err
		}
		static, err := TraefikStatic(plan)
		if err != nil {
			return nil, err
		}
		written[files.Traefik] = static
		if err := writeStudio(c, plan, written); err != nil {
			return nil, err
		}
		gatewayHash = hash(static)
	}
	var compose string
	var warnings []string
	var err error
	if c.IsCompose() {
		delete(written, files.EnvFile)
		compose, warnings, err = Override(c, st, gatewayHash, hash(script))
		written[files.Override] = compose
		warnings = append(append([]string{}, c.Warnings...), warnings...)
	} else {
		compose, warnings, err = Compose(c, st, gatewayHash, hash(script))
		written[files.Compose] = compose
	}
	if err != nil {
		return nil, err
	}
	for path, content := range written {
		if err := writeIfChanged(path, content); err != nil {
			return nil, err
		}
	}
	return warnings, nil
}

func writeIfChanged(path, content string) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows refuses to replace a file a running container has mounted; written over instead.
		os.Remove(tmp)
		return os.WriteFile(path, []byte(content), 0o644)
	}
	return nil
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// Compose renders the compose file. Every value is final: a $ is written as $$, so compose expands
// nothing.
func Compose(c *config.Config, st state.State, gatewayHash, switchHash string) (string, []string, error) {
	files := FilesOf(c.HomeDir())
	var warnings []string
	enabled := map[string]bool{}
	for _, s := range c.Services {
		enabled[s.Name] = Enabled(s, st)
	}

	services := map[string]any{}
	var switched []string
	for _, s := range c.Services {
		if !enabled[s.Name] {
			continue
		}
		svc := map[string]any{}
		for k, v := range s.Compose {
			svc[k] = deepCopy(v)
		}
		svc["image"] = ImageOf(c, s)
		if ports := hostAccessPorts(c, s.Name); len(ports) > 0 {
			list, _ := svc["ports"].([]any)
			for _, p := range ports {
				list = append(list, p)
			}
			svc["ports"] = list
		}
		if s.Build != nil {
			svc["build"] = buildOf(c, s)
		}
		if env := s.Env.With(st.Env[s.Name]); len(env) > 0 {
			m := map[string]string{}
			for _, p := range env {
				m[p.Key] = p.Value
			}
			svc["environment"] = m
		}
		if add := actuator(c, st, s); add != nil {
			env, _ := svc["environment"].(map[string]string)
			if env == nil {
				env = map[string]string{}
			}
			maps.Copy(env, add.Env)
			list, _ := svc["volumes"].([]any)
			svc["volumes"] = append(list, actuatorMount(c, s))
			svc["environment"], svc["entrypoint"], svc["command"] = env, add.Command[:1], add.Command[1:]
		}
		svc["extra_hosts"] = withHostGateway(svc["extra_hosts"])
		if deps, dropped, changed := dependencies(c, s, enabled, st.Away); changed {
			svc["depends_on"] = deps
			if len(deps) == 0 {
				delete(svc, "depends_on")
			}
			if len(dropped) > 0 {
				warnings = append(warnings, i18n.F("%s: depends on %s, which is off; started without it", s.Name, strings.Join(dropped, ", ")))
			}
		}
		services[s.Name] = svc
		if s.Switch {
			switched = append(switched, fmt.Sprintf("%s=%d", s.Name, s.LocalPort))
		}
	}

	switchEnv := map[string]string{
		"SWITCH_SERVICES":     strings.Join(switched, " "),
		"SWITCH_GRACE":        fmt.Sprint(c.Switch.Grace),
		"SWITCH_STOP_TIMEOUT": fmt.Sprint(c.Switch.StopTimeout),
	}
	standins(c, enabled, switchEnv)
	switchVolumes := []any{
		DockerSocket + ":/var/run/docker.sock",
		bind(filepath.Dir(files.Switch), "/switch"),
		bind(filepath.Join(c.HomeDir(), state.Dir, state.SwitchDir), "/state"),
		// Where the switch says what it reaches: the one folder of the workspace it writes to.
		map[string]any{"type": "bind", "source": filepath.Join(c.HomeDir(), state.Dir, state.SeenDir), "target": "/seen", "bind": map[string]any{"create_host_path": true}},
	}
	volumes := map[string]any{}
	for k, v := range c.Volumes {
		volumes[k] = v
	}
	switch c.Gateway.Kind {
	case config.Caddy:
		services["gateway"] = map[string]any{
			"image":       c.Gateway.Image,
			"restart":     "unless-stopped",
			"ports":       []string{fmt.Sprintf("%d:80", c.Gateway.Port)},
			"extra_hosts": withHostGateway(nil),
			"volumes":     []any{bind(filepath.Dir(files.Caddyfile), "/etc/caddy")},
			// Caddy reads its config once: a new one recreates the container.
			"labels": map[string]string{"dev.config": gatewayHash},
		}
	case config.Traefik:
		plan, err := PlanTraefik(c)
		if err != nil {
			return "", nil, err
		}
		warnings = append(warnings, plan.Warnings...)
		services["gateway"] = traefikService(c, plan, gatewayHash)
		plan.studioServices(c, services)
		volumes[RoutesVolume] = map[string]any{}
		switchEnv["GATEWAY_KIND"] = config.Traefik
		switchEnv["GATEWAY_ENTRYPOINT"] = plan.EntryPoint
		switchEnv["GATEWAY_ROUTES"] = strings.Join(switchRoutes(c, st), " ")
		if plan.API != "" {
			switchEnv["GATEWAY_API"] = plan.API
		}
		switchVolumes = append(switchVolumes, map[string]any{"type": "volume", "source": RoutesVolume, "target": "/routes"})
		if plan.UserDynamic != "" {
			target := switchUserDynamic
			if info, err := os.Stat(plan.UserDynamic); err == nil && !info.IsDir() {
				target += "/" + filepath.Base(plan.UserDynamic)
			}
			switchVolumes = append(switchVolumes, bind(plan.UserDynamic, target))
			switchEnv["GATEWAY_USER_DYNAMIC"] = switchUserDynamic
		}
	}
	services["switch"] = map[string]any{
		"image":       c.Switch.Image,
		"restart":     "unless-stopped",
		"entrypoint":  []string{"sh", "/switch/switch.sh"},
		"extra_hosts": withHostGateway(nil),
		"volumes":     switchVolumes,
		"environment": switchEnv,
		"labels":      map[string]string{"dev.config": switchHash},
	}
	// The gateway and the switch reach every service: they join each network of the workspace.
	if len(c.Networks) > 0 {
		networks := []string{"default"}
		for name := range c.Networks {
			if name != "default" {
				networks = append(networks, name)
			}
		}
		sort.Strings(networks[1:])
		for _, name := range []string{"gateway", "switch", StudioAgent, StudioTrace} {
			if (name == StudioAgent || name == StudioTrace) && c.Service(name) != nil {
				continue
			}
			if svc, ok := services[name].(map[string]any); ok {
				svc["networks"] = networks
			}
		}
	}

	doc := map[string]any{"name": c.Project, "services": services}
	if len(volumes) > 0 {
		doc["volumes"] = volumes
	}
	if len(c.Networks) > 0 {
		doc["networks"] = c.Networks
	}
	var buf bytes.Buffer
	buf.WriteString("# Generated by rihtim from rihtim.yaml and .rihtim/state.json: edit those, not this.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(escapeDollars(doc)); err != nil {
		return "", nil, err
	}
	return buf.String(), warnings, enc.Close()
}

func buildOf(c *config.Config, s *config.Service) map[string]any {
	b := s.Build
	var contextDir, ref, revision string
	if b.Plain() {
		// A directory as it is: compose builds it, and its cache keeps a rebuild short.
		contextDir, ref, revision = c.Abs(b.Context), "directory", "as it is"
	} else {
		repoDir := c.Abs(c.Repos[b.Repo].Dir)
		contextDir = filepath.Join(repoDir, filepath.FromSlash(b.Context))
		ref, revision = "working tree", "unknown"
		if info, ok := source.ReadInfo(c.HomeDir(), s.Name); ok {
			contextDir, ref, revision = info.Context, info.Ref, info.Revision
		}
	}
	build := map[string]any{
		"context": contextDir,
		"labels":  map[string]string{LabelRef: ref, LabelRevision: revision},
	}
	if b.Builder != "" {
		builder := c.Builders[b.Builder]
		build["dockerfile_inline"] = builder.Dockerfile
		if len(builder.Contexts) > 0 {
			contexts := map[string]string{}
			for name, path := range builder.Contexts {
				contexts[name] = c.Abs(path)
			}
			build["additional_contexts"] = contexts
		}
	} else {
		build["dockerfile"] = b.Dockerfile
	}
	if len(b.Args) > 0 {
		build["args"] = b.Args
	}
	if b.Target != "" {
		build["target"] = b.Target
	}
	return build
}

// bind is a bind mount in compose's long syntax: a Windows path's drive letter would split the
// short one.
func bind(source, target string) map[string]any {
	return map[string]any{"type": "bind", "source": source, "target": target, "read_only": true}
}

// NamesHost tells whether the engine's containers know host.docker.internal by themselves and
// host-gateway leads elsewhere (Rancher Desktop on Windows). Set by stack.Open.
var NamesHost = func() bool { return false }

func withHostGateway(existing any) []any {
	out := []any{}
	if !NamesHost() {
		out = append(out, hostGateway)
	}
	if list, ok := existing.([]any); ok {
		for _, item := range list {
			if !isHostGateway(item) {
				out = append(out, item)
			}
		}
	}
	return out
}

// isHostGateway tells of hostGateway, in either of compose's spellings.
func isHostGateway(item any) bool {
	s, _ := item.(string)
	return strings.Replace(s, "=", ":", 1) == hostGateway
}

// dependencies are what s waits for, without the services that are off (dropped) and those away on
// the developer's machine: docker compose would start such a one's container, which the switch stops
// at once, and with "condition: service_healthy" s would then not start. In its stead s waits for what
// that service waits for. changed: they are not the ones in its compose entry.
func dependencies(c *config.Config, s *config.Service, enabled map[string]bool, away []string) (deps map[string]any, dropped []string, changed bool) {
	deps = map[string]any{}
	seen := map[string]bool{s.Name: true}
	var gone []string
	add := func(from *config.Service) {
		for name, d := range DependsOn(from) {
			on, known := enabled[name]
			switch {
			case seen[name]:
			case known && !on:
				if from == s {
					dropped = append(dropped, name)
				}
			case slices.Contains(away, name):
				gone = append(gone, name)
			default:
				deps[name] = d
			}
			seen[name] = true
		}
	}
	add(s)
	changed = len(dropped)+len(gone) > 0
	for i := 0; i < len(gone); i++ {
		if svc := c.Service(gone[i]); svc != nil {
			add(svc)
		}
	}
	sort.Strings(dropped)
	return deps, dropped, changed
}

// DependsOn is a service's depends_on in its long form.
func DependsOn(s *config.Service) map[string]any {
	switch deps := s.Compose["depends_on"].(type) {
	case map[string]any:
		return deps
	case []any:
		long := map[string]any{}
		for _, d := range deps {
			if name, ok := d.(string); ok {
				long[name] = map[string]any{"condition": "service_started"}
			}
		}
		return long
	}
	return nil
}

// deepCopy keeps the config's own maps out of the edits made to a service here.
func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = deepCopy(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = deepCopy(x)
		}
		return out
	default:
		return v
	}
}

func escapeDollars(v any) any {
	switch t := v.(type) {
	case string:
		return strings.ReplaceAll(t, "$", "$$")
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			out[k] = escapeDollars(x)
		}
		return out
	case map[string]string:
		out := map[string]string{}
		for k, x := range t {
			out[k] = strings.ReplaceAll(x, "$", "$$")
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = escapeDollars(x)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, x := range t {
			out[i] = strings.ReplaceAll(x, "$", "$$")
		}
		return out
	default:
		return v
	}
}

// Caddyfile renders the gateway's config. Every route tries the developer's machine first and the
// container second: a service started from the IDE answers as soon as it is up, and once it stops
// the requests go back to its container. A service that is off still routes to the developer's
// machine: its dev server is all there is (the UI before it has an image, say).
func Caddyfile(c *config.Config, st state.State) string {
	type route struct {
		path      string
		upstreams []string
	}
	var routes []route
	taken := map[string]bool{}
	add := func(s *config.Service, on bool) {
		if s.Route == "" || taken[s.Route] {
			return
		}
		var upstreams []string
		if s.LocalPort != 0 {
			upstreams = append(upstreams, fmt.Sprintf("%s:%d", hostName, s.LocalPort))
		}
		if on {
			upstreams = append(upstreams, fmt.Sprintf("%s:%d", s.Name, s.Port))
		}
		if len(upstreams) == 0 {
			return
		}
		taken[s.Route] = true
		routes = append(routes, route{s.Route, upstreams})
	}
	for _, s := range RouteOrder(c, st) {
		add(s, Enabled(s, st))
	}
	// The longest prefix first; the catch-all last.
	sort.SliceStable(routes, func(i, j int) bool { return len(routes[i].path) > len(routes[j].path) })

	var b strings.Builder
	b.WriteString(`# Generated by rihtim from rihtim.yaml: edit that, not this.
#
# The path prefix names the service and is stripped before the request is passed on, so the
# services keep their own paths: /order/api/orders reaches order-service as /api/orders.
{
	auto_https off
	admin off
}

(local_first) {
	# The first upstream that is not marked down: the developer's process, else the container.
	lb_policy first
	# A refused connection is tried on the next upstream within the same request...
	lb_try_duration 3s
	lb_try_interval 250ms
	# ...and keeps that upstream skipped for a while, so a stopped process costs one refused dial
	# per window, not one per request. A process started meanwhile is used once the window ends.
	fail_duration 5s
}

:80 {
`)
	for _, r := range routes {
		if r.path == "/" {
			fmt.Fprintf(&b, "\thandle {\n\t\treverse_proxy %s {\n\t\t\timport local_first\n\t\t}\n\t}\n", strings.Join(r.upstreams, " "))
			continue
		}
		fmt.Fprintf(&b, "\thandle_path %s/* {\n\t\treverse_proxy %s {\n\t\t\timport local_first\n\t\t\theader_up X-Forwarded-Prefix %s\n\t\t}\n\t}\n", r.path, strings.Join(r.upstreams, " "), r.path)
	}
	if !taken["/"] {
		b.WriteString("\thandle {\n\t\trespond \"rihtim gateway: no service has the route / (rihtim.yaml)\" 404\n\t}\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// standins tells the switch which services get a stand-in, by the port each listens on in its
// container, and the image it runs: the gateway's Traefik, which the stack has anyway.
func standins(c *config.Config, enabled map[string]bool, env map[string]string) {
	if c.Gateway.Kind != config.Traefik {
		return
	}
	var list []string
	for _, s := range c.Services {
		if port := standinPort(c, s); s.Switch && enabled[s.Name] && port > 0 {
			list = append(list, fmt.Sprintf("%s=%d", s.Name, port))
		}
	}
	if len(list) > 0 {
		env["SWITCH_STANDINS"] = strings.Join(list, " ")
		env["SWITCH_STANDIN_IMAGE"] = c.Gateway.Image
	}
}

// standinPort is the port others reach a service on in its container: its route's, else the only one
// it is known to have, else the only one another service's environment names; 0: not known.
func standinPort(c *config.Config, s *config.Service) int {
	if s.Port > 0 {
		return s.Port
	}
	if ports := s.ContainerPorts(); len(ports) > 0 {
		if len(ports) == 1 {
			return ports[0]
		}
		return 0
	}
	if access := c.HostAccessOf(s.Name); len(access) == 1 {
		return access[0].Port
	}
	return 0
}

// StandinName is the container of a service's stand-in, as switch.sh names it.
func StandinName(project, service string) string { return project + "-" + service + "-local" }
