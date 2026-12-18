package explorer

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

// Redpanda Console (redpandadata/console) opens a Kafka, given its brokers in KAFKA_BROKERS.

const (
	consoleImage   = "redpandadata/console:latest"
	consoleArchive = "tools/redpanda-console.tar.gz"
	consolePort    = "8080"
)

type kafkaProvider struct{}

var kafkaImages = map[string]bool{
	"kafka":        true, // apache/kafka, bitnami/kafka, wurstmeister/kafka
	"kafka-native": true,
	"cp-kafka":     true, // confluentinc
	"cp-server":    true,
	"redpanda":     true, // redpandadata/redpanda: its Kafka API
}

func (kafkaProvider) Type() string                { return "kafka" }
func (kafkaProvider) ImageSpec() (string, string) { return consoleImage, consoleArchive }
func (kafkaProvider) InternalPort() string        { return consolePort }
func (kafkaProvider) BasePathEnv(basePath string) []string {
	return []string{"SERVER_BASEPATH=" + basePath}
}

func (kafkaProvider) Detect(t Target) bool {
	if kafkaImages[imageBase(t.Image)] {
		return true
	}
	if kafkaSetting(t, "ADVERTISED_LISTENERS") != "" || kafkaSetting(t, "PROCESS_ROLES") != "" {
		return true
	}
	return exposes(t, 9092)
}

// kafkaSetting reads a broker setting under the names the images give it: KAFKA_X (apache,
// confluent), KAFKA_CFG_X (bitnami).
func kafkaSetting(t Target, name string) string {
	return envOf(t, "KAFKA_"+name, "KAFKA_CFG_"+name)
}

type listener struct{ name, host, port string }

// parseListeners reads NAME://host:port,… (a protocol stands as the name where there is no map).
func parseListeners(v string) []listener {
	var out []listener
	for _, part := range strings.Split(v, ",") {
		name, addr, ok := strings.Cut(strings.TrimSpace(part), "://")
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
		if name, proto, ok := strings.Cut(strings.TrimSpace(part), ":"); ok {
			out[strings.ToUpper(name)] = strings.ToUpper(proto)
		}
	}
	return out
}

// machineHost: an address that means the machine, not a container: a client on the Docker
// network that is sent there reaches nothing.
func machineHost(h string) bool {
	switch strings.ToLower(h) {
	case "localhost", "127.0.0.1", "::1", "host.docker.internal", "host-gateway":
		return true
	}
	return false
}

var (
	redpandaAdvertise = regexp.MustCompile(`--advertise-kafka-addr[= ]([^\s"']+)`)
	redpandaListen    = regexp.MustCompile(`--kafka-addr[= ]([^\s"']+)`)
)

// kafkaInternalPort is the port of the broker's listener for other containers: the plaintext one
// whose advertised address is not the machine's (INTERNAL, DOCKER, BROKER… or the inter-broker
// one), on the port it listens on (KAFKA_LISTENERS). 9092 where nothing says.
func kafkaInternalPort(t Target) (string, error) {
	adv, listen := kafkaSetting(t, "ADVERTISED_LISTENERS"), kafkaSetting(t, "LISTENERS")
	if imageBase(t.Image) == "redpanda" {
		line := commandLine(t)
		if m := redpandaAdvertise.FindStringSubmatch(line); m != nil && adv == "" {
			adv = m[1]
		}
		if m := redpandaListen.FindStringSubmatch(line); m != nil && listen == "" {
			listen = m[1]
		}
	}
	protos := protocolMap(kafkaSetting(t, "LISTENER_SECURITY_PROTOCOL_MAP"))
	controllers := map[string]bool{}
	for _, n := range strings.Split(kafkaSetting(t, "CONTROLLER_LISTENER_NAMES"), ",") {
		controllers[strings.ToUpper(strings.TrimSpace(n))] = true
	}
	inter := strings.ToUpper(kafkaSetting(t, "INTER_BROKER_LISTENER_NAME"))
	protocol := func(name string) string {
		if p := protos[name]; p != "" {
			return p
		}
		switch name {
		case "SSL", "SASL_PLAINTEXT", "SASL_SSL":
			return name
		}
		return "PLAINTEXT"
	}
	score := func(l listener) int {
		s := 0
		switch {
		case l.name == inter && inter != "":
			s += 4
		case strings.Contains(l.name, "INTERNAL"), strings.Contains(l.name, "DOCKER"), strings.Contains(l.name, "BROKER"):
			s += 3
		case l.name == "PLAINTEXT":
			s++
		}
		return s
	}
	candidates := parseListeners(adv)
	if len(candidates) == 0 {
		// No advertised listeners: the listeners themselves are advertised.
		candidates = parseListeners(listen)
	}
	var best *listener
	secured := ""
	for _, l := range candidates {
		if controllers[l.name] || strings.Contains(l.name, "CONTROLLER") || machineHost(l.host) {
			continue
		}
		if p := protocol(l.name); p != "PLAINTEXT" {
			secured = p
			continue
		}
		l := l
		if best == nil || score(l) > score(*best) {
			best = &l
		}
	}
	if best == nil {
		if secured != "" {
			return "", fmt.Errorf("the broker's listener for containers is %s; only PLAINTEXT is supported", secured)
		}
		return "9092", nil
	}
	for _, l := range parseListeners(listen) {
		if l.name == best.name {
			return l.port, nil
		}
	}
	return best.port, nil
}

func (kafkaProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	port, err := kafkaInternalPort(t)
	if err != nil {
		return nil, err
	}
	return &ContainerConfig{Image: consoleImage, Env: []string{
		"KAFKA_BROKERS=" + net.JoinHostPort(host, port),
		"ANALYTICS_ENABLED=false",
	}}, nil
}
