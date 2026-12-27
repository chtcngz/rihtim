package plugins

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
)

// Cluster is a Kafka (or a Redis) that a workspace runs, as its compose project describes it: what a container
// on Network reaches it at.
type Cluster struct {
	// Services are the brokers' compose services.
	Services []string `json:"services"`
	// Bootstrap is host:port[,host:port…] on the brokers' container listener (kafka:29092), never
	// the one advertised to the machine (localhost:19092): a container would be sent to itself.
	Bootstrap string `json:"bootstrap"`
	// Network is the Docker network's name (sample-stack_backend), joined to reach the brokers.
	Network string `json:"network"`
	// Protocol is the listener's security protocol: PLAINTEXT, SSL, SASL_PLAINTEXT, SASL_SSL.
	Protocol string `json:"protocol"`
	// Password is a Redis server's (--requirepass, REDIS_PASSWORD).
	Password string `json:"password,omitempty"`
	// Homebound are the brokers that send who comes to them to localhost: one in a container is then
	// sent to itself.
	Homebound []string `json:"homebound,omitempty"`
}

// Images of Kafka brokers, by the last part of their repository, without the tag.
var kafkaImages = map[string]bool{
	"kafka":        true, // apache/kafka, bitnami/kafka, wurstmeister/kafka
	"kafka-native": true,
	"cp-kafka":     true, // confluentinc
	"cp-server":    true,
	"redpanda":     true, // redpandadata/redpanda, vectorized/redpanda
}

func imageName(image string) string {
	image = strings.ToLower(image)
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndex(image, "/"); i >= 0 {
		image = image[i+1:]
	}
	if i := strings.Index(image, ":"); i >= 0 {
		image = image[:i]
	}
	return image
}

// env reads a broker setting under the names the images give it: KAFKA_X (apache, confluent),
// KAFKA_CFG_X (bitnami).
func env(s *config.Service, name string) string {
	for _, k := range []string{"KAFKA_" + name, "KAFKA_CFG_" + name} {
		if v, ok := s.Env.Get(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isKafka(s *config.Service) bool {
	return kafkaImages[imageName(s.Image)] || env(s, "ADVERTISED_LISTENERS") != ""
}

type listener struct {
	name, host, port string
}

// listeners parses NAME://host:port,… (a protocol stands as the name where there is no map).
func listeners(v string) []listener {
	var out []listener
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		name, addr, ok := strings.Cut(part, "://")
		if !ok {
			continue
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			continue
		}
		out = append(out, listener{name: strings.ToUpper(name), host: host, port: port})
	}
	return out
}

func protocolMap(v string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(v, ",") {
		name, proto, ok := strings.Cut(strings.TrimSpace(part), ":")
		if ok {
			out[strings.ToUpper(name)] = strings.ToUpper(proto)
		}
	}
	return out
}

// machineHost: an address that means the machine, or every address, not a container's name.
func machineHost(h string) bool {
	switch strings.ToLower(h) {
	case "", "localhost", "127.0.0.1", "0.0.0.0", "::", "::1", "host.docker.internal", "host-gateway":
		return true
	}
	return false
}

var redpandaAddr = regexp.MustCompile(`--advertise-kafka-addr[= ]([^\s"']+)`)

// containerListener is the address other containers reach the broker at, and its protocol.
func containerListener(s *config.Service) (addr, proto string) {
	adv := env(s, "ADVERTISED_LISTENERS")
	if adv == "" && imageName(s.Image) == "redpanda" {
		if m := redpandaAddr.FindStringSubmatch(commandLine(s)); m != nil {
			adv = m[1]
		}
	}
	protos := protocolMap(env(s, "LISTENER_SECURITY_PROTOCOL_MAP"))
	controllers := map[string]bool{}
	for _, n := range strings.Split(env(s, "CONTROLLER_LISTENER_NAMES"), ",") {
		controllers[strings.ToUpper(strings.TrimSpace(n))] = true
	}
	inter := strings.ToUpper(env(s, "INTER_BROKER_LISTENER_NAME"))
	var best *listener
	for _, l := range listeners(adv) {
		if controllers[l.name] || machineHost(l.host) {
			continue
		}
		l := l
		if best == nil || l.name == inter {
			best = &l
		}
	}
	if best == nil {
		if adv != "" || !kafkaImages[imageName(s.Image)] {
			return "", ""
		}
		// No advertised listeners: the image's own default, on the service's name.
		return net.JoinHostPort(s.Name, "9092"), "PLAINTEXT"
	}
	proto = protos[best.name]
	if proto == "" {
		switch best.name {
		case "PLAINTEXT", "SSL", "SASL_PLAINTEXT", "SASL_SSL":
			proto = best.name
		default:
			proto = "PLAINTEXT"
		}
	}
	return net.JoinHostPort(best.host, best.port), proto
}

// homebound tells whether every address the broker gives its clients is this machine's. apache/kafka
// says localhost:9092 where nothing is set.
func homebound(s *config.Service) bool {
	adv := env(s, "ADVERTISED_LISTENERS")
	if adv == "" && imageName(s.Image) == "redpanda" {
		if m := redpandaAddr.FindStringSubmatch(commandLine(s)); m != nil {
			adv = m[1]
			if !strings.Contains(adv, "://") {
				adv = "PLAINTEXT://" + adv
			}
		}
	}
	if adv == "" {
		return strings.Contains(s.Image, "apache/kafka") && env(s, "LISTENERS") == ""
	}
	all := listeners(adv)
	return len(all) > 0 && !slices.ContainsFunc(all, func(l listener) bool { return !machineHost(l.host) })
}

func commandLine(s *config.Service) string {
	var parts []string
	for _, k := range []string{"entrypoint", "command"} {
		switch v := s.Compose[k].(type) {
		case string:
			parts = append(parts, v)
		case []any:
			for _, x := range v {
				parts = append(parts, fmt.Sprint(x))
			}
		}
	}
	return strings.Join(parts, " ")
}

// serviceNetworks are the Docker names of the networks a service is on, in key order.
func serviceNetworks(c *config.Config, s *config.Service) []string {
	var keys []string
	switch v := s.Compose["networks"].(type) {
	case map[string]any:
		for k := range v {
			keys = append(keys, k)
		}
	case []any:
		for _, k := range v {
			keys = append(keys, fmt.Sprint(k))
		}
	}
	if mode, _ := s.Compose["network_mode"].(string); mode != "" && len(keys) == 0 {
		return nil
	}
	if len(keys) == 0 {
		keys = []string{"default"}
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, NetworkName(c, k))
	}
	return out
}

// NetworkName is the Docker name of a compose network key: its name: when it has one, else
// <project>_<key>.
func NetworkName(c *config.Config, key string) string {
	if n, ok := c.Networks[key].(map[string]any); ok {
		if name, _ := n["name"].(string); name != "" {
			return name
		}
	}
	return c.Project + "_" + key
}

// ProjectNetworks are the Docker names of every network the workspace's compose project declares.
func ProjectNetworks(c *config.Config) []string {
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, s := range c.Services {
		for _, n := range serviceNetworks(c, s) {
			add(n)
		}
	}
	keys := make([]string, 0, len(c.Networks))
	for k := range c.Networks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(NetworkName(c, k))
	}
	return out
}

// DiscoverKafka finds the workspace's Kafka clusters: its brokers (by image, or by advertised
// listeners), each reached on its container listener over its first network. Brokers sharing a
// network make one cluster. When a broker's listeners say nothing usable, another service's
// *KAFKA_BOOTSTRAP_SERVERS* naming it stands in.
func DiscoverKafka(c *config.Config) []Cluster {
	if c == nil {
		return nil
	}
	hints := bootstrapHints(c)
	byNet := map[string]*Cluster{}
	var order []string
	for _, s := range c.Services {
		if !s.IsEnabled() || !isKafka(s) {
			continue
		}
		addr, proto := containerListener(s)
		if addr == "" {
			addr = hints[s.Name]
			proto = "PLAINTEXT"
		}
		if addr == "" {
			continue
		}
		nets := serviceNetworks(c, s)
		if len(nets) == 0 {
			continue
		}
		cl := byNet[nets[0]]
		if cl == nil {
			cl = &Cluster{Network: nets[0], Protocol: proto}
			byNet[nets[0]] = cl
			order = append(order, nets[0])
		}
		cl.Services = append(cl.Services, s.Name)
		if homebound(s) {
			cl.Homebound = append(cl.Homebound, s.Name)
		}
		if cl.Bootstrap == "" {
			cl.Bootstrap = addr
		} else {
			cl.Bootstrap += "," + addr
		}
	}
	out := make([]Cluster, 0, len(order))
	for _, n := range order {
		out = append(out, *byNet[n])
	}
	return out
}

// bootstrapHints: service name -> host:port that other services' bootstrap settings give it.
func bootstrapHints(c *config.Config) map[string]string {
	out := map[string]string{}
	for _, s := range c.Services {
		for _, p := range s.Env {
			if !strings.Contains(strings.ToUpper(p.Key), "BOOTSTRAP_SERVERS") {
				continue
			}
			for _, addr := range strings.Split(p.Value, ",") {
				addr = strings.TrimSpace(addr)
				if i := strings.Index(addr, "://"); i >= 0 {
					addr = addr[i+3:]
				}
				host, _, err := net.SplitHostPort(addr)
				if err != nil || machineHost(host) {
					continue
				}
				if _, seen := out[host]; !seen {
					out[host] = addr
				}
			}
		}
	}
	return out
}
