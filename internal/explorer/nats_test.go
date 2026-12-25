package explorer

import (
	"encoding/pem"
	"net/http/httptest"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

// A NATS is told by its image or its port, published or not; it opens in no tool of the explorers.
func TestDetectNATS(t *testing.T) {
	m, _ := newTestManager(t)
	port := func(n int) []docker.Port { return []docker.Port{{Protocol: "tcp", Private: n}} }
	cases := map[string]struct {
		c    docker.Container
		want string
	}{
		"official":       {docker.Container{Image: "nats:2.12-alpine"}, "nats"},
		"registry":       {docker.Container{Image: "registry.local:5000/infra/nats-server@sha256:ab"}, "nats"},
		"own image":      {docker.Container{Image: "shop/bus", Ports: port(4222)}, "nats"},
		"its exporter":   {docker.Container{Image: "natsio/prometheus-nats-exporter", Ports: port(7777)}, ""},
		"its tools":      {docker.Container{Image: "natsio/nats-box"}, ""},
		"another's port": {docker.Container{Image: "postgres:16", Ports: port(5432)}, "postgres"},
	}
	for name, c := range cases {
		if got := m.Detect(c.c); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestNATSServer(t *testing.T) {
	tool := httptest.NewTLSServer(nil)
	defer tool.Close()
	cert := pemOf(tool.Certificate().Raw)
	conf := func(text string, cmd ...string) Workspace {
		return workspaceOf(map[string]string{"nats-id:/etc/n.conf": text, "nats-id:/certs/s.pem": cert},
			service("nats", "nats:2", map[string]string{"P": "4333"}, append([]string{"nats-server", "-c", "/etc/n.conf"}, cmd...)...))
	}
	cases := map[string]struct {
		w          Workspace
		port       int
		tls, first bool
		cert       bool
	}{
		"no settings":   {workspaceOf(nil, service("nats", "nats:2", nil)), 4222, false, false, false},
		"file":          {conf("port: 4223\nhttp: 8222\ncluster { port: 6222 }"), 4223, false, false, false},
		"listen":        {conf(`listen: "0.0.0.0:4224"`), 4224, false, false, false},
		"listen a port": {conf("listen: 4225"), 4225, false, false, false},
		"flag first":    {conf("port: 4223", "-p", "4226"), 4226, false, false, false},
		"variable":      {conf("port: $P"), 4333, false, false, false},
		"not a port":    {conf("port: 99999"), 4222, false, false, false},
		"bitnami":       {workspaceOf(nil, service("nats", "bitnami/nats:2", map[string]string{"NATS_CLIENT_PORT_NUMBER": "4555"})), 4555, false, false, false},
		"tls":           {conf(`tls { cert_file: "/certs/s.pem", key_file: "/certs/s.key" }`), 4222, true, false, true},
		"tls first":     {conf(`tls { cert_file: "/certs/s.pem", handshake_first: true }`), 4222, true, true, true},
		"tls auto":      {conf(`tls { cert_file: "/certs/s.pem", handshake_first: auto }`), 4222, true, false, true},
		"tls flags":     {conf("", "--tls", "--tlscert=/certs/s.pem", "--tlskey=/certs/s.key"), 4222, true, false, true},
		"no such file":  {conf(`tls { cert_file: "/certs/gone.pem" }`), 4222, true, false, false},
		"routes' tls":   {conf(`cluster { tls { cert_file: "/certs/s.pem" } }`), 4222, false, false, false},
	}
	for name, c := range cases {
		got := c.w.NATSServer()
		if got.Port != c.port || got.TLS != c.tls || got.First != c.first || (got.Cert != nil) != c.cert {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func pemOf(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
