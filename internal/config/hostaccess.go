package config

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A service run on the developer's machine calls the stack's services by the names compose gives
// them (configuration-service:8888, postgres://db/app, DB_HOST=db): names only containers resolve,
// on ports the stack may not publish. Rihtim publishes those ports on 127.0.0.1 (HostAccess), and
// the Switch tab offers the environment with localhost and those ports in their place.

// HostAccess is a port of a service's container published on 127.0.0.1 for the developer's
// machine, where a service run there reaches it.
type HostAccess struct {
	Service  string `json:"service"`
	Port     int    `json:"port"`     // in the container
	HostPort int    `json:"hostPort"` // on 127.0.0.1
	// Found in the environment of a service that can run on the developer's machine; else
	// rihtim.yaml's host_port.
	Auto bool `json:"auto"`
}

// EnvRef is a reference to a service of the stack in a variable's value.
type EnvRef struct {
	Key     string
	Service string
	Port    int
	// The host (and port) in the value: Value[Start:End].
	Start, End int
	// The port is written after the name; else it is the scheme's or PortKey's.
	Explicit bool
	// The variable holding the port, when Key holds only the host: DB_HOST=db, DB_PORT=5432.
	PortKey string
	// Key holds only the host and no variable the port: the service is reached on the same port.
	SamePort bool
}

// schemePorts: the port of a URL that names none.
var schemePorts = map[string]int{
	"http": 80, "ws": 80, "https": 443, "wss": 443,
	"postgres": 5432, "postgresql": 5432, "jdbc:postgresql": 5432,
	"mysql": 3306, "mariadb": 3306, "jdbc:mysql": 3306, "jdbc:mariadb": 3306,
	"redis": 6379, "rediss": 6379, "mongodb": 27017,
	"amqp": 5672, "amqps": 5671, "nats": 4222, "jdbc:sqlserver": 1433, "sqlserver": 1433,
}

var hostKeyRe = regexp.MustCompile(`(?i)^(.*?)(HOST|HOSTNAME|SERVER|ADDR|ADDRESS)$`)

// hostNameChar: what a host name is made of; a name is a service's only between other characters.
func hostNameChar(b byte) bool {
	return b == '-' || b == '_' || b == '.' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// EnvRefs finds the references to the stack's services in env: names maps each name a container
// is reached by (the service's, its container_name, its network aliases) to the service; ports
// gives the ports a service is known to listen on (none: not known).
func EnvRefs(env Pairs, names map[string]string, ports func(service string) []int) []EnvRef {
	values := map[string]string{}
	for _, p := range env {
		values[strings.ToUpper(p.Key)] = p.Value
	}
	knows := func(service string, port int) bool {
		list := ports(service)
		if len(list) == 0 {
			return true
		}
		for _, p := range list {
			if p == port {
				return true
			}
		}
		return false
	}
	single := func(service string) int {
		if list := ports(service); len(list) == 1 {
			return list[0]
		}
		return 0
	}
	var out []EnvRef
	for _, p := range env {
		v := p.Value
		// The whole value a name: KEY_HOST=db, its port in KEY_PORT or the one the service has.
		if service, ok := names[strings.TrimSpace(v)]; ok {
			m := hostKeyRe.FindStringSubmatch(p.Key)
			if m == nil {
				continue
			}
			ref := EnvRef{Key: p.Key, Service: service, Start: strings.Index(v, strings.TrimSpace(v))}
			ref.End = ref.Start + len(strings.TrimSpace(v))
			for _, k := range []string{m[1] + "PORT", strings.TrimSuffix(m[1], "_") + "PORT"} {
				if n, err := strconv.Atoi(strings.TrimSpace(values[strings.ToUpper(k)])); err == nil && n > 0 {
					ref.Port, ref.PortKey = n, keyOf(env, k)
					break
				}
			}
			if ref.Port == 0 {
				ref.Port, ref.SamePort = single(service), true
			}
			if ref.Port > 0 {
				out = append(out, ref)
			}
			continue
		}
		for i := 0; i < len(v); i++ {
			if i > 0 && hostNameChar(v[i-1]) {
				continue
			}
			j := i
			for j < len(v) && hostNameChar(v[j]) {
				j++
			}
			if j == i {
				continue
			}
			name := v[i:j]
			service, ok := names[name]
			if !ok {
				i = j
				continue
			}
			ref := EnvRef{Key: p.Key, Service: service, Start: i, End: j}
			if j+1 < len(v) && v[j] == ':' && v[j+1] >= '0' && v[j+1] <= '9' {
				k := j + 1
				for k < len(v) && v[k] >= '0' && v[k] <= '9' {
					k++
				}
				// A port, not an image's tag (redis:7.2) or a time: nothing of a name after it.
				if k < len(v) && (hostNameChar(v[k]) || v[k] == ':') {
					i = k
					continue
				}
				n, _ := strconv.Atoi(v[j+1 : k])
				url := strings.HasSuffix(v[:i], "//") || strings.HasSuffix(v[:i], "@")
				if n > 0 && n < 65536 && (knows(service, n) || url) && (n >= 1024 || url || len(ports(service)) > 0) {
					ref.Port, ref.End, ref.Explicit = n, k, true
					out = append(out, ref)
				}
				i = k
				continue
			}
			// A URL's host with no port: the scheme's.
			if scheme := schemeBefore(v[:i]); scheme != "" && (j == len(v) || strings.ContainsRune("/?#,;", rune(v[j]))) {
				if n := schemePorts[strings.ToLower(scheme)]; n > 0 {
					ref.Port = n
					out = append(out, ref)
				}
			}
			i = j
		}
	}
	return out
}

// schemeBefore is the URL scheme before a host (jdbc:postgresql://user@db: jdbc:postgresql).
func schemeBefore(s string) string {
	if at := strings.LastIndex(s, "@"); at >= 0 && at == len(s)-1 {
		s = s[:at]
		if k := strings.LastIndex(s, "//"); k >= 0 && !strings.ContainsAny(s[k+2:], "/?#") {
			s = s[:k+2]
		}
	}
	if !strings.HasSuffix(s, "://") {
		return ""
	}
	s = strings.TrimSuffix(s, "://")
	start := len(s)
	for start > 0 {
		b := s[start-1]
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '+' || b == '-' || b == '.' || b == ':' {
			start--
			continue
		}
		break
	}
	return s[start:]
}

func keyOf(env Pairs, key string) string {
	for _, p := range env {
		if strings.EqualFold(p.Key, key) {
			return p.Key
		}
	}
	return key
}

// HostNames maps each name a service's container is reached by to the service.
func (c *Config) HostNames() map[string]string {
	out := map[string]string{}
	for _, s := range c.Services {
		out[s.Name] = s.Name
	}
	for _, s := range c.Services {
		if n, _ := s.Compose["container_name"].(string); n != "" {
			if _, taken := out[n]; !taken {
				out[n] = s.Name
			}
		}
		for _, net := range mapOf(s.Compose["networks"]) {
			for _, a := range stringList(mapOf(net)["aliases"]) {
				if _, taken := out[a]; !taken {
					out[a] = s.Name
				}
			}
		}
	}
	return out
}

// ContainerPorts are the ports a service is known to listen on in its container: its route's, the
// ones it exposes or publishes.
func (s *Service) ContainerPorts() []int {
	seen := map[int]bool{}
	var out []int
	add := func(n int) {
		if n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	add(s.Port)
	for _, key := range []string{"expose", "ports"} {
		list, _ := s.Compose[key].([]any)
		for _, p := range list {
			_, _, target, _ := PortParts(p)
			n, _ := strconv.Atoi(target)
			add(n)
		}
	}
	sort.Ints(out)
	return out
}

// Published is the host port the stack itself publishes a service's container port on, 0 if none
// the developer's machine reaches by localhost.
func (s *Service) Published(port int) int {
	list, _ := s.Compose["ports"].([]any)
	for _, p := range list {
		ip, pub, target, proto := PortParts(p)
		if target != strconv.Itoa(port) || pub == "" || strings.Contains(pub, "-") || ip == "::1" || (proto != "" && proto != "tcp") {
			continue
		}
		if n, err := strconv.Atoi(pub); err == nil {
			return n
		}
	}
	return 0
}

// RunsOnHost tells whether a service can run on the developer's machine: the gateway tries it
// there, the switch stops its container for it, or it has its own environment there.
func (s *Service) RunsOnHost() bool {
	return s.LocalPort > 0 || s.Switch || len(s.HostEnv) > 0
}

// HostEnvRefs are the references to the stack's services in the environment a service runs with on
// the developer's machine (env, with its own over it).
func (c *Config) HostEnvRefs(s *Service, env Pairs) []EnvRef {
	names := c.HostNames()
	delete(names, s.Name)
	for n, svc := range names {
		if svc == s.Name || svc == c.GatewayName() {
			delete(names, n)
		}
	}
	return EnvRefs(env, names, func(name string) []int {
		if svc := c.Service(name); svc != nil {
			return svc.ContainerPorts()
		}
		return nil
	})
}

// hostAccessFor works out c.HostAccess: the ports the services that can run on the developer's
// machine reach the stack's other services on, which the stack does not publish, and those
// host_port asks for. A port of its own: 20000 and the container's (28888 for 8888), past what the
// stack publishes and the local ports; not the container's, which a database the developer runs
// on the machine may hold.
func (c *Config) hostAccessFor() error { return c.HostAccessIfRun("") }

// HostAccessIfRun works HostAccess out again as if service (if not "") could run on the
// developer's machine: what saving it with a local port would publish.
func (c *Config) HostAccessIfRun(service string) error {
	c.HostAccess = nil
	// service → port → reached on the same port (DB_HOST=db alone)
	wanted := map[string]map[int]bool{}
	want := func(service string, port int, same bool) {
		if wanted[service] == nil {
			wanted[service] = map[int]bool{}
		}
		wanted[service][port] = wanted[service][port] || same
	}
	for _, s := range c.Services {
		if !s.RunsOnHost() && s.Name != service {
			continue
		}
		// The container's environment, which the one on the machine is made from, and that one.
		for _, env := range []Pairs{s.Env, s.HostEnv} {
			for _, r := range c.HostEnvRefs(s, env) {
				want(r.Service, r.Port, r.SamePort)
			}
		}
	}
	taken := map[int]bool{c.Gateway.Port: true}
	if c.Gateway.DashboardPort > 0 {
		taken[c.Gateway.DashboardPort] = true
	}
	for _, s := range c.Services {
		if s.LocalPort > 0 {
			taken[s.LocalPort] = true
		}
		list, _ := s.Compose["ports"].([]any)
		for _, p := range list {
			if _, pub, _, _ := PortParts(p); pub != "" {
				if n, err := strconv.Atoi(pub); err == nil {
					taken[n] = true
				}
			}
		}
	}
	var errs []string
	for _, s := range c.Services {
		if s.HostPort == nil || *s.HostPort == 0 {
			continue
		}
		port := s.Port
		if port == 0 {
			if list := s.ContainerPorts(); len(list) == 1 {
				port = list[0]
			} else if ports := sortedPorts(wanted[s.Name]); len(ports) > 0 {
				port = ports[0]
			}
		}
		n := *s.HostPort
		switch {
		case port == 0:
			errs = append(errs, fmt.Sprintf("services.%s.host_port: which port of its container is not known (set port:)", s.Name))
			continue
		case n < 1 || n > 65535:
			errs = append(errs, fmt.Sprintf("services.%s.host_port: %d is not a port", s.Name, n))
			continue
		case taken[n]:
			errs = append(errs, fmt.Sprintf("services.%s.host_port: %d is taken (published, the gateway's or a local_port)", s.Name, n))
			continue
		}
		taken[n] = true
		c.HostAccess = append(c.HostAccess, HostAccess{Service: s.Name, Port: port, HostPort: n})
		delete(wanted[s.Name], port)
	}
	for _, s := range c.Services {
		if s.HostPort != nil || s.Name == c.GatewayName() {
			continue
		}
		for _, port := range sortedPorts(wanted[s.Name]) {
			if s.Published(port) > 0 {
				continue
			}
			n := autoHostPort(port)
			if wanted[s.Name][port] && !taken[port] {
				n = port
			}
			for taken[n] && n < 65535 {
				n++
			}
			taken[n] = true
			c.HostAccess = append(c.HostAccess, HostAccess{Service: s.Name, Port: port, HostPort: n, Auto: true})
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s:\n  %s", FileName, strings.Join(errs, "\n  "))
	}
	return nil
}

func autoHostPort(port int) int {
	switch {
	case port < 10000:
		return 20000 + port
	case port+10000 <= 65535:
		return port + 10000
	default:
		return 30000 + port%10000
	}
}

func sortedPorts(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

// HostAccessOf is a service's ports published for the developer's machine.
func (c *Config) HostAccessOf(service string) []HostAccess {
	var out []HostAccess
	for _, a := range c.HostAccess {
		if a.Service == service {
			out = append(out, a)
		}
	}
	return out
}

// HostAddress is where the developer's machine reaches a port of a service's container: the port
// the stack publishes it on, else the one rihtim does; 0 if neither.
func (c *Config) HostAddress(service string, port int) int {
	if svc := c.Service(service); svc != nil {
		if n := svc.Published(port); n > 0 {
			return n
		}
	}
	for _, a := range c.HostAccess {
		if a.Service == service && a.Port == port {
			return a.HostPort
		}
	}
	return 0
}

// HostValues is env as a service run on the developer's machine needs it: each reference to a
// service of the stack reached on the machine (HostAddress) with localhost and that port in its
// place. Only the variables that change are in it.
func (c *Config) HostValues(s *Service, env Pairs) map[string]string {
	refs := c.HostEnvRefs(s, env)
	byKey := map[string][]EnvRef{}
	for _, r := range refs {
		byKey[r.Key] = append(byKey[r.Key], r)
	}
	out := map[string]string{}
	for _, p := range env {
		list := byKey[p.Key]
		if len(list) == 0 {
			continue
		}
		v := p.Value
		changed := false
		// From the end: the offsets before stay right.
		for i := len(list) - 1; i >= 0; i-- {
			r := list[i]
			n := c.HostAddress(r.Service, r.Port)
			if n == 0 {
				continue
			}
			host := "localhost"
			switch {
			case r.Explicit:
				host = fmt.Sprintf("localhost:%d", n)
			case r.PortKey != "":
				if n != r.Port {
					out[r.PortKey] = strconv.Itoa(n)
				}
			case r.SamePort:
				if n != r.Port {
					// Only the host can be written: the port is the program's own default.
					continue
				}
			case n != r.Port:
				host = fmt.Sprintf("localhost:%d", n)
			}
			v = v[:r.Start] + host + v[r.End:]
			changed = true
		}
		if changed {
			out[p.Key] = v
		}
	}
	return out
}
