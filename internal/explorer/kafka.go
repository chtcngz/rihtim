package explorer

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

// What a Kafka's container says of itself: whether it is one, the listener other containers reach it
// by, and the login that listener asks for. Rıhtım Kafka (agent.go) connects with it.

var kafkaImages = map[string]bool{
	"kafka":        true, // apache/kafka, bitnami/kafka, wurstmeister/kafka
	"kafka-native": true,
	"cp-kafka":     true, // confluentinc
	"cp-server":    true,
	"redpanda":     true, // redpandadata/redpanda: its Kafka API
}

func controllerOnly(t Target) bool {
	if t.Labels["strimzi.io/broker-role"] == "false" {
		return true
	}
	roles := strings.ToLower(kafkaSetting(t, "PROCESS_ROLES"))
	return strings.TrimSpace(roles) == "controller"
}

func (kafkaProvider) Detect(t Target) bool {
	if controllerOnly(t) {
		return false
	}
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

// kafkaAccess is how a container reaches the broker: its listener's port, and the SASL login
// where that listener asks for one.
type kafkaAccess struct {
	port      string
	protocol  string // PLAINTEXT or SASL_PLAINTEXT
	mechanism string // PLAIN, SCRAM-SHA-256, SCRAM-SHA-512
	username  string
	password  string
}

// kafkaListeners are the broker's advertised listeners and the ones it listens on. With no advertised
// ones, the listeners themselves are advertised.
func kafkaListeners(t Target) (advertised, listening []listener) {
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
	advertised, listening = parseListeners(adv), parseListeners(listen)
	if len(advertised) == 0 {
		advertised = listening
	}
	return advertised, listening
}

// listenPort is the port in the container of an advertised listener.
func listenPort(l listener, listening []listener) string {
	for _, x := range listening {
		if x.name == l.name {
			return x.port
		}
	}
	return l.port
}

// ownPort is the port of this computer that the container's listener on port names as its address:
// what the agent is to dial the container for. A listener the settings don't tell of, such as the
// images' default one, is taken to name its own port.
func ownPort(t Target, port string) string {
	advertised, listening := kafkaListeners(t)
	for _, l := range advertised {
		if listenPort(l, listening) == port {
			if machineHost(l.host) {
				return l.port
			}
			return ""
		}
	}
	return port
}

// kafkaListenerAccess picks the broker's listener for other containers: one whose advertised
// address is not the machine's (INTERNAL, DOCKER, BROKER… or the inter-broker one), plaintext
// where there is one, else SASL_PLAINTEXT with PLAIN or SCRAM and a login found in the
// container's settings (no TLS: the tool is on the same Docker network). Where every listener names
// the machine, as for local work, one of those is taken, and the agent dials the container for it. The
// port is the one it listens on (KAFKA_LISTENERS); 9092 where nothing says.
func kafkaListenerAccess(t Target, typed *Login) (kafkaAccess, error) {
	adv, listen := kafkaListeners(t)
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
		case l.name == "CLIENT":
			s += 5
		case l.name == inter && inter != "":
			s += 4
		case strings.Contains(l.name, "INTERNAL"), strings.Contains(l.name, "DOCKER"), strings.Contains(l.name, "BROKER"):
			s += 3
		case l.name == "PLAINTEXT":
			s++
		}
		return s
	}
	forContainers := false
	var candidates []listener
	for _, l := range adv {
		if !controllers[l.name] && !strings.Contains(l.name, "CONTROLLER") {
			candidates = append(candidates, l)
			forContainers = forContainers || !machineHost(l.host)
		}
	}
	var plain, sasl *listener
	secured := ""
	for _, l := range candidates {
		if forContainers && machineHost(l.host) {
			continue
		}
		l := l
		switch p := protocol(l.name); p {
		case "PLAINTEXT":
			if plain == nil || score(l) > score(*plain) {
				plain = &l
			}
		case "SASL_PLAINTEXT":
			if sasl == nil || score(l) > score(*sasl) {
				sasl = &l
			}
		default:
			secured = p
		}
	}
	if plain != nil {
		return kafkaAccess{port: listenPort(*plain, listen), protocol: "PLAINTEXT"}, nil
	}
	if sasl != nil {
		a, err := kafkaSASLLogin(t, sasl.name, typed)
		if err != nil {
			return kafkaAccess{}, err
		}
		a.port, a.protocol = listenPort(*sasl, listen), "SASL_PLAINTEXT"
		return a, nil
	}
	if secured != "" {
		return kafkaAccess{}, fmt.Errorf("the broker's listener for containers is %s: open Connection settings, choose TLS and give the broker's CA certificate", secured)
	}
	return kafkaAccess{port: "9092", protocol: "PLAINTEXT"}, nil
}

var (
	jaasUser  = regexp.MustCompile(`(?:^|\s)username\s*=\s*"([^"]*)"`)
	jaasPass  = regexp.MustCompile(`(?:^|\s)password\s*=\s*"([^"]*)"`)
	jaasUsers = regexp.MustCompile(`user_([^\s=]+)\s*=\s*"([^"]*)"`)
)

// kafkaSASLLogin finds the listener's mechanism and a login for it in the broker's settings:
// the listener's JAAS config (apache, confluent: its username/password, else its first user_x),
// or bitnami's client users. A SCRAM user is the broker's own JAAS login, which is a SCRAM user of
// the cluster.
func kafkaSASLLogin(t Target, name string, typed *Login) (kafkaAccess, error) {
	var mechs []string
	for _, v := range []string{
		kafkaSetting(t, "LISTENER_NAME_"+name+"_SASL_ENABLED_MECHANISMS"),
		kafkaSetting(t, "SASL_ENABLED_MECHANISMS"),
		kafkaSetting(t, "SASL_MECHANISM_INTER_BROKER_PROTOCOL"),
	} {
		for _, m := range strings.Split(v, ",") {
			if m = strings.ToUpper(strings.TrimSpace(m)); m != "" && !containsStr(mechs, m) {
				mechs = append(mechs, m)
			}
		}
	}
	// Each mechanism's JAAS config, where one is given.
	// The mechanism in an environment variable's name: as it is (SCRAM-SHA-512), with single
	// underscores, or with the apache image's ___ for a dash.
	jaas := func(mech string) string {
		var names []string
		for _, key := range []string{mech, strings.ReplaceAll(mech, "-", "_"), strings.ReplaceAll(mech, "-", "___")} {
			for _, prefix := range []string{"KAFKA_", "KAFKA_CFG_"} {
				names = append(names, prefix+"LISTENER_NAME_"+name+"_"+key+"_SASL_JAAS_CONFIG")
			}
		}
		names = append(names, "KAFKA_LISTENER_NAME_"+name+"_SASL_JAAS_CONFIG", "KAFKA_CFG_LISTENER_NAME_"+name+"_SASL_JAAS_CONFIG",
			"KAFKA_SASL_JAAS_CONFIG", "KAFKA_CFG_SASL_JAAS_CONFIG")
		return envOf(t, names...)
	}
	if len(mechs) == 0 {
		mechs = []string{"PLAIN"}
	}
	// PLAIN first: its users are in the config; SCRAM's are in the cluster.
	order := []string{"PLAIN", "SCRAM-SHA-512", "SCRAM-SHA-256"}
	var offered []string
	for _, m := range order {
		if containsStr(mechs, m) {
			offered = append(offered, m)
		}
	}
	if typed != nil {
		mech := strings.ToUpper(typed.Mechanism)
		if mech == "" && len(offered) > 0 {
			mech = offered[0]
		}
		if !containsStr(order, mech) {
			return kafkaAccess{}, fmt.Errorf("SASL %s is not supported; PLAIN and SCRAM are", mech)
		}
		return kafkaAccess{mechanism: mech, username: typed.Username, password: typed.Password}, nil
	}
	supported := false
	for _, want := range order {
		if !containsStr(mechs, want) {
			continue
		}
		supported = true
		cfg := jaas(want)
		user, pass := "", ""
		if m := jaasUser.FindStringSubmatch(cfg); m != nil {
			user = m[1]
			if p := jaasPass.FindStringSubmatch(cfg); p != nil {
				pass = p[1]
			}
		}
		if user == "" && want == "PLAIN" {
			if m := jaasUsers.FindStringSubmatch(cfg); m != nil {
				user, pass = m[1], m[2]
			}
		}
		if user == "" {
			// bitnami: KAFKA_CLIENT_USERS / KAFKA_CLIENT_PASSWORDS, else the inter-broker user.
			users := strings.Split(envOf(t, "KAFKA_CLIENT_USERS"), ",")
			passes := strings.Split(envOf(t, "KAFKA_CLIENT_PASSWORDS"), ",")
			if strings.TrimSpace(users[0]) != "" && len(passes) > 0 {
				user, pass = strings.TrimSpace(users[0]), strings.TrimSpace(passes[0])
			} else if u := envOf(t, "KAFKA_INTER_BROKER_USER"); u != "" {
				user, pass = u, envOf(t, "KAFKA_INTER_BROKER_PASSWORD")
			}
		}
		if user != "" {
			return kafkaAccess{mechanism: want, username: user, password: pass}, nil
		}
	}
	if !supported {
		return kafkaAccess{}, fmt.Errorf("the broker's listener %s offers SASL %s; PLAIN and SCRAM are supported", name, strings.Join(mechs, ", "))
	}
	return kafkaAccess{}, &LoginNeeded{
		Reason:     "The broker asks for a SASL login (" + strings.Join(mechs, ", ") + ") and its settings hold none.",
		Mechanisms: offered,
	}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// kafkaEnv is the agent's connection to the broker as the container's settings give it, or with the
// login the developer typed for its SASL listener.
func kafkaEnv(t Target, network string, typed *Login) ([]string, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	a, err := kafkaListenerAccess(t, typed)
	if err != nil {
		return nil, err
	}
	env := brokerEnv(t, host, a.port)
	if a.protocol == "SASL_PLAINTEXT" {
		env = append(env, saslEnv(a.mechanism, a.username, a.password)...)
	}
	return env, nil
}

// brokerEnv is the broker's address in the Docker network, and which address of this computer is the
// same broker.
func brokerEnv(t Target, host, port string) []string {
	at := net.JoinHostPort(host, port)
	env := []string{"KAFKA_BROKERS=" + at}
	if own := ownPort(t, port); own != "" {
		env = append(env, "RIHTIM_OWN_BROKER="+own+"="+at)
	}
	return env
}

func saslEnv(mechanism, username, password string) []string {
	return []string{"KAFKA_SASL_ENABLED=true", "KAFKA_SASL_MECHANISM=" + mechanism, "KAFKA_SASL_USERNAME=" + username, "KAFKA_SASL_PASSWORD=" + password}
}
