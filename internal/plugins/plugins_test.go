package plugins

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

func svc(name, image string, env ...string) *config.Service {
	s := &config.Service{Name: name, Image: image, Compose: map[string]any{}}
	for i := 0; i+1 < len(env); i += 2 {
		s.Env = append(s.Env, config.Pair{Key: env[i], Value: env[i+1]})
	}
	return s
}

func TestDiscoverExamples(t *testing.T) {
	for dir, want := range map[string]Cluster{
		"../../examples/compose-sample": {Services: []string{"kafka"}, Bootstrap: "kafka:29092", Network: "sample-stack_backend", Protocol: "PLAINTEXT"},
		"../../examples/microservices":  {Services: []string{"kafka"}, Bootstrap: "kafka:29092", Network: "shop-dev_default", Protocol: "PLAINTEXT"},
	} {
		root, _ := filepath.Abs(dir)
		c, err := config.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		got := DiscoverKafka(c)
		if len(got) != 1 || got[0].Bootstrap != want.Bootstrap || got[0].Network != want.Network || got[0].Protocol != want.Protocol {
			t.Errorf("%s: got %+v, want %+v", dir, got, want)
		}
	}
}

func TestDiscoverImages(t *testing.T) {
	c := &config.Config{Project: "p", Networks: map[string]any{"net": map[string]any{"name": "shared"}}}
	bitnami := svc("broker", "bitnami/kafka:3.7",
		"KAFKA_CFG_ADVERTISED_LISTENERS", "PLAINTEXT://broker:9092,EXTERNAL://localhost:9094",
		"KAFKA_CFG_LISTENER_SECURITY_PROTOCOL_MAP", "CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT,EXTERNAL:PLAINTEXT")
	bitnami.Compose["networks"] = map[string]any{"net": nil}
	confluent := svc("kafka2", "confluentinc/cp-kafka:7.6.0",
		"KAFKA_ADVERTISED_LISTENERS", "PLAINTEXT_HOST://localhost:29092,SASL://kafka2:9093",
		"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP", "PLAINTEXT_HOST:PLAINTEXT,SASL:SASL_PLAINTEXT")
	plain := svc("kafka3", "apache/kafka:3.9.0") // no listeners: the image's default
	app := svc("app", "app:1", "SPRING_KAFKA_BOOTSTRAP_SERVERS", "kafka3:9092")
	ui := svc("ui", "provectuslabs/kafka-ui", "KAFKA_CLUSTERS_0_BOOTSTRAPSERVERS", "broker:9092")
	off := false
	disabled := svc("kafka4", "apache/kafka")
	disabled.Enabled = &off
	c.Services = config.Services{bitnami, confluent, plain, app, ui, disabled}
	got := DiscoverKafka(c)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Network != "shared" || got[0].Bootstrap != "broker:9092" {
		t.Errorf("bitnami: %+v", got[0])
	}
	if got[1].Network != "p_default" || got[1].Bootstrap != "kafka2:9093,kafka3:9092" || got[1].Protocol != "SASL_PLAINTEXT" {
		t.Errorf("default network: %+v", got[1])
	}
}

func TestConnections(t *testing.T) {
	ws := &Workspace{Root: "/w/a", Project: "Shop Dev", Clusters: []Cluster{{Services: []string{"kafka"}, Bootstrap: "kafka:29092", Network: "shop_default"}}}
	inst := &Installed{Manual: []Connection{{Name: "ws-shop-dev", Bootstrap: "localhost:9092"}, {Name: "prod", Bootstrap: "b1:9092,127.0.0.1:9093"}}}
	got := connections(inst, ws)
	if len(got) != 3 || got[0].Name != "ws-shop-dev" || got[0].Kind != KindAuto || got[0].Network != "shop_default" {
		t.Fatalf("auto: %+v", got)
	}
	if got[1].Name != "ws-shop-dev-manual" || got[1].Bootstrap != "host.docker.internal:9092" {
		t.Errorf("manual named as the workspace's: %+v", got[1])
	}
	if got[2].Bootstrap != "b1:9092,host.docker.internal:9093" {
		t.Errorf("localhost: %+v", got[2])
	}

	// Given by hand for the workspace: it replaces the one found, in this workspace only.
	inst.Workspaces = map[string]Connection{"/w/a": {Bootstrap: "kafka:9092", Network: "other"}}
	got = connections(inst, ws)
	if got[0].Kind != KindWorkspace || got[0].Bootstrap != "kafka:9092" || got[0].Found != "kafka:29092" {
		t.Errorf("given by hand: %+v", got[0])
	}
	other := &Workspace{Root: "/w/b", Project: "b"}
	got = connections(inst, other)
	if len(got) != 2 || got[0].Kind != KindManual {
		t.Errorf("another workspace, no Kafka: %+v", got)
	}
	if len(connections(&Installed{}, other)) != 0 {
		t.Error("nothing to connect to")
	}
}

func TestAKHQConfig(t *testing.T) {
	conf, err := AKHQConfig([]Conn{
		{Connection: Connection{Name: "ws-a", Bootstrap: "kafka:29092"}},
		{Connection: Connection{Name: "prod", Bootstrap: "b:9092", Protocol: "SASL_SSL", Mechanism: "SCRAM-SHA-512", Username: "u", Password: `p"w`, SchemaRegistry: "http://sr:8081"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(conf)
	for _, want := range []string{
		"ws-a:", "bootstrap.servers: kafka:29092", "security.protocol: SASL_SSL", "sasl.mechanism: SCRAM-SHA-512",
		`ScramLoginModule required username="u" password="p\"w";`, "url: http://sr:8081", "port: 8080",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
}

func TestCatalog(t *testing.T) {
	cat := Catalog()
	if len(cat) != 1 || cat[0].ID != "akhq" || cat[0].Port != 8085 || !cat[0].needsKafka() {
		t.Fatalf("%+v", cat)
	}
}
