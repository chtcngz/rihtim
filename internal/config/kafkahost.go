package config

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// A Kafka client connects twice: to the address it is given, then to the one the broker advertises
// for the listener it came in on. A broker that advertises kafka:9092 sends a client on the
// developer's machine to a name only containers resolve, whatever port of it is published. So for a
// service run there the broker's listener that advertises localhost is taken, and a broker without
// one gets one more (HostListeners), on the port rihtim publishes for it.

// HostListener is the name of the listener rihtim adds to a broker.
const HostListener = "RIHTIM"

type kafkaListener struct {
	name, host   string
	port, listen int // advertised, and in the container
}

type kafkaBroker struct {
	// The variables' prefix (KAFKA_, bitnami's KAFKA_CFG_); "": its listeners are not variables.
	prefix    string
	listeners []kafkaListener
}

var (
	redpandaAdvertise = regexp.MustCompile(`--advertise-kafka-addr[= ]+([^\s"']+)`)
	redpandaListen    = regexp.MustCompile(`--kafka-addr[= ]+([^\s"']+)`)
)

// kafkaBrokerOf reads the listeners a service advertises; nil: it is no Kafka broker, or it does not
// say.
func kafkaBrokerOf(s *Service) *kafkaBroker {
	b := &kafkaBroker{}
	var advertised, listening string
	for _, prefix := range []string{"KAFKA_CFG_", "KAFKA_"} {
		if v, _ := s.Env.Get(prefix + "ADVERTISED_LISTENERS"); strings.TrimSpace(v) != "" {
			b.prefix, advertised = prefix, v
			listening, _ = s.Env.Get(prefix + "LISTENERS")
			break
		}
	}
	if advertised == "" {
		line := strings.Join(append(stringList(s.Compose["entrypoint"]), stringList(s.Compose["command"])...), " ")
		m := redpandaAdvertise.FindStringSubmatch(line)
		if m == nil {
			return nil
		}
		advertised = m[1]
		if m := redpandaListen.FindStringSubmatch(line); m != nil {
			listening = m[1]
		}
	}
	at := map[string]int{}
	for _, l := range parseKafkaListeners(listening) {
		at[l.name] = l.port
	}
	for _, l := range parseKafkaListeners(advertised) {
		l.listen = l.port
		if n := at[l.name]; n > 0 {
			l.listen = n
		}
		b.listeners = append(b.listeners, l)
	}
	return b
}

func parseKafkaListeners(v string) []kafkaListener {
	var out []kafkaListener
	for _, part := range strings.Split(v, ",") {
		name, addr, ok := strings.Cut(strings.TrimSpace(part), "://")
		if !ok {
			continue
		}
		host, port, err := net.SplitHostPort(addr)
		n, _ := strconv.Atoi(port)
		if err != nil || n < 1 {
			continue
		}
		out = append(out, kafkaListener{name: strings.ToUpper(name), host: host, port: n})
	}
	return out
}

// onMachine: an address the developer's machine reaches a published port on.
func (l kafkaListener) onMachine() bool {
	switch strings.ToLower(l.host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// protocols are the broker's listeners' protocols by name: Kafka's own map, where it is not set, has
// each protocol under its own name.
func (b *kafkaBroker) protocols(s *Service) (list []string, of map[string]string) {
	v, _ := s.Env.Get(b.prefix + "LISTENER_SECURITY_PROTOCOL_MAP")
	if strings.TrimSpace(v) == "" {
		v = "PLAINTEXT:PLAINTEXT,SSL:SSL,SASL_PLAINTEXT:SASL_PLAINTEXT,SASL_SSL:SASL_SSL"
		names, _ := s.Env.Get(b.prefix + "CONTROLLER_LISTENER_NAMES")
		for _, n := range strings.Split(names, ",") {
			if n = strings.TrimSpace(n); n != "" && !strings.Contains(","+v, ","+n+":") {
				v += "," + n + ":PLAINTEXT"
			}
		}
	}
	of = map[string]string{}
	for _, part := range strings.Split(v, ",") {
		if name, protocol, ok := strings.Cut(strings.TrimSpace(part), ":"); ok {
			of[strings.ToUpper(name)] = strings.ToUpper(protocol)
			list = append(list, name+":"+protocol)
		}
	}
	return list, of
}

// withListener is what the broker's environment needs for one more listener, on port both in the
// container and on the developer's machine; nil: it cannot be added to (a listener with a login or
// TLS needs more than a line; the listeners are not all in its environment).
func (b *kafkaBroker) withListener(s *Service, like kafkaListener, port int) Pairs {
	if b.prefix == "" {
		return nil
	}
	list, protocol := b.protocols(s)
	if protocol[like.name] != "PLAINTEXT" || protocol[HostListener] != "" {
		return nil
	}
	advertised, _ := s.Env.Get(b.prefix + "ADVERTISED_LISTENERS")
	listening, _ := s.Env.Get(b.prefix + "LISTENERS")
	if strings.TrimSpace(listening) == "" {
		// With ZooKeeper they are the advertised ones; with KRaft the image has some of its own.
		if zk, _ := s.Env.Get(b.prefix + "ZOOKEEPER_CONNECT"); zk == "" {
			return nil
		}
		var all []string
		for _, l := range b.listeners {
			all = append(all, fmt.Sprintf("%s://0.0.0.0:%d", l.name, l.listen))
		}
		listening = strings.Join(all, ",")
	}
	return Pairs{
		{Key: b.prefix + "LISTENERS", Value: fmt.Sprintf("%s,%s://0.0.0.0:%d", strings.TrimSpace(listening), HostListener, port)},
		{Key: b.prefix + "ADVERTISED_LISTENERS", Value: fmt.Sprintf("%s,%s://localhost:%d", strings.TrimSpace(advertised), HostListener, port)},
		{Key: b.prefix + "LISTENER_SECURITY_PROTOCOL_MAP", Value: strings.Join(append(list, HostListener+":PLAINTEXT"), ",")},
	}
}

// kafkaAccess turns the ports of brokers in c.HostAccess, and those the stack publishes itself, into
// ones a client on the developer's machine stays connected on. wanted are the ports the services'
// environments name, by service; taken this machine's ports in use.
func (c *Config) kafkaAccess(wanted map[string]map[int]bool, taken map[int]bool) {
	c.HostListeners = map[string]Pairs{}
	c.hostVia = map[string]int{}
	c.KafkaNames = map[string]string{}
	brokers := map[string]*kafkaBroker{}
	need := map[string]map[int]bool{}
	listeners := map[string]bool{}
	for _, s := range c.Services {
		b := kafkaBrokerOf(s)
		if b == nil || s.HostPort != nil && *s.HostPort == 0 {
			continue
		}
		brokers[s.Name] = b
		need[s.Name] = map[int]bool{}
		for p := range wanted[s.Name] {
			need[s.Name][p] = true
		}
		for _, a := range c.HostAccessOf(s.Name) {
			need[s.Name][a.Port] = true
		}
		for _, l := range b.listeners {
			if need[s.Name][l.listen] {
				listeners[l.name] = true
			}
		}
	}
	for _, s := range c.Services {
		b := brokers[s.Name]
		if b == nil {
			continue
		}
		var local *kafkaListener
		used := map[int]bool{}
		for i, l := range b.listeners {
			used[l.listen] = true
			if l.onMachine() && local == nil {
				local = &b.listeners[i]
			}
		}
		for _, l := range b.listeners {
			// A cluster's brokers are all sent to, though only one is named: each needs the listener.
			if l.onMachine() || !need[s.Name][l.listen] && !listeners[l.name] {
				continue
			}
			key := fmt.Sprintf("%s:%d", s.Name, l.listen)
			n := 0
			keep := c.HostAccess[:0:0]
			for _, a := range c.HostAccess {
				if a.Service == s.Name && a.Port == l.listen {
					n = a.HostPort
					continue
				}
				keep = append(keep, a)
			}
			if local != nil {
				switch {
				case s.Published(local.listen) == local.port:
				case !taken[local.port] || n == local.port:
					taken[local.port] = true
					keep = append(keep, HostAccess{Service: s.Name, Port: local.listen, HostPort: local.port, Auto: true})
				default:
					c.KafkaNames[key] = fmt.Sprintf("%s:%d", l.host, l.port)
					continue
				}
				c.HostAccess = keep
				c.hostVia[key] = local.port
				continue
			}
			if n == 0 {
				n = autoHostPort(l.listen)
				for (taken[n] || used[n]) && n < 65535 {
					n++
				}
			} else if used[n] {
				for (taken[n] || used[n]) && n < 65535 {
					n++
				}
			}
			env := b.withListener(s, l, n)
			if env == nil {
				c.KafkaNames[key] = fmt.Sprintf("%s:%d", l.host, l.port)
				continue
			}
			taken[n] = true
			c.HostAccess = append(keep, HostAccess{Service: s.Name, Port: n, HostPort: n, Auto: true})
			c.HostListeners[s.Name] = env
			c.hostVia[key] = n
			// One more listener serves them all.
			local = &kafkaListener{name: HostListener, host: "localhost", port: n, listen: n}
			b.listeners = append(b.listeners[:len(b.listeners):len(b.listeners)], *local)
		}
	}
}
