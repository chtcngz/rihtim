package explorer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func TestAgentUsesInternalListener(t *testing.T) {
	p := kafkaProvider{}
	c, err := p.BuildContainerConfig(target("apache/kafka", map[string]string{
		"KAFKA_ADVERTISED_LISTENERS": "EXTERNAL://localhost:9092,INTERNAL://broker:29092",
	}), "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	if c.Image != agentImage || envMap(t, c)["KAFKA_BROKERS"] != "shop-db-1:29092" {
		t.Fatalf("%+v", c)
	}
}

func TestAgentTLS(t *testing.T) {
	broker := target("apache/kafka", nil)
	login := &Login{TLSPort: "9093", CA: "trusted", Registry: "http://registry:8081"}
	p := kafkaProvider{login: login}
	cfg, err := p.BuildContainerConfig(broker, "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(t, cfg)
	if env["KAFKA_BROKERS"] != "shop-db-1:9093" || env["RIHTIM_CA"] != "trusted" || env["RIHTIM_REGISTRY"] != login.Registry {
		t.Fatal(env)
	}
	for _, bad := range []Login{{TLSPort: "9093"}, {TLSPort: "9093", CA: "ca", Key: "no cert"}, {Registry: "file:///tmp/x"}, {Registry: "http://user:secret@registry"}, {CA: "ca without a port"}, {Cert: "c", Key: "k"}, {RegistryUser: "no registry"}, {RegistryCA: "no registry"}, {Registry: "http://registry:8081", RegistryCA: "not https"}} {
		if _, err := (kafkaProvider{login: &bad}).BuildContainerConfig(broker, "shop_default"); err == nil {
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
		cfg, err := (kafkaProvider{}).BuildContainerConfig(broker, "shop_default")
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
	if err := (kafkaProvider{}).Verify(t.Context(), srv.URL, [2]string{"X-Rihtim-Agent", "secret"}); !errors.As(err, &need) {
		t.Fatal(err)
	}
}

func TestAgentRegistryLogin(t *testing.T) {
	login := &Login{Registry: "https://registry:8081/", RegistryUser: "reader", RegistryPassword: "secret", RegistryCA: "own CA"}
	cfg, err := (kafkaProvider{login: login}).BuildContainerConfig(target("apache/kafka", nil), "shop_default")
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(t, cfg)
	if env["RIHTIM_REGISTRY"] != "https://registry:8081" || env["RIHTIM_REGISTRY_USER"] != "reader" || env["RIHTIM_REGISTRY_PASSWORD"] != "secret" || env["RIHTIM_REGISTRY_CA"] != "own CA" {
		t.Fatal("registry login not passed")
	}
}

// agentFS is an executable with an agent's archive of that version inside.
func agentFS(t *testing.T, first, tag string) fstest.MapFS {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	body := `[{"Config":"c.json","RepoTags":["` + tag + `"],"Layers":["layer.tar"]}]`
	if err := w.WriteHeader(&tar.Header{Name: first, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(body))
	_ = w.Close()
	_ = gz.Close()
	return fstest.MapFS{agentArchive: {Data: buf.Bytes()}}
}

func agentTag(c string) string { return agentRepo + ":" + strings.Repeat(c, 64) }

func TestAgentVersion(t *testing.T) {
	if got, err := agentVersion(agentFS(t, "manifest.json", agentTag("a"))); err != nil || got != agentTag("a") {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := agentVersion(fstest.MapFS{}); err == nil || !strings.Contains(err.Error(), "tools/kafkaimage") {
		t.Fatalf("a build without the agent: %v", err)
	}
	for name, files := range map[string]fstest.MapFS{
		"manifest not first": agentFS(t, "layer.tar", agentTag("a")),
		"another image":      agentFS(t, "manifest.json", "evil/agent:latest"),
		"not gzip":           {agentArchive: {Data: []byte("not an archive")}},
	} {
		if _, err := agentVersion(files); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// openKafka opens a Kafka on a fake engine whose tool is the handler, and waits for its outcome.
func openKafka(t *testing.T, eng *fakeEngine, tool http.HandlerFunc, open func(*Manager) (SessionInfo, error)) SessionInfo {
	t.Helper()
	eng.tool = httptest.NewServer(tool)
	t.Cleanup(eng.tool.Close)
	eng.running = map[string]bool{}
	if eng.target.ID == "" {
		eng.target = target("apache/kafka:3.9.0", nil)
	}
	m, err := NewManager(func() (Engine, error) { return eng, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	m.agent = agentFS(t, "manifest.json", agentTag("b"))
	done := make(chan SessionInfo, 8)
	m.OnStatus = func(s SessionInfo) {
		if s.Phase == PhaseReady || s.Phase == PhaseError || s.Phase == PhaseLogin {
			done <- s
		}
	}
	if _, err := open(m); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-done:
		return s
	case <-time.After(20 * time.Second):
		t.Fatal("no outcome")
		return SessionInfo{}
	}
}

func byContainer(m *Manager) (SessionInfo, error) { return m.Open(context.Background(), "abc123", nil) }

func answers(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) }

// A Kafka opens in Rıhtım Kafka, whose image comes from inside the executable, never from a
// registry; the images of earlier versions go.
func TestKafkaOpensInRihtimKafka(t *testing.T) {
	eng := &fakeEngine{loads: agentTag("b"), images: []string{agentTag("a"), agentRepo + ":mine", "getccapps/datacc:latest"}}
	s := openKafka(t, eng, answers, byContainer)
	if s.Phase != PhaseReady || s.Tool != "Rıhtım Kafka" || s.Type != "kafka" {
		t.Fatalf("%+v", s)
	}
	spec := eng.specs[0]
	if spec.Image != agentTag("b") || spec.Memory == 0 || spec.NanoCPUs == 0 || !slices.Equal(spec.ExtraHosts, []string{"host.docker.internal:host-gateway"}) {
		t.Fatalf("%+v", spec)
	}
	if len(eng.pulls) != 0 {
		t.Fatalf("pulled %v", eng.pulls)
	}
	if !slices.Equal(eng.untagged, []string{agentTag("a")}) {
		t.Fatalf("removed images %v", eng.untagged)
	}
}

func TestDamagedAgentLoad(t *testing.T) {
	// The engine loaded something else than the archive's name says.
	eng := &fakeEngine{loads: agentTag("c")}
	if s := openKafka(t, eng, answers, byContainer); s.Phase != PhaseError || len(eng.specs) != 0 {
		t.Fatalf("%+v, started %d", s, len(eng.specs))
	}
}

// Brokers outside this Docker: the agent knows this computer by the name the dialog tells.
func TestExternalKafkaReachesThisComputer(t *testing.T) {
	eng := &fakeEngine{hasImg: true}
	s := openKafka(t, eng, answers, func(m *Manager) (SessionInfo, error) {
		return m.OpenKafka(context.Background(), "", &Login{Bootstrap: "host.docker.internal:9092"})
	})
	if s.Phase != PhaseReady || !strings.HasPrefix(s.TargetID, externalTarget) {
		t.Fatalf("%+v", s)
	}
	if h := eng.specs[0].ExtraHosts; len(h) != 1 || h[0] != "host.docker.internal:host-gateway" || eng.specs[0].Network != "bridge" {
		t.Fatalf("%+v", eng.specs[0])
	}
	m, _ := newTestManager(t)
	for _, bad := range []*Login{nil, {}, {Bootstrap: "a:1", Network: "host"}, {Bootstrap: "a:1", Network: "container:x"}} {
		if _, err := m.OpenKafka(context.Background(), "", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// A broker that is still starting is waited for; a certificate problem, or an address typed by
// hand, is told at once.
func TestVerifyWaitsForAStartingBroker(t *testing.T) {
	var asked atomic.Int32
	reply := func(failures int32, text string) http.HandlerFunc {
		asked.Store(0)
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/cluster" && asked.Add(1) <= failures {
				http.Error(w, text, http.StatusBadGateway)
				return
			}
			answers(w, r)
		}
	}
	if s := openKafka(t, &fakeEngine{hasImg: true}, reply(2, "dial tcp: connection refused"), byContainer); s.Phase != PhaseReady || asked.Load() != 3 {
		t.Fatalf("%+v after %d", s, asked.Load())
	}
	if s := openKafka(t, &fakeEngine{hasImg: true}, reply(2, "tls: failed to verify certificate: x509: unknown authority"), byContainer); s.Phase != PhaseError || asked.Load() != 1 {
		t.Fatalf("%+v after %d", s, asked.Load())
	}
	typed := func(m *Manager) (SessionInfo, error) {
		return m.OpenKafka(context.Background(), "", &Login{Bootstrap: "nowhere:9092"})
	}
	if s := openKafka(t, &fakeEngine{hasImg: true}, reply(2, "no such host"), typed); s.Phase != PhaseError || asked.Load() != 1 || !strings.Contains(s.Error, "connection settings") {
		t.Fatalf("%+v after %d", s, asked.Load())
	}
}

// Redpanda Console is gone, and Rıhtım Kafka needs no preparing: the Tools screen lists datacc only.
func TestToolImagesAreTheOnesToPrepare(t *testing.T) {
	m, eng := newTestManager(t)
	m.providers = Providers()
	list, err := m.ToolImages(context.Background())
	if err != nil || len(list) != 1 || list[0].Tool != "datacc" {
		t.Fatalf("%+v %v", list, err)
	}
	if err := m.PullImage(context.Background(), agentImage); err == nil || len(eng.pulls) != 0 {
		t.Fatal("Rıhtım Kafka was pulled from a registry")
	}
	if ups, err := m.CheckUpdates(context.Background()); err != nil || len(ups) != 1 {
		t.Fatalf("%+v %v", ups, err)
	}
}

// The chaos tests ask for the image alone, with no session; it is loaded once.
func TestAgentImage(t *testing.T) {
	eng := &fakeEngine{loads: agentTag("b")}
	m, err := NewManager(func() (Engine, error) { return eng, nil })
	if err != nil {
		t.Fatal(err)
	}
	m.agent = agentFS(t, "manifest.json", agentTag("b"))
	for range 2 {
		if ref, err := m.AgentImage(t.Context()); err != nil || ref != agentTag("b") {
			t.Fatal(ref, err)
		}
	}
	m.Engine = func() (Engine, error) { return nil, errors.New("no engine") }
	if _, err := m.AgentImage(t.Context()); err == nil {
		t.Fatal("an image without an engine")
	}
}
