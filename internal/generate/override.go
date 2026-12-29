package generate

import (
	"bytes"
	"fmt"
	"maps"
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

// A compose workspace runs as docker compose -f <the project's files> -f override.yaml: the override
// holds only what rihtim adds or the developer chose, so the project's own files are what docker
// compose reads, as it reads them without rihtim:
//
//   - a service kept out of the stack (turned off, or its profile off) goes into the profile
//     rihtim-off, which is never activated; one in the stack is taken out of its profiles;
//   - the gateway: the project's Traefik service with rihtim's static configuration (its command),
//     the routes' volume and the gateway's port; or rihtim's own gateway service;
//   - the switch;
//   - a dependency on a service that is off is dropped; the labels of a router rihtim's route
//     stands in for are taken off; host.docker.internal resolves; the developer's environment
//     changes, a variant's images, a branch to build.
//
// Values taken from compose's model are written with $ doubled: compose expands the override too.

// tagged is a YAML value with a tag: !override replaces what the project's files give, !reset
// empties it.
type tagged struct {
	tag string
	v   any
}

func (t tagged) MarshalYAML() (any, error) {
	var n yaml.Node
	if err := n.Encode(t.v); err != nil {
		return nil, err
	}
	n.Tag = t.tag
	return &n, nil
}

func override(v any) tagged { return tagged{"!override", escapeDollars(v)} }

// Override renders the override file of a compose workspace.
func Override(c *config.Config, st state.State, gatewayHash, switchHash string) (string, []string, error) {
	warnings := SharedRouteWarnings(c, st)
	enabled := map[string]bool{}
	for _, s := range c.Services {
		enabled[s.Name] = Enabled(s, st)
	}
	off := func() map[string]any { return map[string]any{"profiles": override([]string{config.OffProfile})} }

	services := map[string]any{}
	var switched []string
	carried, conflicts := CarriedRouters(c, st)
	warnings = append(warnings, conflicts...)
	for _, s := range c.Services {
		if !enabled[s.Name] {
			services[s.Name] = off()
			continue
		}
		o := map[string]any{}
		if len(s.Profiles) > 0 {
			o["profiles"] = tagged{"!reset", []string{}}
		}
		if hosts := overrideHosts(s.Compose["extra_hosts"]); hosts != nil {
			o["extra_hosts"] = hosts
		}
		if ports := hostAccessPorts(c, s.Name); len(ports) > 0 {
			// Compose adds them to the project's own.
			o["ports"] = ports
		}
		if env := environment(c, st, s.Name); len(env) > 0 {
			o["environment"] = escapeDollars(stringMap(env))
		}
		if add := actuator(c, st, s); add != nil {
			env := stringMap(environment(c, st, s.Name))
			for k, v := range add.Env {
				env[k] = v
			}
			if len(env) > 0 {
				o["environment"] = escapeDollars(env)
			}
			o["volumes"] = escapeDollars([]any{actuatorMount(c, s)})
			o["entrypoint"], o["command"] = escapeDollars(add.Command[:1]), escapeDollars(add.Command[1:])
		}
		if deps, dropped, changed := dependencies(c, s, enabled, st.Away); changed {
			o["depends_on"] = override(deps)
			if len(dropped) > 0 {
				warnings = append(warnings, i18n.F("%s: depends on %s, which is off; started without it", s.Name, strings.Join(dropped, ", ")))
			}
		}
		drop := s.RouteLabels
		if carried[s.Name] {
			drop = s.Routers.Drop
		}
		if len(drop) > 0 {
			labels := map[string]any{}
			for k, v := range mapOf(s.Compose["labels"]) {
				labels[k] = v
			}
			for _, k := range drop {
				delete(labels, k)
			}
			o["labels"] = override(labels)
		}
		if s.BaseImage != "" && s.Image != s.BaseImage {
			o["image"] = escapeDollars(s.Image)
		}
		if b := s.Build; b != nil && b.Repo != "" {
			o["build"] = overrideBuild(c, s)
		}
		if len(o) > 0 {
			services[s.Name] = o
		}
		if s.Switch {
			switched = append(switched, fmt.Sprintf("%s=%d", s.Name, s.LocalPort))
		}
	}
	for _, t := range c.Templates {
		services[t] = off()
	}

	files := FilesOf(c.HomeDir())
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
	gateway := c.GatewayName()
	switch c.Gateway.Kind {
	case config.Caddy:
		services[gateway] = map[string]any{
			"image":       c.Gateway.Image,
			"restart":     "unless-stopped",
			"ports":       []string{fmt.Sprintf("%d:80", c.Gateway.Port)},
			"extra_hosts": withHostGateway(nil),
			"volumes":     []any{bind(filepath.Dir(files.Caddyfile), "/etc/caddy")},
			"labels":      map[string]string{"dev.config": gatewayHash},
		}
	case config.Traefik:
		plan, err := PlanTraefik(c)
		if err != nil {
			return "", nil, err
		}
		warnings = append(warnings, plan.Warnings...)
		plan.studioServices(c, services)
		if c.Gateway.Service != "" {
			services[gateway] = traefikOverride(c, plan, gatewayHash)
		} else {
			services[gateway] = traefikService(c, plan, gatewayHash)
		}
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
			if isFile(plan.UserDynamic) {
				target += "/" + filepath.Base(plan.UserDynamic)
			}
			switchVolumes = append(switchVolumes, bind(plan.UserDynamic, target))
			switchEnv["GATEWAY_USER_DYNAMIC"] = switchUserDynamic
		}
	}
	labels := map[string]string{"dev.config": switchHash}
	if c.Gateway.Kind == config.Traefik {
		var list []string
		for _, s := range c.Services {
			if carried[s.Name] {
				list = append(list, fmt.Sprintf("%s,http://%s:%d,%d", s.Name, s.Name, s.Port, s.LocalPort))
				for k, v := range s.Routers.Labels {
					labels[k] = v
				}
			}
		}
		if len(list) > 0 {
			switchEnv["GATEWAY_SERVICES"] = strings.Join(list, " ")
			labels["traefik.enable"] = "true"
			// Traefik passes over a container without a service of a known port; nothing leads to it.
			labels["traefik.http.services.rihtim-switch.loadbalancer.server.port"] = "1"
		}
	}
	services[c.SwitchName()] = map[string]any{
		"image":       c.Switch.Image,
		"restart":     "unless-stopped",
		"entrypoint":  []string{"sh", "/switch/switch.sh"},
		"extra_hosts": withHostGateway(nil),
		"volumes":     escapeDollars(switchVolumes),
		"environment": escapeDollars(switchEnv),
		"labels":      escapeDollars(labels),
	}
	// The gateway and the switch reach every service: they join each network of the project.
	if len(c.Networks) > 0 {
		networks := []string{"default"}
		for name := range c.Networks {
			if name != "default" {
				networks = append(networks, name)
			}
		}
		sort.Strings(networks[1:])
		for _, name := range []string{gateway, c.SwitchName(), StudioAgent, StudioTrace} {
			if (name == StudioAgent || name == StudioTrace) && c.Service(name) != nil {
				continue
			}
			if svc, ok := services[name].(map[string]any); ok {
				svc["networks"] = networks
			}
		}
	}

	doc := map[string]any{"services": services}
	if len(volumes) > 0 {
		doc["volumes"] = volumes
	}
	var buf bytes.Buffer
	buf.WriteString("# Written by rihtim over the project's compose files (rihtim.yaml, .rihtim/state.json): edit those,\n# not this. docker compose -f <the project's files> -f this.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", nil, err
	}
	return buf.String(), warnings, enc.Close()
}

// overrideBuild builds a service from its checkout: the ref prepared under .rihtim/src, or the
// checkout's working tree; labelled with what it was built from.
func overrideBuild(c *config.Config, s *config.Service) map[string]any {
	b := s.Build
	contextDir := filepath.Join(c.Abs(c.Repos[b.Repo].Dir), filepath.FromSlash(b.Context))
	ref, revision := "working tree", "unknown"
	if info, ok := source.ReadInfo(c.HomeDir(), s.Name); ok {
		contextDir, ref, revision = info.Context, info.Ref, info.Revision
	}
	return map[string]any{
		"context": escapeDollars(contextDir),
		"labels":  escapeDollars(map[string]string{LabelRef: ref, LabelRevision: revision}),
	}
}

// traefikOverride makes the project's Traefik service the gateway: rihtim's static configuration
// as its one source, the routes' volume, the docker socket, the gateway's and the dashboard's ports
// in place of its :80 and dashboard ones; its other ports, mounts, networks and labels stay.
func traefikOverride(c *config.Config, plan TraefikPlan, staticHash string) map[string]any {
	files := FilesOf(c.HomeDir())
	ports := []any{fmt.Sprintf("%d:80", c.Gateway.Port)}
	if c.Gateway.DashboardPort > 0 {
		ports = append(ports, fmt.Sprintf("127.0.0.1:%d:%s", c.Gateway.DashboardPort, apiPort))
	}
	if list, ok := c.Gateway.Compose["ports"].([]any); ok {
		ports = append(ports, list...)
	}
	o := map[string]any{
		"image":   escapeDollars(c.Gateway.Image),
		"command": override([]string{"--configFile=" + traefikStaticDir + "/traefik.yml"}),
		"ports":   override(ports),
		"volumes": []any{
			bind(filepath.Dir(files.Traefik), traefikStaticDir),
			map[string]any{"type": "volume", "source": RoutesVolume, "target": traefikRoutesDir, "read_only": true},
			map[string]any{"type": "bind", "source": DockerSocket, "target": "/var/run/docker.sock", "read_only": true},
		},
		// Traefik reads its static configuration once: a new one recreates the container.
		"labels":     map[string]string{"dev.config": staticHash},
		"entrypoint": tagged{"!reset", nil},
		// Its static configuration is rihtim's file now, not TRAEFIK_* variables.
		"environment": override(mapOf(c.Gateway.Compose["environment"])),
		"profiles":    tagged{"!reset", []string{}},
	}
	if hosts := overrideHosts(c.Gateway.Compose["extra_hosts"]); hosts != nil {
		o["extra_hosts"] = hosts
	}
	return o
}

// overrideHosts is what goes over the extra_hosts the project gives a service, so that
// host.docker.internal leads to the developer's machine; nil: they stay as they are.
func overrideHosts(project any) any {
	if !NamesHost() {
		if hasExtraHost(project, hostName) {
			return nil
		}
		return []string{hostGateway} // compose adds it to the project's own
	}
	rest, found := []any{}, false
	keep := func(item any) {
		if isHostGateway(item) {
			found = true
		} else {
			rest = append(rest, item)
		}
	}
	switch t := project.(type) {
	case []any:
		for _, item := range t {
			keep(item)
		}
	case map[string]any:
		for _, host := range slices.Sorted(maps.Keys(t)) {
			ips, ok := t[host].([]any)
			if !ok {
				ips = []any{t[host]}
			}
			for _, ip := range ips {
				keep(fmt.Sprintf("%s=%v", host, ip))
			}
		}
	}
	if !found {
		return nil
	}
	return override(rest)
}

func hasExtraHost(v any, host string) bool {
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok {
				name, _, _ := strings.Cut(strings.ReplaceAll(s, "=", ":"), ":")
				if name == host {
					return true
				}
			}
		}
	case map[string]any:
		_, ok := t[host]
		return ok
	}
	return false
}

// environment is what the override sets of a service's: what the developer changed, and a broker's
// listener for their machine, unless they changed its listeners themselves.
func environment(c *config.Config, st state.State, service string) map[string]string {
	changed, added := st.Env[service], c.HostListeners[service]
	for _, p := range added {
		if _, ok := changed[p.Key]; ok {
			return changed
		}
	}
	if len(added) == 0 {
		return changed
	}
	out := map[string]string{}
	for k, v := range changed {
		out[k] = v
	}
	for _, p := range added {
		out[p.Key] = p.Value
	}
	return out
}

func stringMap(m map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// hostAccessPorts: a service's ports published on 127.0.0.1 for the services run on the
// developer's machine (config.HostAccess).
func hostAccessPorts(c *config.Config, service string) []string {
	var out []string
	for _, a := range c.HostAccessOf(service) {
		out = append(out, fmt.Sprintf("127.0.0.1:%d:%d", a.HostPort, a.Port))
	}
	return out
}
