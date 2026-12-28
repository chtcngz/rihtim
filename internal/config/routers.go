package config

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Routers are a service's own Traefik routers when they are more than a plain path prefix (a Host
// rule, several routers, a middleware of its own labels), for a service that has a port on the
// developer's machine. Its container's labels go with the container, which the switch stops; so the
// switch's container carries them instead, as they are but for the service they lead to: one of
// rihtim's, which the switch points at the container or at the developer's machine.
type Routers struct {
	// For the switch's container.
	Labels map[string]string
	// The container's labels they stand in for.
	Drop []string
	// Shown as the service's route: firma.com, firma.com/api, or the rule itself.
	Route string
	// Of the router shown: its host ("" for any) and path prefix, its entry points and TLS.
	Host, Path  string
	EntryPoints []string
	TLS         bool
	// The service's port in its container.
	Port int
}

// GatewayService is the name of a service among those the switch writes for Traefik.
func GatewayService(name string) string { return "rihtim-" + name }

var (
	hostRule   = regexp.MustCompile("(?:^|[^!A-Za-z])Host\\(\\s*[`\"]([^`\"]+)[`\"]")
	prefixRule = regexp.MustCompile("(?:^|[^!A-Za-z])PathPrefix\\(\\s*[`\"](/[^`\"]*)[`\"]")
	// A label a constraint of the docker provider asks for.
	constraintLabel = regexp.MustCompile("Label(?:Regexp?)?\\(\\s*[`\"]([^`\"]+)[`\"]")
)

// routersFromLabels reads them; nil, with a word on why, for labels that must stay on the container.
func routersFromLabels(name string, svc map[string]any, constraints string) (*Routers, string) {
	const http = "traefik.http."
	labels := map[string]string{}
	// router → its settings, by lower-case key.
	routers := map[string]map[string]string{}
	services := map[string]int{}
	out := &Routers{Labels: map[string]string{}}
	rest := false
	for k, v := range mapOf(svc["labels"]) {
		low := strings.ToLower(k)
		if !strings.HasPrefix(low, "traefik.") {
			continue
		}
		labels[k] = str(v)
		if !strings.HasPrefix(low, http) {
			rest = rest || low != "traefik.enable"
			continue
		}
		out.Drop = append(out.Drop, k)
		parts := strings.SplitN(k[len(http):], ".", 3)
		if len(parts) < 3 {
			continue
		}
		key := strings.ToLower(parts[2])
		switch strings.ToLower(parts[0]) {
		case "routers":
			if routers[parts[1]] == nil {
				routers[parts[1]] = map[string]string{}
			}
			routers[parts[1]][key] = str(v)
		case "services":
			if _, ok := services[parts[1]]; !ok {
				services[parts[1]] = 0
			}
			switch {
			case key == "loadbalancer.server.port":
				services[parts[1]], _ = strconv.Atoi(str(v))
			case key == "loadbalancer.server.scheme" && str(v) == "http",
				key == "loadbalancer.passhostheader" && str(v) == "true",
				// Of no use with one server.
				strings.HasPrefix(key, "loadbalancer.sticky"), strings.HasPrefix(key, "loadbalancer.healthcheck"):
			default:
				return nil, i18n.F("%s: Traefik's %s is not carried over to your machine: its routers stay the container's labels, and the switch cannot send them to your machine", name, k)
			}
		}
	}
	if len(routers) == 0 {
		return nil, ""
	}
	for _, m := range constraintLabel.FindAllStringSubmatch(constraints, -1) {
		if l := strings.ToLower(m[1]); !strings.HasPrefix(l, "traefik.") && l != "com.docker.compose.project" {
			return nil, i18n.F("%s: Traefik takes only containers with the label %s (providers.docker.constraints): its routers stay the container's labels, and the switch cannot send them to your machine", name, m[1])
		}
	}

	names := make([]string, 0, len(routers))
	for r := range routers {
		names = append(names, r)
	}
	sort.Strings(names)
	// The routers that lead to the service, not to another one or Traefik's own (api@internal).
	target, own := "", []string{}
	for _, r := range names {
		set := routers[r]
		if set["rule"] == "" {
			return nil, i18n.F("%s: the Traefik router %s has no rule: its routers stay the container's labels, and the switch cannot send them to your machine", name, r)
		}
		to := strings.TrimSuffix(set["service"], "@docker")
		if to == "" && len(services) == 1 {
			for s := range services {
				to = s
			}
		}
		if _, mine := services[to]; !mine && to != "" {
			continue
		}
		if len(own) > 0 && to != target {
			return nil, i18n.F("%s: its Traefik routers lead to more than one port: they stay the container's labels, and the switch cannot send them to your machine", name)
		}
		target = to
		own = append(own, r)
	}
	if len(own) == 0 {
		return nil, ""
	}
	if out.Port = services[target]; out.Port == 0 {
		out.Port = singlePort(svc)
	}

	leads := map[string]bool{}
	for _, r := range own {
		leads[r] = true
	}
	for k, v := range labels {
		low := strings.ToLower(k)
		parts := strings.SplitN(k, ".", 5)
		switch {
		case strings.HasPrefix(low, http+"services."), strings.HasPrefix(low, "traefik.docker."),
			strings.HasPrefix(low, "traefik.tcp."), strings.HasPrefix(low, "traefik.udp."):
		case strings.HasPrefix(low, http+"routers.") && len(parts) == 5:
			if leads[parts[3]] && strings.EqualFold(parts[4], "service") {
				continue
			}
			// Another name than the container's: one made before still has its own, until it is made
			// again, and Traefik turns off a router two containers define differently.
			out.Labels[http+"routers."+GatewayService(name)+"-"+parts[3]+"."+parts[4]] = v
		default:
			out.Labels[k] = v
		}
	}
	for _, r := range own {
		out.Labels[http+"routers."+GatewayService(name)+"-"+r+".service"] = GatewayService(name) + "@file"
	}
	if !rest {
		for k := range labels {
			if strings.EqualFold(k, "traefik.enable") {
				out.Drop = append(out.Drop, k)
			}
		}
	}
	sort.Strings(out.Drop)

	// The one shown: with TLS before one that only leads there.
	shown := own[0]
	for _, r := range own {
		if routerTLS(routers[r]) {
			shown = r
			break
		}
	}
	set := routers[shown]
	out.TLS = routerTLS(set)
	for _, ep := range strings.Split(set["entrypoints"], ",") {
		if ep = strings.TrimSpace(ep); ep != "" {
			out.EntryPoints = append(out.EntryPoints, ep)
		}
	}
	if m := hostRule.FindStringSubmatch(set["rule"]); m != nil {
		out.Host = m[1]
	}
	if m := prefixRule.FindStringSubmatch(set["rule"]); m != nil {
		out.Path = strings.TrimSuffix(m[1], "/")
	}
	if out.Route = out.Host + out.Path; out.Route == "" {
		out.Route = set["rule"]
	}
	return out, ""
}

func routerTLS(set map[string]string) bool {
	for k, v := range set {
		if k == "tls" && v == "true" || strings.HasPrefix(k, "tls.") {
			return true
		}
	}
	return false
}

// dockerConstraints is the project's own word on which containers its Traefik takes.
func (c *Config) dockerConstraints() string {
	static := c.gatewayStatic()
	return str(getCI(mapOf(getCI(mapOf(getCI(static, "providers")), "docker")), "constraints"))
}

// HasRouterLabels tells whether the compose files give the service Traefik HTTP routers.
func (s *Service) HasRouterLabels() bool {
	for k := range mapOf(s.Compose["labels"]) {
		if strings.HasPrefix(strings.ToLower(k), "traefik.http.routers.") {
			return true
		}
	}
	return false
}
