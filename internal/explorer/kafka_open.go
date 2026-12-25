package explorer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Opening a Kafka in datacc: the settings it is given, and whether it reaches the cluster.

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
		env = append(env, "KAFKA_TLS=true", "KAFKA_TLS_CA="+l.CA, "KAFKA_TLS_CERT="+l.Cert, "KAFKA_TLS_KEY="+l.Key)
	}
	if l.Username != "" {
		env = append(env, saslEnv(l.Mechanism, l.Username, l.Password)...)
	}
	return &ContainerConfig{Env: env}, nil
}

// kafkaProvider opens a Kafka: its login is one the developer typed (WithLogin), with the other
// connection settings.
type kafkaProvider struct {
	dataccBase
	login *Login
}

func (kafkaProvider) Type() string                       { return "kafka" }
func (kafkaProvider) WithLogin(l Login) ExplorerProvider { return kafkaProvider{login: &l} }

// withCredential is the provider with a login found, and the other settings as they were chosen.
func (p kafkaProvider) withCredential(c Credential) kafkaProvider {
	l := Login{}
	if p.login != nil {
		l = *p.login
	}
	l.Username, l.Password, l.Mechanism = c.User, c.Password, c.Mechanism
	return kafkaProvider{login: &l}
}
func (p kafkaProvider) BuildContainerConfig(t Target, network string) (*ContainerConfig, error) {
	login := p.login
	// Never fall back to another connection when the typed one is incomplete.
	if login != nil && login.Bootstrap == "" && login.TLSPort == "" && (login.CA != "" || login.Cert != "" || login.Key != "") {
		return nil, fmt.Errorf("enter the broker's TLS port to use the certificates")
	}
	if login != nil && login.Registry == "" && (login.RegistryUser != "" || login.RegistryCA != "") {
		return nil, fmt.Errorf("enter the Schema Registry URL to use its login and certificate")
	}
	if login != nil && login.RegistryCA != "" && !strings.HasPrefix(strings.ToLower(login.Registry), "https://") {
		return nil, fmt.Errorf("a CA certificate needs an https Schema Registry URL")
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
		cfg = &ContainerConfig{Env: append(brokerEnv(t, host, login.TLSPort), "KAFKA_TLS=true", "KAFKA_TLS_CA="+login.CA, "KAFKA_TLS_CERT="+login.Cert, "KAFKA_TLS_KEY="+login.Key)}
		if login.Username != "" {
			cfg.Env = append(cfg.Env, saslEnv(login.Mechanism, login.Username, login.Password)...)
		}
	} else {
		if login != nil && login.Username == "" {
			login = nil
		}
		var env []string
		env, err = kafkaEnv(t, network, login)
		cfg = &ContainerConfig{Env: env}
	}
	if err != nil {
		return nil, err
	}
	if p.login != nil && p.login.Registry != "" {
		u, e := url.Parse(p.login.Registry)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("invalid Schema Registry URL")
		}
		cfg.Env = append(cfg.Env, "KAFKA_REGISTRY_URL="+strings.TrimRight(u.String(), "/"))
		if p.login.RegistryUser != "" {
			cfg.Env = append(cfg.Env, "KAFKA_REGISTRY_USERNAME="+p.login.RegistryUser, "KAFKA_REGISTRY_PASSWORD="+p.login.RegistryPassword)
		}
	}
	if p.login != nil && p.login.RegistryCA != "" {
		cfg.Env = append(cfg.Env, "KAFKA_REGISTRY_CA="+p.login.RegistryCA)
	}
	if p.login != nil && p.login.Manage {
		cfg.Env = append(cfg.Env, "KAFKA_MANAGE=true")
	}
	cfg.Image = dataccImage
	cfg.Env = append(cfg.Env, startWith("kafka"))
	return cfg, nil
}

// brokerWait is how long a broker whose container just started is waited for.
const brokerWait = 25 * time.Second

// Verify asks datacc for the cluster before the session is shown. A broker still starting is
// waited for; a refused login, a certificate problem or a connection typed by hand is a definite
// answer. The session's secret is never forwarded across a redirect.
func (p kafkaProvider) Verify(ctx context.Context, base string, auth [2]string) error {
	typed := p.login != nil && (p.login.Bootstrap != "" || p.login.TLSPort != "" || p.login.Registry != "")
	deadline := time.Now().Add(brokerWait)
	for {
		err := askCluster(ctx, base, auth)
		var need *LoginNeeded
		if err == nil || errors.As(err, &need) {
			return err
		}
		if typed {
			return fmt.Errorf("check the connection settings: %w", err)
		}
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "x509") || strings.Contains(low, "certificate") || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func askCluster(ctx context.Context, base string, auth [2]string) error {
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/kafka/cluster", nil)
	if err != nil {
		return err
	}
	req.Header.Set(auth[0], auth[1])
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	msg := strings.TrimSpace(string(data))
	if strings.Contains(msg, "UNSUPPORTED_SASL_MECHANISM") {
		return &LoginNeeded{Reason: "Kafka does not take this SASL mechanism."}
	}
	if strings.Contains(strings.ToLower(msg), "authenticat") {
		return &LoginNeeded{Reason: "Kafka refused the login."}
	}
	return fmt.Errorf("Kafka metadata unavailable (%d): %s", resp.StatusCode, msg)
}
