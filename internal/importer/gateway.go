package importer

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// gatewayOf turns the project's Traefik service into the gateway: its static configuration (from
// its command, TRAEFIK_* variables or its traefik.yml) and its ports, mounts and labels. rihtim runs
// it with that configuration and adds its own routes and providers.
func (cv *converter) gatewayOf(name string) omap {
	raw := deepCopy(cv.l.services[name]).(map[string]any)
	base := cv.l.base[name]
	out := omap{{"kind", "traefik"}}
	if img, ok := raw["image"].(string); ok && img != "" {
		out = append(out, kv{"image", img})
	}

	static := map[string]any{}
	var fileStatic map[string]any
	configFile := ""
	for _, arg := range commandOf(raw["command"]) {
		arg = strings.TrimLeft(arg, "-")
		key, value, hasValue := strings.Cut(arg, "=")
		if strings.EqualFold(key, "configfile") {
			configFile = value
			continue
		}
		var v any = true
		if hasValue {
			v = typed(value)
		}
		setPath(static, strings.Split(key, "."), v)
	}
	env := envOf(raw["environment"])
	var keptEnv omap
	for _, e := range env {
		if rest, ok := strings.CutPrefix(e.k, "TRAEFIK_"); ok {
			setPath(static, strings.Split(strings.ToLower(rest), "_"), typed(scalar(e.v)))
			continue
		}
		keptEnv = append(keptEnv, e)
	}

	// The project's traefik.yml: --configFile, or one mounted where Traefik looks for it.
	volumes, _ := raw["volumes"].([]any)
	if configFile == "" {
		for _, candidate := range []string{"/etc/traefik/traefik.yml", "/etc/traefik/traefik.yaml", "/traefik.yml", "/traefik.yaml"} {
			if host := mountedFrom(volumes, base, candidate); host != "" {
				if _, err := os.Stat(host); err == nil {
					configFile = candidate
					break
				}
			}
		}
	}
	if configFile != "" {
		host := mountedFrom(volumes, base, configFile)
		switch {
		case host == "":
			cv.warn("traefik: its configuration %s is not mounted from the project; set gateway.static by hand", configFile)
		case strings.HasSuffix(strings.ToLower(host), ".toml"):
			cv.warn("traefik: %s is TOML; rihtim reads YAML: convert it, then set gateway.static_file", configFile)
		default:
			out = append(out, kv{"static_file", cv.pathFor(host, true)})
			if data, err := os.ReadFile(host); err == nil {
				var m map[string]any
				if yaml.Unmarshal(data, &m) == nil {
					for k, v := range static {
						m[k] = v
					}
					cv.noteEntryPoints(m)
					fileStatic = m
				}
			}
		}
	}
	if cv.webEntryPoints == nil {
		cv.noteEntryPoints(static)
	}

	// Ports: its :80 is the gateway's port, its dashboard's the dashboard port, the rest kept.
	gatewayPort := "80"
	dashboard := 0
	insecure := false
	for _, m := range []map[string]any{fileStatic, static} {
		for k, v := range m {
			if api, ok := v.(map[string]any); ok && strings.EqualFold(k, "api") {
				for ak, av := range api {
					if strings.EqualFold(ak, "insecure") && av == true {
						insecure = true
					}
				}
			}
		}
	}
	var ports []any
	if list, ok := raw["ports"].([]any); ok {
		for _, p := range list {
			s := scalar(p)
			if _, isMap := p.(map[string]any); !isMap {
				host, target := splitPort(s)
				switch {
				case target == "80" && host != "":
					gatewayPort = host
					continue
				case target == "8080" && insecure && host != "":
					dashboard, _ = strconv.Atoi(host)
					continue
				}
			}
			ports = append(ports, p)
		}
	}
	out = append(out, kv{"port", plain(fmt.Sprintf("${GATEWAY_PORT:-%s}", gatewayPort))})
	// rihtim reaches Traefik's API there (the Traefik tab) whatever api.insecure says.
	if dashboard == 0 {
		dashboard = cv.freePort(8099)
	}
	out = append(out, kv{"dashboard_port", dashboard})
	if len(static) > 0 {
		out = append(out, kv{"static", static})
	}

	compose := map[string]any{}
	if len(ports) > 0 {
		compose["ports"] = ports
	}
	var vols []any
	for _, v := range volumes {
		if s, ok := v.(string); ok {
			if _, dst, _ := splitVolume(s); dst == "/var/run/docker.sock" {
				continue
			}
		}
		vols = append(vols, v)
	}
	if len(vols) > 0 {
		holder := map[string]any{"volumes": vols}
		cv.rewriteVolumes(base, holder)
		compose["volumes"] = holder["volumes"]
	}
	if len(keptEnv) > 0 {
		m := map[string]any{}
		for _, e := range keptEnv {
			m[e.k] = e.v
		}
		compose["environment"] = m
	}
	for _, key := range []string{"labels", "networks", "restart", "logging", "healthcheck", "container_name"} {
		if v, ok := raw[key]; ok {
			compose[key] = v
		}
	}
	if len(compose) > 0 {
		out = append(out, kv{"compose", compose})
	}
	return out
}

// noteEntryPoints finds the entry points on :80, which a router must be on to become a route.
func (cv *converter) noteEntryPoints(static map[string]any) {
	cv.webEntryPoints = map[string]bool{}
	for k, v := range static {
		if !strings.EqualFold(k, "entrypoints") {
			continue
		}
		eps, _ := v.(map[string]any)
		for name, ep := range eps {
			m, _ := ep.(map[string]any)
			for ak, av := range m {
				if strings.EqualFold(ak, "address") {
					addr := strings.SplitN(scalar(av), "/", 2)[0]
					if strings.HasSuffix(addr, ":80") {
						cv.webEntryPoints[name] = true
					}
				}
			}
		}
	}
	if len(cv.webEntryPoints) == 0 {
		// rihtim adds web on :80.
		cv.webEntryPoints["web"] = true
	}
}

func commandOf(v any) []string {
	switch t := v.(type) {
	case string:
		return strings.Fields(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, scalar(x))
		}
		return out
	}
	return nil
}

func typed(s string) any {
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	}
	return s
}

// setPath sets m[a][b][c] = v; Traefik's flags are lower case, its file keys in any case.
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

// mountedFrom is the host path a container path is mounted from, "" if none.
func mountedFrom(volumes []any, base, target string) string {
	best, bestLen := "", -1
	for _, v := range volumes {
		var src, dst string
		switch t := v.(type) {
		case string:
			src, dst, _ = splitVolume(t)
		case map[string]any:
			src, _ = t["source"].(string)
			dst, _ = t["target"].(string)
		}
		if src == "" || !isPath(src) || dst == "" {
			continue
		}
		dst = strings.TrimSuffix(dst, "/")
		if target == dst || strings.HasPrefix(target, dst+"/") {
			if len(dst) > bestLen {
				rest := strings.TrimPrefix(target, dst)
				best = filepath.Join(resolve(base, src), filepath.FromSlash(path.Clean("/"+rest)))
				bestLen = len(dst)
			}
		}
	}
	return best
}

// splitPort is a compose port's host and container sides ("8080:80" → 8080, 80).
func splitPort(s string) (host, target string) {
	parts := strings.Split(strings.SplitN(s, "/", 2)[0], ":")
	target = parts[len(parts)-1]
	if len(parts) >= 2 {
		host = parts[len(parts)-2]
	}
	return host, target
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
