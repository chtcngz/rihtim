package config

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// The gateway of a compose workspace is the project's own Traefik service, run by rihtim: its
// static configuration (its command's flags, its TRAEFIK_* variables or the traefik.yml it mounts)
// is merged with what rihtim needs and given to it as one file; its ports, mounts and labels stay.

// GatewayName is the gateway's service: the project's Traefik service, or rihtim's own "gateway".
func (c *Config) GatewayName() string {
	if c.Gateway.Service != "" {
		return c.Gateway.Service
	}
	return c.freeName("gateway")
}

// SwitchName is the switch's service: "switch", unless the project has a service of that name.
func (c *Config) SwitchName() string { return c.freeName("switch") }

// freeName is name, or rihtim-<name> when a service of the project has it.
func (c *Config) freeName(name string) string {
	if !c.IsCompose() {
		return name
	}
	taken := c.Service(name) != nil || c.Gateway.Service == name
	for _, t := range c.Templates {
		taken = taken || t == name
	}
	if taken {
		return "rihtim-" + name
	}
	return name
}

// gatewayServiceOf is the project's Traefik service: rihtim.yaml's gateway.service, else the one
// named traefik or running a traefik image. "" for none.
func (c *Config) gatewayServiceOf(order []string, services map[string]any) string {
	if c.Gateway.Kind != "" && c.Gateway.Kind != Traefik {
		return ""
	}
	switch c.Gateway.Service {
	case "none":
		c.Gateway.Service = ""
		return ""
	case "":
	default:
		if _, ok := services[c.Gateway.Service]; ok {
			return c.Gateway.Service
		}
		c.Warnings = append(c.Warnings, i18n.F("%s: gateway.service: the compose project has no service %s; rihtim runs a gateway of its own", FileName, c.Gateway.Service))
		c.Gateway.Service = ""
		return ""
	}
	if _, ok := services["traefik"]; ok {
		return "traefik"
	}
	for _, name := range order {
		img, _ := mapOf(services[name])["image"].(string)
		if IsTraefikImage(img) {
			return name
		}
	}
	return ""
}

// IsTraefikImage: traefik:v3.6, docker.io/library/traefik, not traefik/whoami.
func IsTraefikImage(image string) bool {
	repo := strings.ToLower(image)
	if i := strings.Index(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		repo = repo[i+1:]
	}
	repo, _, _ = strings.Cut(repo, ":")
	return repo == "traefik"
}

// gatewayFromModel makes the project's Traefik service the gateway.
func (c *Config) gatewayFromModel(name string, raw map[string]any, published map[string]bool) error {
	c.Gateway.Service = name
	c.Gateway.Kind = Traefik
	if c.Gateway.Image == "" {
		c.Gateway.Image, _ = raw["image"].(string)
	}
	static := map[string]any{}
	configFile := ""
	for _, arg := range stringList(raw["command"]) {
		arg = strings.TrimLeft(arg, "-")
		key, value, hasValue := strings.Cut(arg, "=")
		if strings.EqualFold(key, "configfile") {
			configFile = value
			continue
		}
		var v any = true
		if hasValue {
			v = typedValue(value)
		}
		setPath(static, strings.Split(key, "."), v)
	}
	env := map[string]any{}
	for k, v := range mapOf(raw["environment"]) {
		if rest, ok := strings.CutPrefix(k, "TRAEFIK_"); ok {
			setPath(static, strings.Split(strings.ToLower(rest), "_"), typedValue(str(v)))
			continue
		}
		env[k] = v
	}

	// The project's traefik.yml: --configFile, or one mounted where Traefik looks for it.
	volumes, _ := raw["volumes"].([]any)
	if configFile == "" {
		for _, candidate := range []string{"/etc/traefik/traefik.yml", "/etc/traefik/traefik.yaml", "/traefik.yml", "/traefik.yaml"} {
			if host := mountedFrom(volumes, candidate); host != "" {
				if fi, err := os.Stat(host); err == nil && !fi.IsDir() {
					configFile = candidate
					break
				}
			}
		}
	}
	var fileStatic map[string]any
	if configFile != "" && c.Gateway.StaticFile == "" {
		host := mountedFrom(volumes, configFile)
		switch {
		case host == "":
			c.Warnings = append(c.Warnings, i18n.F("%s: its configuration %s is not mounted from a file; give gateway.static in %s", name, configFile, FileName))
		case strings.HasSuffix(strings.ToLower(host), ".toml"):
			c.Warnings = append(c.Warnings, i18n.F("%s: %s is TOML; rihtim reads YAML: convert it, or give gateway.static in %s", name, configFile, FileName))
		default:
			c.Gateway.StaticFile = c.relPath(host)
		}
	}
	if c.Gateway.StaticFile != "" {
		if data, err := os.ReadFile(c.Abs(c.Gateway.StaticFile)); err == nil {
			_ = yaml.Unmarshal(data, &fileStatic)
		}
	}
	// Flags and variables go over the file; rihtim.yaml's gateway.static over both.
	merged := map[string]any{}
	for k, v := range static {
		merged[k] = v
	}
	for k, v := range c.Gateway.Static {
		merged[k] = v
	}
	c.Gateway.Static = merged

	insecure := false
	for _, m := range []map[string]any{fileStatic, static} {
		if api := mapOf(getCI(m, "api")); api != nil && getCI(api, "insecure") == true {
			insecure = true
		}
	}
	// Ports: its :80 is the gateway's port, its dashboard's the dashboard port, the rest kept.
	var ports []any
	list, _ := raw["ports"].([]any)
	for _, p := range list {
		_, host, target, _ := PortParts(p)
		switch {
		case target == "80" && host != "":
			if c.Gateway.Port == 0 {
				c.Gateway.Port, _ = strconv.Atoi(host)
			}
			continue
		case target == "8080" && insecure && host != "":
			if c.Gateway.DashboardPort == 0 {
				c.Gateway.DashboardPort, _ = strconv.Atoi(host)
			}
			continue
		}
		ports = append(ports, p)
	}
	if c.Gateway.DashboardPort == 0 {
		// rihtim reaches Traefik's API there (the Traefik tab) whatever api.insecure says.
		p := 8099
		for published[strconv.Itoa(p)] {
			p++
		}
		c.Gateway.DashboardPort = p
	}

	compose := map[string]any{}
	for k, v := range raw {
		compose[k] = v
	}
	for _, k := range []string{"image", "command", "entrypoint", "profiles"} {
		delete(compose, k)
	}
	compose["ports"] = ports
	compose["environment"] = env
	var vols []any
	for _, v := range volumes {
		if targetOfVolume(v) == "/var/run/docker.sock" {
			continue
		}
		vols = append(vols, v)
	}
	compose["volumes"] = vols
	c.Gateway.Compose = compose
	return nil
}

// gatewayStatic is Traefik's static configuration as the project and rihtim.yaml give it.
func (c *Config) gatewayStatic() map[string]any {
	static := map[string]any{}
	if c.Gateway.StaticFile != "" {
		if data, err := os.ReadFile(c.Abs(c.Gateway.StaticFile)); err == nil {
			_ = yaml.Unmarshal(data, &static)
		}
	}
	if static == nil {
		static = map[string]any{}
	}
	// The providers of both: which containers Traefik takes may be said in either.
	for k, v := range c.Gateway.Static {
		if strings.EqualFold(k, "providers") {
			both := map[string]any{}
			for p, x := range mapOf(getCI(static, "providers")) {
				both[strings.ToLower(p)] = x
			}
			for p, x := range mapOf(v) {
				p = strings.ToLower(p)
				one := map[string]any{}
				for f, y := range mapOf(both[p]) {
					one[strings.ToLower(f)] = y
				}
				for f, y := range mapOf(x) {
					one[strings.ToLower(f)] = y
				}
				both[p] = one
			}
			k, v = "providers", both
		}
		static[k] = v
	}
	return static
}

// webEntryPoints are the gateway's entry points on :80, which a router must be on to become a
// route; "web" (which rihtim adds) when it has none.
func (c *Config) webEntryPoints() map[string]bool {
	out := map[string]bool{}
	static := c.gatewayStatic()
	for name, ep := range mapOf(getCI(static, "entryPoints")) {
		addr := strings.SplitN(str(getCI(mapOf(ep), "address")), "/", 2)[0]
		if strings.HasSuffix(addr, ":80") {
			out[name] = true
		}
	}
	if len(out) == 0 {
		out["web"] = true
	}
	return out
}

// mountedFrom is the host path a container path is mounted from (compose's model: absolute
// sources), "" if none.
func mountedFrom(volumes []any, target string) string {
	best, bestLen := "", -1
	for _, v := range volumes {
		m := mapOf(v)
		if m == nil || m["type"] != "bind" {
			continue
		}
		src, _ := m["source"].(string)
		dst, _ := m["target"].(string)
		if src == "" || dst == "" {
			continue
		}
		dst = strings.TrimSuffix(dst, "/")
		if target == dst || strings.HasPrefix(target, dst+"/") {
			if len(dst) > bestLen {
				rest := strings.TrimPrefix(target, dst)
				best = filepath.Join(src, filepath.FromSlash(path.Clean("/"+rest)))
				bestLen = len(dst)
			}
		}
	}
	return best
}

func targetOfVolume(v any) string {
	switch t := v.(type) {
	case map[string]any:
		s, _ := t["target"].(string)
		return s
	case string:
		parts := strings.Split(t, ":")
		if len(parts) >= 2 {
			return parts[1]
		}
		return parts[0]
	}
	return ""
}

func typedValue(s string) any {
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	}
	return s
}

// setPath sets m[a][b][c] = v.
func setPath(m map[string]any, keys []string, v any) {
	for i, k := range keys {
		if i == len(keys)-1 {
			m[k] = v
			return
		}
		next, ok := m[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[k] = next
		}
		m = next
	}
}

// getCI is m[key], the key in any case: Traefik's keys are case-insensitive.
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

// --- routes from Traefik labels ------------------------------------------------------------------

type labelRoute struct {
	router, path string
	port         int
	strip        bool
	drop         []string
	entryPoints  []string
	middlewares  []string
	tls          any
	notes        []string
}

var pathPrefixRule = regexp.MustCompile("^\\s*PathPrefix\\(\\s*`(/[^`]*)`\\s*\\)\\s*$")

// routeFromLabels: a service's one HTTP router with a plain PathPrefix rule is a route of the
// gateway, one rihtim can send to the developer's machine; its labels are taken off the container
// while rihtim runs it (the route stands in for them). Its entry points, TLS and the middlewares of
// the file provider (simple-chain@file) are kept on the route's router; a stripprefix of the same
// prefix is the route's own. A Host rule, TLS domains, or a middleware defined in the service's own
// labels keep it a label.
func routeFromLabels(name string, svc map[string]any, web map[string]bool) (labelRoute, bool) {
	labels := map[string]string{}
	for k, v := range mapOf(svc["labels"]) {
		labels[k] = str(v)
	}
	var none labelRoute
	routers := map[string]bool{}
	for k := range labels {
		if rest, ok := strings.CutPrefix(k, "traefik.http.routers."); ok {
			routers[strings.SplitN(rest, ".", 2)[0]] = true
		}
	}
	if len(routers) != 1 {
		if len(routers) > 1 {
			none.notes = append(none.notes, i18n.F("%s: %d Traefik HTTP routers; kept as labels", name, len(routers)))
		}
		return none, false
	}
	var router string
	for r := range routers {
		router = r
	}
	prefix := "traefik.http.routers." + router + "."
	m := pathPrefixRule.FindStringSubmatch(labels[prefix+"rule"])
	if m == nil {
		return none, false
	}
	r := labelRoute{router: router, path: strings.TrimSuffix(m[1], "/")}
	if r.path == "" {
		r.path = "/"
	}
	// On entry points other than the :80 one (websecure): kept on the route's router.
	if eps := labels[prefix+"entrypoints"]; eps != "" {
		var list []string
		onWeb := true
		for _, ep := range strings.Split(eps, ",") {
			ep = strings.TrimSpace(ep)
			list = append(list, ep)
			onWeb = onWeb && web[ep]
		}
		if !onWeb {
			r.entryPoints = list
		}
	}
	tlsOpts := map[string]any{}
	for k, v := range labels {
		rest, ok := strings.CutPrefix(k, prefix+"tls")
		if !ok {
			continue
		}
		switch strings.ToLower(rest) {
		case "":
			if v == "true" {
				r.tls = true
			}
		case ".certresolver":
			tlsOpts["certresolver"] = v
		case ".options":
			tlsOpts["options"] = v
		default:
			none.notes = append(none.notes, i18n.F("%s: Traefik router %s has %s; kept as labels", name, router, k))
			return none, false
		}
	}
	if len(tlsOpts) > 0 {
		r.tls = tlsOpts
	}
	for k := range labels {
		if strings.HasPrefix(k, prefix) {
			r.drop = append(r.drop, k)
		}
	}
	if mws := labels[prefix+"middlewares"]; mws != "" {
		for _, mw := range strings.Split(mws, ",") {
			mw = strings.TrimSpace(mw)
			if mw == "" {
				continue
			}
			local := strings.TrimSuffix(mw, "@docker")
			key := "traefik.http.middlewares." + local + ".stripprefix.prefixes"
			if p, ok := labels[key]; ok && strings.TrimSuffix(p, "/") == strings.TrimSuffix(m[1], "/") {
				r.strip = true
				r.drop = append(r.drop, key)
				continue
			}
			if strings.Contains(mw, "@") && !strings.HasSuffix(mw, "@docker") {
				// The file provider's (the project's middleware.yml) or Traefik's own.
				r.middlewares = append(r.middlewares, mw)
				continue
			}
			for k := range labels {
				if strings.HasPrefix(k, "traefik.http.middlewares."+local+".") {
					none.notes = append(none.notes, i18n.F("%s: Traefik router %s uses %s, defined in its own labels; kept as labels (move it to the dynamic configuration file to route it to your machine)", name, router, local))
					return none, false
				}
			}
			// Another container's: the docker provider's.
			r.middlewares = append(r.middlewares, local+"@docker")
		}
	}
	// The service's port: its Traefik service's, else the one it exposes.
	for k, v := range labels {
		if strings.HasPrefix(k, "traefik.http.services.") {
			if strings.HasSuffix(k, ".loadbalancer.server.port") {
				r.port, _ = strconv.Atoi(v)
			}
			r.drop = append(r.drop, k)
		}
	}
	if r.port == 0 {
		r.port = singlePort(svc)
	}
	if r.port == 0 {
		none.notes = append(none.notes, i18n.F("%s: Traefik router %s has no port (loadbalancer.server.port); kept as labels", name, router))
		return none, false
	}
	// traefik.enable alone means nothing once the router is gone.
	others := 0
	for k := range labels {
		if strings.HasPrefix(k, "traefik.") && k != "traefik.enable" && !containsString(r.drop, k) {
			others++
		}
	}
	if others == 0 {
		if _, ok := labels["traefik.enable"]; ok {
			r.drop = append(r.drop, "traefik.enable")
		}
	}
	sort.Strings(r.drop)
	return r, true
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
