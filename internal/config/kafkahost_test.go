package config

import (
	"reflect"
	"testing"
)

func kafkaConfig(env Pairs, ports ...any) *Config {
	return &Config{Gateway: Gateway{Port: 80}, Services: []*Service{
		{Name: "api", Env: Pairs{{Key: "KAFKA", Value: "kafka:9092"}}},
		{Name: "kafka", Env: env, Compose: map[string]any{"ports": ports}},
	}}
}

var kraft = Pairs{
	{Key: "KAFKA_PROCESS_ROLES", Value: "broker,controller"},
	{Key: "KAFKA_LISTENERS", Value: "PLAINTEXT://:9092,CONTROLLER://:9093"},
	{Key: "KAFKA_ADVERTISED_LISTENERS", Value: "PLAINTEXT://kafka:9092"},
	{Key: "KAFKA_CONTROLLER_LISTENER_NAMES", Value: "CONTROLLER"},
}

// A broker that advertises only its container's name gets a listener for the developer's machine, on
// the same port in the container and here: the address it advertises is the one published.
func TestKafkaGetsAListenerForTheMachine(t *testing.T) {
	c := kafkaConfig(kraft)
	if err := c.hostAccessFor(); err != nil {
		t.Fatal(err)
	}
	if want := []HostAccess{{Service: "kafka", Port: 29092, HostPort: 29092, Auto: true}}; !reflect.DeepEqual(c.HostAccess, want) {
		t.Errorf("%+v", c.HostAccess)
	}
	want := Pairs{
		{Key: "KAFKA_LISTENERS", Value: "PLAINTEXT://:9092,CONTROLLER://:9093,RIHTIM://0.0.0.0:29092"},
		{Key: "KAFKA_ADVERTISED_LISTENERS", Value: "PLAINTEXT://kafka:9092,RIHTIM://localhost:29092"},
		{Key: "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP", Value: "PLAINTEXT:PLAINTEXT,SSL:SSL,SASL_PLAINTEXT:SASL_PLAINTEXT,SASL_SSL:SASL_SSL,CONTROLLER:PLAINTEXT,RIHTIM:PLAINTEXT"},
	}
	if !reflect.DeepEqual(c.HostListeners["kafka"], want) {
		t.Errorf("%+v", c.HostListeners["kafka"])
	}
	if v := c.HostValues(c.Service("api"), c.Service("api").Env)["KAFKA"]; v != "localhost:29092" {
		t.Errorf("the client's address: %q", v)
	}
}

func TestKafkaListeners(t *testing.T) {
	with := func(p Pairs, more map[string]string) Pairs { return p.With(more) }
	zero := 0
	cases := map[string]struct {
		env       Pairs
		ports     []any
		hostPort  *int
		addr      int
		access    []HostAccess
		added     bool
		sendsAway string
	}{
		"its own listener on localhost, published": {
			env: with(kraft, map[string]string{
				"KAFKA_LISTENERS":            "INTERNAL://:9092,EXTERNAL://:9094,CONTROLLER://:9093",
				"KAFKA_ADVERTISED_LISTENERS": "INTERNAL://kafka:9092,EXTERNAL://localhost:9094"}),
			ports: []any{"9094:9094"}, addr: 9094,
		},
		"its own listener on localhost, not published": {
			env: with(kraft, map[string]string{
				"KAFKA_LISTENERS":            "INTERNAL://:9092,EXTERNAL://:19094,CONTROLLER://:9093",
				"KAFKA_ADVERTISED_LISTENERS": "INTERNAL://kafka:9092,EXTERNAL://localhost:9094"}),
			addr: 9094, access: []HostAccess{{Service: "kafka", Port: 19094, HostPort: 9094, Auto: true}},
		},
		"published on its container's port, which does not help": {
			env: kraft, ports: []any{"9092:9092"}, addr: 29092, added: true,
			access: []HostAccess{{Service: "kafka", Port: 29092, HostPort: 29092, Auto: true}},
		},
		"another listener has the port in the container": {
			env:  with(kraft, map[string]string{"KAFKA_LISTENERS": "PLAINTEXT://:9092,CONTROLLER://:9093,OTHER://:29092", "KAFKA_ADVERTISED_LISTENERS": "PLAINTEXT://kafka:9092,OTHER://kafka:29092"}),
			addr: 29093, added: true, access: []HostAccess{{Service: "kafka", Port: 29093, HostPort: 29093, Auto: true}},
		},
		"with ZooKeeper, its listeners are the advertised ones": {
			env:  Pairs{{Key: "KAFKA_ZOOKEEPER_CONNECT", Value: "zk:2181"}, {Key: "KAFKA_ADVERTISED_LISTENERS", Value: "PLAINTEXT://kafka:9092"}},
			addr: 29092, added: true, access: []HostAccess{{Service: "kafka", Port: 29092, HostPort: 29092, Auto: true}},
		},
		"a login is asked for: left as it is, and said": {
			env:  with(kraft, map[string]string{"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "CONTROLLER:PLAINTEXT,PLAINTEXT:SASL_PLAINTEXT"}),
			addr: 29092, access: []HostAccess{{Service: "kafka", Port: 9092, HostPort: 29092, Auto: true}}, sendsAway: "kafka:9092",
		},
		"KRaft with the image's own listeners": {
			env:  Pairs{{Key: "KAFKA_ADVERTISED_LISTENERS", Value: "PLAINTEXT://kafka:9092"}},
			addr: 29092, access: []HostAccess{{Service: "kafka", Port: 9092, HostPort: 29092, Auto: true}}, sendsAway: "kafka:9092",
		},
		"nothing said: as any service": {
			addr: 29092, access: []HostAccess{{Service: "kafka", Port: 9092, HostPort: 29092, Auto: true}},
		},
		"host_port: 0 keeps it in Docker": {env: kraft, hostPort: &zero},
	}
	for name, x := range cases {
		c := kafkaConfig(x.env, x.ports...)
		c.Service("kafka").HostPort = x.hostPort
		if err := c.hostAccessFor(); err != nil {
			t.Fatal(name, err)
		}
		if got := c.HostAddress("kafka", 9092); got != x.addr {
			t.Errorf("%s: reached on %d, want %d", name, got, x.addr)
		}
		if len(c.HostAccess)+len(x.access) > 0 && !reflect.DeepEqual(c.HostAccess, x.access) {
			t.Errorf("%s: %+v", name, c.HostAccess)
		}
		if added := len(c.HostListeners["kafka"]) > 0; added != x.added {
			t.Errorf("%s: listener added: %v", name, added)
		}
		if got := c.KafkaNames["kafka:9092"]; got != x.sendsAway {
			t.Errorf("%s: sends to %q", name, got)
		}
	}
}

// Clients are sent to every broker of a cluster, so each gets the listener, though one is named.
func TestKafkaCluster(t *testing.T) {
	c := kafkaConfig(kraft)
	c.Services = append(c.Services, &Service{Name: "kafka2", Env: kraft.With(map[string]string{"KAFKA_ADVERTISED_LISTENERS": "PLAINTEXT://kafka2:9092"})})
	if err := c.hostAccessFor(); err != nil {
		t.Fatal(err)
	}
	want := []HostAccess{{Service: "kafka", Port: 29092, HostPort: 29092, Auto: true}, {Service: "kafka2", Port: 29093, HostPort: 29093, Auto: true}}
	if !reflect.DeepEqual(c.HostAccess, want) || len(c.HostListeners) != 2 {
		t.Errorf("%+v %+v", c.HostAccess, c.HostListeners)
	}
}

func TestRedpandaListeners(t *testing.T) {
	c := kafkaConfig(nil, "19092:19092")
	c.Service("kafka").Compose["command"] = []any{"redpanda", "start", "--kafka-addr=internal://0.0.0.0:9092,external://0.0.0.0:19092",
		"--advertise-kafka-addr=internal://kafka:9092,external://localhost:19092"}
	if err := c.hostAccessFor(); err != nil {
		t.Fatal(err)
	}
	if n := c.HostAddress("kafka", 9092); n != 19092 || len(c.HostAccess) != 0 {
		t.Errorf("%d %+v", n, c.HostAccess)
	}
}
