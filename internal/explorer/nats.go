package explorer

import (
	"crypto/x509"
	"encoding/pem"
	"strconv"
	"strings"
)

// What a NATS' container says of itself: whether it is one, where the server listens and with which
// certificate. datacc (nats_open.go) connects with it.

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
