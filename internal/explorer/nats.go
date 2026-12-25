package explorer

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/forward"
)

// NATS has no tool of its own to run beside it: NATS Studio is the window's (internal/natsstudio).
// Here is what it needs to connect by itself: which containers are a NATS, where the server listens
// and with which certificate, and a way to it where its port is not published.

const natsPort = 4222

// IsNATS tells whether a container, listed or inspected, runs a NATS server.
func IsNATS(t Target) bool {
	base := imageBase(t.Image)
	return base == "nats" || base == "nats-server" || exposes(t, natsPort)
}

// NATSServer is how a NATS server takes its clients.
type NATSServer struct {
	Port  int
	TLS   bool
	First bool              // the TLS handshake comes before anything else
	Cert  *x509.Certificate // its own, as its container holds it; nil: it could not be read
}

// NATSServer reads it from the server's command line, then its configuration file.
func (w Workspace) NATSServer() NATSServer {
	t := w.Target
	words := argWords(t)
	conf := map[string]any{}
	if file := expand(t, flagValue(words, "c", "config")); file != "" {
		conf = natsConfig(file, t.Env, func(f string) string { return w.read(t, f) })
	}
	s := NATSServer{Port: natsPort}
	_, listen := cutLast(natsText(conf, "listen"), ":")
	for _, v := range []string{w.shellValue(t, flagValue(words, "p", "port")), envOf(t, "NATS_CLIENT_PORT_NUMBER"), natsText(conf, "port"), listen} {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 1<<16 {
			s.Port = n
			break
		}
	}
	cert := w.shellValue(t, flagValue(words, "tlscert"))
	section, _ := conf["tls"].(map[string]any)
	if cert == "" {
		cert = natsText(section, "cert_file")
	}
	if s.TLS = cert != ""; !s.TLS {
		return s
	}
	first := strings.ToLower(natsText(section, "handshake_first", "first", "immediate"))
	s.First = first == "true" || first == "yes" || first == "on" // "auto" and a delay take the usual way too
	if block, _ := pem.Decode([]byte(w.read(t, cert))); block != nil && block.Type == "CERTIFICATE" {
		s.Cert, _ = x509.ParseCertificate(block.Bytes)
	}
	return s
}

func cutLast(s, sep string) (before, after string) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):]
	}
	return "", s
}

// Forward is a way to a container's port that is not published: a helper container on its network.
type Forward struct {
	Address string // the container's name and port
	addr    string // the helper's port on this computer
	secret  string
	once    sync.Once
	close   func()

	mu   sync.Mutex
	used bool
}

// forwardStart is how long the helper may take to listen.
const forwardStart = 10 * time.Second

// Connect opens a connection to the container's port.
func (f *Forward) Connect() (net.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wait := forwardStart
	if f.used {
		wait = 0
	}
	c, err := forward.Dial(f.addr, f.secret, wait)
	f.used = f.used || err == nil
	return c, err
}

// Close removes the helper.
func (f *Forward) Close() { f.once.Do(f.close) }

// Forward starts a helper that passes connections on to the port of a container. It is removed by
// Close, or with the sessions (CloseAll).
func (m *Manager) Forward(ctx context.Context, eng Engine, t Target, port int) (*Forward, error) {
	network, err := pickNetwork(t)
	if err != nil {
		return nil, err
	}
	host, err := hostOn(t, network)
	if err != nil {
		return nil, err
	}
	image, err := m.AgentImage(ctx)
	if err != nil {
		return nil, err
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	f := &Forward{Address: net.JoinHostPort(t.Name, strconv.Itoa(port)), secret: randomHex(24)}
	helper, err := eng.RunHelper(ctx, docker.HelperSpec{
		Name:     "rihtim-explorer-nats-" + randomHex(6),
		Image:    image,
		Env:      []string{"RIHTIM_TOKEN=" + f.secret, "GOMEMLIMIT=48MiB"},
		Cmd:      []string{"forward", target},
		Network:  network,
		Port:     "8080",
		Memory:   64 << 20,
		NanoCPUs: 1_000_000_000,
		Labels: map[string]string{
			"com.rihtim.explorer.type":   "nats",
			"com.rihtim.explorer.target": t.ID,
			ownerLabel:                   thisOwner(),
		},
	})
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.forwards == nil {
		m.forwards = map[*Forward]bool{}
	}
	m.forwards[f] = true
	m.mu.Unlock()
	f.close = func() {
		eng.RemoveHelper(context.Background(), helper)
		m.mu.Lock()
		delete(m.forwards, f)
		m.mu.Unlock()
	}
	hostPort, err := eng.HelperHostPort(ctx, helper, "8080")
	if err != nil {
		f.Close()
		return nil, err
	}
	f.addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(hostPort))
	return f, nil
}
