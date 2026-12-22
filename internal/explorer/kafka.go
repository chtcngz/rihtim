package explorer

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Redpanda Console (redpandadata/console) opens a Kafka, given its brokers in KAFKA_BROKERS.

const (
	consoleImage   = "redpandadata/console:latest"
	consoleArchive = "tools/redpanda-console.tar.gz"
	consolePort    = "8080"
)

type kafkaProvider struct {
	login *Login // typed by the developer (WithLogin)
}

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

// kafkaListenerAccess picks the broker's listener for other containers: one whose advertised
// address is not the machine's (INTERNAL, DOCKER, BROKER… or the inter-broker one), plaintext
// where there is one, else SASL_PLAINTEXT with PLAIN or SCRAM and a login found in the
// container's settings (no TLS: the tool is on the same Docker network). The port is the one it
// listens on (KAFKA_LISTENERS); 9092 where nothing says.
func kafkaListenerAccess(t Target, typed *Login) (kafkaAccess, error) {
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
	candidates := parseListeners(adv)
	if len(candidates) == 0 {
		// No advertised listeners: the listeners themselves are advertised.
		candidates = parseListeners(listen)
	}
	var plain, sasl *listener
	secured := ""
	for _, l := range candidates {
		if controllers[l.name] || strings.Contains(l.name, "CONTROLLER") || machineHost(l.host) {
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
	portOf := func(best *listener) string {
		for _, l := range parseListeners(listen) {
			if l.name == best.name {
				return l.port
			}
		}
		return best.port
	}
	if plain != nil {
		return kafkaAccess{port: portOf(plain), protocol: "PLAINTEXT"}, nil
	}
	if sasl != nil {
		a, err := kafkaSASLLogin(t, sasl.name, typed)
		if err != nil {
			return kafkaAccess{}, err
		}
		a.port, a.protocol = portOf(sasl), "SASL_PLAINTEXT"
		return a, nil
	}
	if secured != "" {
		return kafkaAccess{}, fmt.Errorf("the broker's listener for containers is %s, which needs TLS certificates; PLAINTEXT and SASL_PLAINTEXT (PLAIN, SCRAM) are supported", secured)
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

// WithLogin is the provider with a login the developer typed, used for the SASL listener.
func (kafkaProvider) WithLogin(login Login) ExplorerProvider { return kafkaProvider{login: &login} }

// Verify asks the console for the cluster's brokers: it answers once it is up whether it reached
// the broker or not, and says here whether the login worked.
func (kafkaProvider) Verify(ctx context.Context, client *http.Client, base string) error {
	var last string
	for i := 0; i < 20; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/brokers", nil)
		resp, err := client.Do(req)
		if err == nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			last = strings.TrimSpace(string(b))
			low := strings.ToLower(last)
			if strings.Contains(low, "sasl") || strings.Contains(low, "auth") || strings.Contains(low, "credential") {
				return &LoginNeeded{Reason: "The broker refused the login: " + last}
			}
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("the console does not reach the broker: %s", last)
}

func (k kafkaProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	a, err := kafkaListenerAccess(t, k.login)
	if err != nil {
		return nil, err
	}
	env := []string{
		"KAFKA_BROKERS=" + net.JoinHostPort(host, a.port),
		"ANALYTICS_ENABLED=false",
	}
	if a.protocol == "SASL_PLAINTEXT" {
		env = append(env,
			"KAFKA_SASL_ENABLED=true",
			"KAFKA_SASL_MECHANISM="+a.mechanism,
			"KAFKA_SASL_USERNAME="+a.username,
			"KAFKA_SASL_PASSWORD="+a.password,
			// The console's own login, not each viewer's: there is no console login here.
			"KAFKA_SASL_IMPERSONATEUSER=false",
		)
	}
	return &ContainerConfig{Image: consoleImage, Env: env}, nil
}
