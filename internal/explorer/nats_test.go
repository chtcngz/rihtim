package explorer

import (
	"bufio"
	"context"
	"encoding/pem"
	"fmt"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/forward"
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

// The helper joins the service's network, passes on to its port alone, and goes once it is not needed.
func TestForward(t *testing.T) {
	m, eng := newTestManager(t)
	eng.loads = agentTag("b")
	m.agent = agentFS(t, "manifest.json", agentTag("b"))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	eng.tool = &httptest.Server{URL: "http://" + ln.Addr().String()}
	target := service("nats", "nats:2", nil)
	f, err := m.Forward(context.Background(), eng, target, 4223)
	if err != nil {
		t.Fatal(err)
	}
	spec := eng.specs[0]
	if spec.Image != agentTag("b") || spec.Network != "shop_default" || !slices.Equal(spec.Cmd, []string{"forward", "shop-nats-1:4223"}) ||
		spec.Labels[ownerLabel] == "" || spec.Memory == 0 || f.Address != "shop-nats-1:4223" {
		t.Fatalf("%+v %q", spec, f.Address)
	}
	back, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	go func() {
		for {
			c, err := back.Accept()
			if err != nil {
				return
			}
			fmt.Fprintln(c, "INFO")
			c.Close()
		}
	}()
	secret, _ := strings.CutPrefix(spec.Env[0], "RIHTIM_TOKEN=")
	go forward.Serve(ln, secret, back.Addr().String())
	for range 2 {
		c, err := f.Connect()
		if err != nil {
			t.Fatal(err)
		}
		if line, _ := bufio.NewReader(c).ReadString('\n'); line != "INFO\n" {
			t.Fatalf("%q", line)
		}
		c.Close()
	}
	f.Close()
	f.Close()
	if !slices.Equal(eng.removed, []string{"helper-1"}) || len(m.forwards) != 0 {
		t.Fatal(eng.removed, len(m.forwards))
	}

	// One left open goes with the sessions.
	if _, err = m.Forward(context.Background(), eng, target, 4222); err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	if len(eng.running) != 0 {
		t.Fatal("left running", eng.running)
	}

	target.NetworkMode = "host"
	if _, err = m.Forward(context.Background(), eng, target, 4222); err == nil || len(eng.specs) != 2 {
		t.Fatal("a helper for the host's network")
	}
}

func pemOf(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
