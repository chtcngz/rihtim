package explorer

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAgentUsesInternalListener(t *testing.T) {
	p := agentProvider{}
	c, err := p.BuildContainerConfig(target("apache/kafka", map[string]string{
		"KAFKA_ADVERTISED_LISTENERS": "EXTERNAL://localhost:9092,INTERNAL://broker:29092",
	}), "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	if c.Image != agentImage || envMap(t, c)["KAFKA_BROKERS"] != "shop-db-1:29092" {
		t.Fatalf("%+v", c)
	}
	if _, ok := any(p).(BasePather); ok {
		t.Fatal("agent requires relative URLs")
	}
}

func TestAgentTLS(t *testing.T) {
	broker := target("apache/kafka", nil)
	login := &Login{TLSPort: "9093", CA: "trusted", Registry: "http://registry:8081"}
	p := agentProvider{login: login}
	cfg, err := p.BuildContainerConfig(broker, "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(t, cfg)
	if env["KAFKA_BROKERS"] != "shop-db-1:9093" || env["RIHTIM_CA"] != "trusted" || env["RIHTIM_REGISTRY"] != login.Registry {
		t.Fatal(env)
	}
	for _, bad := range []Login{{TLSPort: "9093"}, {TLSPort: "9093", CA: "ca", Key: "no cert"}, {Registry: "file:///tmp/x"}, {Registry: "http://user:secret@registry"}, {CA: "ca without a port"}, {Cert: "c", Key: "k"}, {RegistryUser: "no registry"}} {
		if _, err := (agentProvider{login: &bad}).BuildContainerConfig(broker, "shop_default"); err == nil {
			t.Error("accepted invalid settings")
		}
	}
}

func TestAgentDistributions(t *testing.T) {
	for _, image := range []string{"quay.io/strimzi/kafka:0.45.0-kafka-3.9.0", "bitnami/kafka:3.9", "apache/kafka:3.9"} {
		broker := target(image, map[string]string{"KAFKA_CFG_PROCESS_ROLES": "controller"})
		if DetectType(Providers(), broker) != "" {
			t.Fatal("controller-only was detected", image)
		}
		broker.Env = map[string]string{"KAFKA_CFG_PROCESS_ROLES": "broker,controller", "KAFKA_CFG_LISTENERS": "CONTROLLER://:9093,CLIENT://:19092",
			"KAFKA_CFG_LISTENER_SECURITY_PROTOCOL_MAP": "CONTROLLER:PLAINTEXT,CLIENT:SASL_PLAINTEXT",
			"KAFKA_CFG_SASL_ENABLED_MECHANISMS":        "SCRAM-SHA-512", "KAFKA_CLIENT_USERS": "reader", "KAFKA_CLIENT_PASSWORDS": "sample"}
		if DetectType(Providers(), broker) != "kafka" {
			t.Fatal(image)
		}
		cfg, err := (agentProvider{}).BuildContainerConfig(broker, "shop_default")
		if err != nil {
			t.Fatal(err)
		}
		env := envMap(t, cfg)
		if env["KAFKA_BROKERS"] != "shop-db-1:19092" || env["KAFKA_SASL_USERNAME"] != "reader" || env["KAFKA_SASL_MECHANISM"] != "SCRAM-SHA-512" {
			t.Fatal(image)
		}
	}
}

func TestExternalBootstrap(t *testing.T) {
	login := Login{Bootstrap: "bootstrap.example.org:9094, backup.example.org:9094", CA: "ca", Cert: "client", Key: "key"}
	cfg, err := manualBroker(login)
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(t, cfg)
	if env["KAFKA_BROKERS"] != "bootstrap.example.org:9094,backup.example.org:9094" || env["RIHTIM_CERT"] != "client" {
		t.Fatal("invalid external configuration")
	}
	for _, addr := range []string{"localhost:9092", "broker", "broker:70000", "https://broker:9092", "a:9092,"} {
		if _, err := manualBroker(Login{Bootstrap: addr}); err == nil {
			t.Error(addr)
		}
	}
}

func TestAgentLoginRetry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cluster" || r.Header.Get("X-Rihtim-Agent") != "secret" {
			t.Error("invalid metadata probe")
		}
		http.Error(w, "SASL_AUTHENTICATION_FAILED", 502)
	}))
	defer srv.Close()
	var need *LoginNeeded
	if err := verifyAgent(t.Context(), srv.URL, [2]string{"X-Rihtim-Agent", "secret"}); !errors.As(err, &need) {
		t.Fatal(err)
	}
}

func TestAgentRegistryLogin(t *testing.T) {
	login := &Login{Registry: "https://registry:8081/", RegistryUser: "reader", RegistryPassword: "secret"}
	cfg, err := (agentProvider{login: login}).BuildContainerConfig(target("apache/kafka", nil), "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(t, cfg)
	if env["RIHTIM_REGISTRY"] != "https://registry:8081" || env["RIHTIM_REGISTRY_USER"] != "reader" || env["RIHTIM_REGISTRY_PASSWORD"] != "secret" {
		t.Fatal("registry login not passed")
	}
}
