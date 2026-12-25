package stack

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
)

// LocalNeed is something the developer has to see to before a service runs on their machine as it
// does in its container: what the environment rihtim makes for it (IDEValues) does not settle.
type LocalNeed struct {
	// port: it has to listen on LocalPort, which is not its container's. host: a service named without its port, which is another one here. closed: a
	// service the machine does not reach (host_port: 0). kafka: a broker that sends its clients on
	// to a name only containers resolve.
	Kind string `json:"kind"`
	// The variable, "" for port.
	Key string `json:"key"`
	// The port, for port.
	Value string `json:"value"`
	// The service it is about and where this machine reaches it; for kafka the address it sends to.
	Service string `json:"service"`
	Address string `json:"address"`
}

// portKeys: the variables programs take the port they listen on from.
var portKeys = []string{"SERVER_PORT", "PORT", "HTTP_PORT", "APP_PORT", "SERVICE_PORT", "QUARKUS_HTTP_PORT", "ASPNETCORE_HTTP_PORTS"}

// portKey is the variable that gives the service its container port, "" if none is known to.
func portKey(svc *config.Service, docker config.Pairs) string {
	for _, k := range portKeys {
		if v, _ := docker.Get(k); svc.Port > 0 && v == strconv.Itoa(svc.Port) {
			return k
		}
	}
	return ""
}

// machineValues are the variables of docker, a service's environment in its container, that differ
// on the developer's machine, as far as rihtim knows: the stack's other services on localhost, the
// files mounted into the container where they are here, and the port it listens on.
func machineValues(c *config.Config, svc *config.Service, docker config.Pairs) map[string]string {
	out := c.HostValues(svc, docker)
	for _, p := range docker {
		value := p.Value
		if v, ok := out[p.Key]; ok {
			value = v
		}
		if v := hostPathValue(c, svc, value); v != value {
			out[p.Key] = v
		}
	}
	if k := portKey(svc, docker); k != "" && svc.LocalPort > 0 && svc.LocalPort != svc.Port {
		out[k] = strconv.Itoa(svc.LocalPort)
	}
	return out
}

// localNeeds are a service's: docker is its container's environment, own the variables its entry in
// rihtim.yaml gives a value here (host_env), which are settled. port is the one it listens on here.
func localNeeds(c *config.Config, svc *config.Service, docker, own config.Pairs, port int) []LocalNeed {
	needs := []LocalNeed{}
	settled := func(key string) bool { _, ok := own.Get(key); return ok }
	if port > 0 && svc.Port > 0 && port != svc.Port && portKey(svc, docker) == "" && !slices.ContainsFunc(portKeys, settled) {
		needs = append(needs, LocalNeed{Kind: "port", Value: strconv.Itoa(port)})
	}
	for _, r := range c.HostEnvRefs(svc, docker) {
		if settled(r.Key) {
			continue
		}
		n := c.HostAddress(r.Service, r.Port)
		need := LocalNeed{Key: r.Key, Service: r.Service, Address: fmt.Sprintf("localhost:%d", n)}
		switch {
		case c.KafkaNames[fmt.Sprintf("%s:%d", r.Service, r.Port)] != "":
			need.Kind, need.Address = "kafka", c.KafkaNames[fmt.Sprintf("%s:%d", r.Service, r.Port)]
		case n == 0:
			need.Kind, need.Address = "closed", ""
		case r.SamePort && n != r.Port:
			need.Kind = "host"
		default:
			continue
		}
		if !slices.Contains(needs, need) {
			needs = append(needs, need)
		}
	}
	return needs
}

// hostPathValue is value with the paths of files mounted into the container as they are on this
// machine: /config/app.yml as C:/shop/config/app.yml.
func hostPathValue(c *config.Config, svc *config.Service, value string) string {
	list, _ := svc.Compose["volumes"].([]any)
	type mount struct{ source, target string }
	var mounts []mount
	for _, v := range list {
		m, _ := v.(map[string]any)
		source, _ := m["source"].(string)
		target, _ := m["target"].(string)
		if m["type"] != "bind" || source == "" || len(target) < 2 {
			continue
		}
		mounts = append(mounts, mount{strings.TrimRight(filepath.ToSlash(c.Abs(source)), "/"), strings.TrimRight(target, "/")})
	}
	// The innermost mount has a path.
	slices.SortStableFunc(mounts, func(a, b mount) int { return len(b.target) - len(a.target) })
	named := func(b byte) bool {
		return b == '-' || b == '_' || b == '.' || b == '/' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	var out strings.Builder
next:
	for i := 0; i < len(value); {
		// file:///config/app.yml: the path starts at the last slash.
		if value[i] == '/' && (i == 0 || !named(value[i-1]) || strings.HasSuffix(value[:i], "://")) {
			for _, m := range mounts {
				end := i + len(m.target)
				if strings.HasPrefix(value[i:], m.target) && (end == len(value) || value[end] == '/' || !named(value[end])) {
					if strings.HasSuffix(value[:i], "://") && !strings.HasPrefix(m.source, "/") {
						out.WriteByte('/')
					}
					out.WriteString(m.source)
					i = end
					continue next
				}
			}
		}
		out.WriteByte(value[i])
		i++
	}
	return out.String()
}
