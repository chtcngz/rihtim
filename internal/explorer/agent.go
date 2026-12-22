package explorer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (m *Manager) CloseKafkaAgents() {
	for _, s := range m.Sessions() {
		if s.Image == agentImage {
			go m.Close(s.ID)
		}
	}
}

// Verify the broker before exposing a ready session. Never forward the
// per-session secret across a redirect.
func verifyAgent(ctx context.Context, base string, auth [2]string) error {
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/cluster", nil)
	if err != nil {
		return err
	}
	req.Header.Set(auth[0], auth[1])
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		return nil
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	msg := strings.TrimSpace(string(data))
	if strings.Contains(strings.ToLower(msg), "authenticat") {
		return &LoginNeeded{Reason: "Kafka refused the login."}
	}
	return fmt.Errorf("Kafka metadata unavailable (%d): %s", resp.StatusCode, msg)
}

// The first-party image is loaded offline only, never pulled from a registry.
const agentImage = "rihtim.local/kafka-agent"

var agentRef = regexp.MustCompile(`^rihtim\.local/kafka-agent:[a-f0-9]{64}$`)

// The packager writes the manifest first so cache selection needs only a
// bounded read. Never run the fallback tag of a previous desktop release.
func bundledAgent(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("missing tools/kafka-agent.tar.gz: install the bundled agent or run go run ./tools/kafkaimage")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	var manifest []struct{ RepoTags []string }
	if err != nil || h.Name != "manifest.json" || h.Size > 8192 || json.NewDecoder(tr).Decode(&manifest) != nil || len(manifest) != 1 || len(manifest[0].RepoTags) != 1 || !agentRef.MatchString(manifest[0].RepoTags[0]) {
		return "", fmt.Errorf("invalid or outdated Kafka agent archive; rebuild with go run ./tools/kafkaimage")
	}
	return manifest[0].RepoTags[0], nil
}

// External listeners (e.g. Strimzi) must advertise endpoints reachable from
// the Docker bridge. Credentials only come from this explicit connection.
func manualBroker(l Login) (*ContainerConfig, error) {
	var addresses []string
	for _, address := range strings.Split(l.Bootstrap, ",") {
		address = strings.TrimSpace(address)
		h, port, err := net.SplitHostPort(address)
		n, e := strconv.ParseUint(port, 10, 16)
		if err != nil || h == "" || strings.ContainsAny(h, "/@?# \\") || e != nil || n == 0 || machineHost(h) && h != "host.docker.internal" {
			return nil, fmt.Errorf("use a broker host:port reachable from Docker, not localhost")
		}
		addresses = append(addresses, address)
	}
	if l.TLSPort != "" {
		return nil, fmt.Errorf("set the TLS port in the bootstrap address")
	}
	if (l.Cert == "") != (l.Key == "") || l.Cert != "" && l.CA == "" {
		return nil, fmt.Errorf("mTLS requires CA, client certificate and key")
	}
	env := []string{"KAFKA_BROKERS=" + strings.Join(addresses, ",")}
	if l.CA != "" {
		env = append(env, "RIHTIM_CA="+l.CA, "RIHTIM_CERT="+l.Cert, "RIHTIM_KEY="+l.Key)
	}
	if l.Username != "" {
		env = append(env, "KAFKA_SASL_ENABLED=true", "KAFKA_SASL_MECHANISM="+l.Mechanism, "KAFKA_SASL_USERNAME="+l.Username, "KAFKA_SASL_PASSWORD="+l.Password)
	}
	return &ContainerConfig{Env: env}, nil
}

type agentProvider struct{ login *Login }

func (agentProvider) Type() string                { return "kafka" }
func (agentProvider) Detect(t Target) bool        { return kafkaProvider{}.Detect(t) }
func (agentProvider) InternalPort() string        { return "8080" }
func (agentProvider) ImageSpec() (string, string) { return agentImage, "tools/kafka-agent.tar.gz" }
func (agentProvider) AuthToken(token string) ([]string, string) {
	return []string{"RIHTIM_TOKEN=" + token}, "X-Rihtim-Agent"
}
func (agentProvider) WithLogin(l Login) ExplorerProvider { return agentProvider{login: &l} }
func (p agentProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	login := p.login
	// Never fall back to another connection when the typed one is incomplete.
	if login != nil && login.Bootstrap == "" && login.TLSPort == "" && (login.CA != "" || login.Cert != "" || login.Key != "") {
		return nil, fmt.Errorf("enter the broker's TLS port to use the certificates")
	}
	if login != nil && login.Registry == "" && login.RegistryUser != "" {
		return nil, fmt.Errorf("enter the Schema Registry URL to use its login")
	}
	var cfg *ContainerConfig
	var err error
	if login != nil && login.Bootstrap != "" {
		cfg, err = manualBroker(*login)
	} else if login != nil && login.TLSPort != "" {
		host, e := hostOn(t, network)
		if e != nil {
			return nil, e
		}
		port, e := strconv.ParseUint(login.TLSPort, 10, 16)
		if e != nil || port == 0 || login.CA == "" {
			return nil, fmt.Errorf("TLS requires a broker port and trusted CA PEM")
		}
		if (login.Cert == "") != (login.Key == "") {
			return nil, fmt.Errorf("mTLS requires both certificate and key")
		}
		cfg = &ContainerConfig{Env: []string{"KAFKA_BROKERS=" + net.JoinHostPort(host, login.TLSPort), "RIHTIM_CA=" + login.CA, "RIHTIM_CERT=" + login.Cert, "RIHTIM_KEY=" + login.Key}}
		if login.Username != "" {
			cfg.Env = append(cfg.Env, "KAFKA_SASL_ENABLED=true", "KAFKA_SASL_MECHANISM="+login.Mechanism, "KAFKA_SASL_USERNAME="+login.Username, "KAFKA_SASL_PASSWORD="+login.Password)
		}
	} else {
		if login != nil && login.Username == "" {
			login = nil
		}
		cfg, err = (kafkaProvider{login: login}).BuildContainerConfig(t, network)
	}
	if err != nil {
		return nil, err
	}
	if p.login != nil && p.login.Registry != "" {
		u, e := url.Parse(p.login.Registry)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("invalid Schema Registry URL")
		}
		cfg.Env = append(cfg.Env, "RIHTIM_REGISTRY="+strings.TrimRight(u.String(), "/"))
		if p.login.RegistryUser != "" {
			cfg.Env = append(cfg.Env, "RIHTIM_REGISTRY_USER="+p.login.RegistryUser, "RIHTIM_REGISTRY_PASSWORD="+p.login.RegistryPassword)
		}
	}
	if p.login != nil && p.login.Manage {
		cfg.Env = append(cfg.Env, "RIHTIM_MANAGE=1")
	}
	cfg.Image = agentImage
	cfg.Env = append(cfg.Env, "GOMEMLIMIT=160MiB", "GOMAXPROCS=2")
	return cfg, nil
}
