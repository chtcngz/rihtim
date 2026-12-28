package generate

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/state"
)

// Traefik as the gateway. Its static configuration is written by rihtim (traefik.yml, from the
// project's own static configuration and rihtim.yaml's gateway.static); its routes to the services
// of rihtim.yaml are written by the switch, which knows at every moment whether a service answers
// on the developer's machine or in its container, into a volume Traefik watches. Services that
// carry their own traefik.* labels keep them: Traefik reads them from Docker as before.
const (
	// In the gateway's container.
	traefikStaticDir = "/rihtim/static"
	traefikRoutesDir = "/rihtim/dynamic"
	// The volume the switch writes the routes into and Traefik reads them from.
	RoutesVolume = "rihtim-routes"
	// rihtim's own way to Traefik's API and dashboard, published on the dashboard port: an entry
	// point of its own, whatever the project's api.insecure says.
	APIEntryPoint = "rihtim-api"
	apiPort       = "18080"
	// Where the switch reads the project's own dynamic configuration, to copy it next to the routes:
	// Traefik has one file provider.
	switchUserDynamic = "/user-dynamic"
)

// TraefikPlan is what the gateway's static configuration came to.
type TraefikPlan struct {
	Policy StudioPolicy
	Studio StudioPlan
	Static map[string]any
	// The entry point on the container's port 80, which the routes of rihtim.yaml are on.
	EntryPoint string
	// The project's own file provider: the host path of its directory or file, copied by the switch
	// next to the routes.
	UserDynamic string
	// rihtim's entry point to the API (with a dashboard port).
	API      string
	Warnings []string
}

// PlanTraefik merges the project's static configuration with what rihtim needs.
func PlanTraefik(c *config.Config) (TraefikPlan, error) {
	plan, err := BaseTraefik(c)
	if err != nil {
		return plan, err
	}
	prepareStudio(c, &plan)
	return plan, nil
}

// BaseTraefik lets Studio repair a stale policy after a service or entry point changes.
func BaseTraefik(c *config.Config) (TraefikPlan, error) {
	plan := TraefikPlan{Static: map[string]any{}}
	if f := c.Gateway.StaticFile; f != "" {
		data, err := os.ReadFile(c.Abs(f))
		if err != nil {
			return plan, fmt.Errorf("gateway.static_file: %w", err)
		}
		var m map[string]any
		if err := yaml.Unmarshal(data, &m); err != nil {
			return plan, fmt.Errorf("gateway.static_file %s: %w", f, err)
		}
		plan.Static = m
	}
	deepMerge(plan.Static, deepCopy(toStringMap(c.Gateway.Static)).(map[string]any))
	static := plan.Static

	// The entry point on :80 carries the routes; one is added if the project has none.
	eps := childMap(static, "entryPoints")
	names := make([]string, 0, len(eps))
	for name := range eps {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ep, _ := eps[name].(map[string]any)
		if addr, _ := getCI(ep, "address").(string); addressPort(addr) == "80" {
			plan.EntryPoint = name
			break
		}
	}
	if plan.EntryPoint == "" {
		plan.EntryPoint = "web"
		if _, taken := eps["web"]; taken {
			plan.EntryPoint = "rihtim"
		}
		eps[plan.EntryPoint] = map[string]any{"address": ":80"}
	}

	// Traefik logs only errors unless told otherwise: a gateway that works writes nothing, and its
	// Logs tab would stay empty. INFO tells it started, its providers and what it could not route.
	logs := childMap(static, "log")
	if getCI(logs, "level") == nil {
		logs["level"] = "INFO"
	}
	if path, _ := getCI(logs, "filePath").(string); path != "" {
		plan.Warnings = append(plan.Warnings, i18n.F("gateway: Traefik writes its log to %s in its container (log.filePath), not to its output: the Logs tab cannot show it", path))
	}

	providers := childMap(static, "providers")
	// The project's file provider moves next to the routes (the switch copies it there).
	if file, ok := getCI(providers, "file").(map[string]any); ok {
		path, _ := getCI(file, "directory").(string)
		if path == "" {
			path, _ = getCI(file, "filename").(string)
		}
		if path != "" {
			if host := hostPathOf(c, path); host != "" {
				plan.UserDynamic = host
			} else {
				plan.Warnings = append(plan.Warnings, i18n.F("gateway: the file provider's %s is not mounted from the workspace (gateway.compose.volumes); its routes are left out", path))
			}
		}
		deleteCI(providers, "file")
	}
	providers["file"] = map[string]any{"directory": traefikRoutesDir, "watch": true}
	// Only this workspace's containers: another workspace, or the project run by docker compose
	// itself, has its own Traefik.
	constraint := fmt.Sprintf("Label(`com.docker.compose.project`,`%s`)", c.Project)
	if docker, ok := getCI(providers, "docker").(map[string]any); !ok {
		providers["docker"] = map[string]any{"exposedByDefault": false, "constraints": constraint}
	} else if getCI(docker, "constraints") == nil {
		docker["constraints"] = constraint
	}
	if c.Gateway.DashboardPort > 0 {
		api := childMap(static, "api")
		if getCI(api, "dashboard") == nil {
			api["dashboard"] = true
		}
		eps[APIEntryPoint] = map[string]any{"address": ":" + apiPort}
		plan.API = APIEntryPoint
	}
	return plan, nil
}

// TraefikStatic is traefik.yml.
func TraefikStatic(plan TraefikPlan) (string, error) {
	data, err := yaml.Marshal(plan.Static)
	if err != nil {
		return "", err
	}
	return "# Generated by rihtim from rihtim.yaml (gateway): edit that, not this.\n" + string(data), nil
}

func traefikService(c *config.Config, plan TraefikPlan, staticHash string) map[string]any {
	files := FilesOf(c.HomeDir())
	svc := map[string]any{}
	for k, v := range c.Gateway.Compose {
		svc[k] = deepCopy(v)
	}
	svc["image"] = c.Gateway.Image
	if _, set := svc["restart"]; !set {
		svc["restart"] = "unless-stopped"
	}
	svc["command"] = []string{"--configFile=" + traefikStaticDir + "/traefik.yml"}
	ports := []any{fmt.Sprintf("%d:80", c.Gateway.Port)}
	if c.Gateway.DashboardPort > 0 {
		ports = append(ports, fmt.Sprintf("127.0.0.1:%d:%s", c.Gateway.DashboardPort, apiPort))
	}
	if list, ok := svc["ports"].([]any); ok {
		for _, p := range list {
			// The project's :80 is the gateway's port.
			if s, ok := p.(string); ok && hostPort(s) == "80" {
				continue
			}
			if _, published, _, _ := config.PortParts(p); published == "80" {
				continue
			}
			ports = append(ports, p)
		}
	}
	svc["ports"] = ports
	volumes := []any{
		bind(filepath.Dir(files.Traefik), traefikStaticDir),
		map[string]any{"type": "volume", "source": RoutesVolume, "target": traefikRoutesDir, "read_only": true},
		DockerSocket + ":/var/run/docker.sock:ro",
	}
	if list, ok := svc["volumes"].([]any); ok {
		for _, v := range list {
			if targetOf(v) == "/var/run/docker.sock" {
				continue
			}
			volumes = append(volumes, absVolume(c, v))
		}
	}
	svc["volumes"] = volumes
	svc["extra_hosts"] = withHostGateway(svc["extra_hosts"])
	// Traefik reads its static configuration once: a new one recreates the container.
	svc["labels"] = withLabel(svc["labels"], "dev.config", staticHash)
	return svc
}

// switchRoutes is the switch's list of routes: name,route,strip,upstream,local port,entry points,
// tls,middlewares. upstream is the container (- for a service that is off: only the developer's
// machine); entry points and middlewares are ;-separated, tls {} or key=value;... (- for none).
func switchRoutes(c *config.Config, st state.State) []string {
	var out []string
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	for _, r := range routesOf(c, st) {
		strip := "1"
		if !r.strip {
			strip = "0"
		}
		upstream := "-"
		if r.container != "" {
			upstream = "http://" + r.container
		}
		out = append(out, fmt.Sprintf("%s,%s,%s,%s,%d,%s,%s,%s", r.name, r.path, strip, upstream, r.local, dash(r.entryPoints), dash(r.tls), dash(r.middlewares)))
	}
	return out
}

type route struct {
	name, path string
	local      int
	container  string // host:port, "" for a service that is off
	strip      bool
	// The project's router: entry points and middlewares ;-separated, tls {} or key=value;...
	entryPoints, tls, middlewares string
}

// routerOf is a route's router as the switch takes it.
func routerOf(r *route, rt *config.Router) {
	if rt == nil {
		return
	}
	r.entryPoints = strings.Join(rt.EntryPoints, ";")
	r.middlewares = strings.Join(rt.Middlewares, ";")
	if on, opts, _ := rt.TLSSettings(); on {
		r.tls = "{}"
		if len(opts) > 0 {
			keys := make([]string, 0, len(opts))
			for k := range opts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var pairs []string
			for _, k := range keys {
				pairs = append(pairs, k+"="+opts[k])
			}
			r.tls = strings.Join(pairs, ";")
		}
	}
}

// RouteURL is where a service's route is reached from the developer's browser: the gateway's
// port, or the port its router's entry point is published on; https with TLS. "" if that entry
// point is not published.
func RouteURL(c *config.Config, plan TraefikPlan, s *config.Service) string {
	if s.Route == "" {
		return ""
	}
	path := strings.TrimSuffix(s.Route, "/") + "/"
	scheme, port := "http", c.Gateway.Port
	if rt := s.Router; rt != nil {
		if on, _, _ := rt.TLSSettings(); on {
			scheme = "https"
		}
		if len(rt.EntryPoints) > 0 {
			port = EntryPointPort(c, plan, rt.EntryPoints[0])
		}
	}
	switch {
	case port == 0:
		return ""
	case (scheme == "http" && port == 80) || (scheme == "https" && port == 443):
		return fmt.Sprintf("%s://localhost%s", scheme, path)
	}
	return fmt.Sprintf("%s://localhost:%d%s", scheme, port, path)
}

// RoutersURL is where a service whose own routers the switch carries is reached from the
// developer's browser, by the host of its rule. "" when its rule names neither host nor path, or
// its entry point is not published.
func RoutersURL(c *config.Config, plan TraefikPlan, r *config.Routers) string {
	if r.Host == "" && r.Path == "" {
		return ""
	}
	eps := childMap(plan.Static, "entryPoints")
	name := plan.EntryPoint
	if len(r.EntryPoints) > 0 {
		name = r.EntryPoints[0]
	} else if r.TLS {
		// On every entry point: the browser takes the one on :443.
		for n := range eps {
			if addr, _ := getCI(mapOf(eps[n]), "address").(string); addressPort(addr) == "443" {
				name = n
			}
		}
	}
	port := EntryPointPort(c, plan, name)
	if port == 0 {
		return ""
	}
	scheme, usual := "http", 80
	if r.TLS || getCI(mapOf(getCI(mapOf(getCI(eps, name)), "http")), "tls") != nil {
		scheme, usual = "https", 443
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	if port != usual {
		host = fmt.Sprintf("%s:%d", host, port)
	}
	return scheme + "://" + host + r.Path + "/"
}

// EntryPointPort is the host port an entry point of the gateway is published on; 0 if none.
func EntryPointPort(c *config.Config, plan TraefikPlan, name string) int {
	if name == plan.EntryPoint {
		return c.Gateway.Port
	}
	ep, _ := getCI(childMap(plan.Static, "entryPoints"), name).(map[string]any)
	addr, _ := getCI(ep, "address").(string)
	target := addressPort(addr)
	if target == "" {
		return 0
	}
	list, _ := c.Gateway.Compose["ports"].([]any)
	for _, p := range list {
		_, published, t, _ := config.PortParts(p)
		if t != target {
			continue
		}
		if published == "" {
			published = t
		}
		port, _ := strconv.Atoi(strings.SplitN(published, "-", 2)[0])
		return port
	}
	return 0
}

// routesOf are the gateway's routes, the longest prefix first and the catch-all last. A service
// that is off still routes to the developer's machine: its dev server is all there is (a UI before
// it has an image, say).
func routesOf(c *config.Config, st state.State) []route {
	var routes []route
	taken := map[string]bool{}
	add := func(s *config.Service, on bool) {
		if s.Route == "" || taken[s.Route] {
			return
		}
		r := route{name: s.Name, path: s.Route, local: s.LocalPort, strip: s.Strips()}
		routerOf(&r, s.Router)
		if on {
			r.container = fmt.Sprintf("%s:%d", s.Name, s.Port)
		}
		if r.local == 0 && r.container == "" {
			return
		}
		taken[s.Route] = true
		routes = append(routes, r)
	}
	for _, s := range RouteOrder(c, st) {
		add(s, Enabled(s, st))
	}
	sort.SliceStable(routes, func(i, j int) bool { return len(routes[i].path) > len(routes[j].path) })
	return routes
}

// --- helpers for maps read from YAML -----------------------------------------------------------

// Traefik's keys are case-insensitive: entrypoints is entryPoints.
func getCI(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	if v, ok := m[key]; ok {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func deleteCI(m map[string]any, key string) {
	for k := range m {
		if strings.EqualFold(k, key) {
			delete(m, k)
		}
	}
}

// childMap is m[key] (any case), made a map if it is not one yet.
func childMap(m map[string]any, key string) map[string]any {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			if child, ok := v.(map[string]any); ok {
				return child
			}
			delete(m, k)
		}
	}
	child := map[string]any{}
	m[key] = child
	return child
}

// deepMerge puts src over dst, maps merged key by key (any case).
func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		existing := k
		for dk := range dst {
			if strings.EqualFold(dk, k) {
				existing = dk
			}
		}
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[existing].(map[string]any); ok {
				deepMerge(dm, sm)
				continue
			}
		}
		delete(dst, existing)
		dst[k] = v
	}
}

func toStringMap(m map[string]any) any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// addressPort is the port of a Traefik address (":80", "0.0.0.0:80/tcp").
func addressPort(addr string) string {
	addr = strings.SplitN(addr, "/", 2)[0]
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i+1:]
	}
	return ""
}

// hostPort is the host side of a compose port ("80:80", "127.0.0.1:8080:80", "80").
func hostPort(p string) string {
	parts := strings.Split(strings.SplitN(p, "/", 2)[0], ":")
	if len(parts) == 1 {
		return parts[0]
	}
	return parts[len(parts)-2]
}

// SplitVolume splits a compose short volume ("src:dst[:mode]"), a Windows drive in src included.
func SplitVolume(v string) (src, dst, mode string) {
	prefix := ""
	if len(v) > 2 && v[1] == ':' && (v[2] == '\\' || v[2] == '/') {
		prefix, v = v[:2], v[2:]
	}
	parts := strings.Split(v, ":")
	switch len(parts) {
	case 1:
		return "", prefix + parts[0], ""
	case 2:
		return prefix + parts[0], parts[1], ""
	default:
		return prefix + parts[0], parts[1], parts[2]
	}
}

func targetOf(v any) string {
	switch t := v.(type) {
	case string:
		_, dst, _ := SplitVolume(t)
		return dst
	case map[string]any:
		s, _ := t["target"].(string)
		return s
	}
	return ""
}

// IsBindSource: a volume source that is a path, not a named volume.
func IsBindSource(src string) bool {
	return strings.HasPrefix(src, ".") || strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") ||
		(len(src) > 1 && src[1] == ':') || strings.Contains(src, "/") || strings.Contains(src, `\`)
}

// absVolume makes a relative bind's source absolute: compose's project directory is the workspace,
// and a mount reads clearer with its path.
func absVolume(c *config.Config, v any) any {
	switch t := v.(type) {
	case string:
		src, dst, mode := SplitVolume(t)
		if src == "" || !IsBindSource(src) || filepath.IsAbs(src) || strings.HasPrefix(src, "/") {
			return v
		}
		m := map[string]any{"type": "bind", "source": c.Abs(src), "target": dst}
		if strings.Contains(mode, "ro") {
			m["read_only"] = true
		}
		return m
	case map[string]any:
		if t["type"] == "bind" {
			if src, ok := t["source"].(string); ok && !filepath.IsAbs(src) && !strings.HasPrefix(src, "/") {
				out := deepCopy(t).(map[string]any)
				out["source"] = c.Abs(src)
				return out
			}
		}
	}
	return v
}

// hostPathOf finds the host path a path in the gateway's container is mounted from.
func hostPathOf(c *config.Config, path string) string {
	list, _ := c.Gateway.Compose["volumes"].([]any)
	best, bestLen := "", -1
	for _, v := range list {
		var src, dst string
		switch t := v.(type) {
		case string:
			src, dst, _ = SplitVolume(t)
		case map[string]any:
			src, _ = t["source"].(string)
			dst, _ = t["target"].(string)
		}
		if src == "" || !IsBindSource(src) || dst == "" {
			continue
		}
		dst = strings.TrimSuffix(dst, "/")
		if path == dst || strings.HasPrefix(path, dst+"/") {
			if len(dst) > bestLen {
				best = filepath.Join(c.Abs(src), filepath.FromSlash(strings.TrimPrefix(path, dst)))
				bestLen = len(dst)
			}
		}
	}
	return best
}

func withLabel(labels any, key, value string) any {
	switch t := labels.(type) {
	case map[string]any:
		out := deepCopy(t).(map[string]any)
		out[key] = value
		return out
	case []any:
		out := map[string]any{}
		for _, l := range t {
			if s, ok := l.(string); ok {
				k, v, _ := strings.Cut(s, "=")
				out[k] = v
			}
		}
		out[key] = value
		return out
	}
	return map[string]any{key: value}
}

// HostPathOf is the file of the workspace a path of the gateway's container is mounted from; "" if
// it is not.
func HostPathOf(c *config.Config, path string) string { return hostPathOf(c, path) }
