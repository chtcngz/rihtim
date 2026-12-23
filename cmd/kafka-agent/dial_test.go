package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrokerDialer(t *testing.T) {
	refused := errors.New("refused")
	for _, c := range []struct{ own, addr, dialed string }{
		{"9092=kafka:19092", "localhost:9092", "kafka:19092"},
		{"9092=kafka:19092", "127.0.0.1:9092", "kafka:19092"},
		{"9092=kafka:19092", "host.docker.internal:9092", "kafka:19092"},
		{"9092=kafka:19092", "localhost:9094", "localhost:9094"}, // another broker: never the opened one
		{"9092=kafka:19092", "other:9092", "other:9092"},
		{"", "localhost:9092", "localhost:9092"},
	} {
		got := ""
		_, err := brokerDialer(c.own, nil, func(_ context.Context, _, addr string) (net.Conn, error) {
			got = addr
			return nil, refused
		})(context.Background(), "tcp", c.addr)
		if got != c.dialed || !errors.Is(err, refused) {
			t.Errorf("%+v: dialed %q, %v", c, got, err)
		}
		// What to change is told where the address is one a container cannot reach.
		if told := strings.Contains(err.Error(), "KAFKA_ADVERTISED_LISTENERS"); told != strings.HasPrefix(c.dialed, "localhost") {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// Over TLS the certificate is checked for the name the broker gives itself, not the container's.
func TestBrokerDialerTLS(t *testing.T) {
	s := httptest.NewTLSServer(nil)
	defer s.Close()
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate()) // for example.com and 127.0.0.1
	_, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
	}
	d := brokerDialer("9093=kafka:19093", &tls.Config{RootCAs: pool}, dial)
	for addr, ok := range map[string]bool{"127.0.0.1:9093": true, "example.com:" + port: true, "kafka:19093": false} {
		c, err := d(context.Background(), "tcp", addr)
		if (err == nil) != ok {
			t.Errorf("%s: %v", addr, err)
		}
		if c != nil {
			c.Close()
		}
	}
}
