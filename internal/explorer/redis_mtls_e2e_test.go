//go:build e2e

package explorer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real servers with tls-auth-clients yes and no plain text port.
func TestRedisClientCertificateE2E(t *testing.T) {
	for _, mode := range []string{"standalone", "cluster", "sentinel"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			serverCA, clientCA := newTestCA(t, nil), newTestCA(t, nil)
			r := startRedisNodes(t, 2)
			cert, key := serverCA.issue(time.Now().Add(12 * time.Hour))
			// The node's own outgoing links (Sentinel, cluster bus) present
			// a client certificate, and verify a server one.
			ownCert, ownKey := clientCA.issue(time.Now().Add(12 * time.Hour))
			dir := t.TempDir()
			for name, data := range map[string]string{"s.crt": cert, "s.key": key, "c.crt": ownCert, "c.key": ownKey, "ca.crt": serverCA.pem + clientCA.pem} {
				file := filepath.Join(dir, name)
				if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
				r.docker("cp", file, r.id+":/tmp/"+name)
			}
			tlsArgs := []string{"--port", "0", "--tls-cert-file", "/tmp/s.crt", "--tls-key-file", "/tmp/s.key",
				"--tls-client-cert-file", "/tmp/c.crt", "--tls-client-key-file", "/tmp/c.key", "--tls-ca-cert-file", "/tmp/ca.crt", "--tls-auth-clients", "yes", "--tls-replication", "yes"}
			cli := func(node int, args ...string) string {
				t.Helper()
				return r.cli(node, append([]string{"--tls", "--cacert", "/tmp/ca.crt", "--cert", "/tmp/c.crt", "--key", "/tmp/c.key"}, args...)...)
			}
			server := append([]string{"--tls-port", r.ports[0]}, tlsArgs...)
			if mode == "cluster" {
				server = append(server, "--cluster-enabled", "yes", "--tls-cluster", "yes", "--cluster-config-file", "/tmp/nodes", "--cluster-port", "16380", "--cluster-announce-ip", "127.0.0.1")
			}
			r.server(server...)
			time.Sleep(300 * time.Millisecond)
			cfg := RedisEndpoint{Mode: mode, Address: "127.0.0.1:" + r.ports[0], TLS: true}
			switch mode {
			case "cluster":
				if out := cli(0, "CLUSTER", "ADDSLOTSRANGE", "0", "16383"); out != "OK" {
					t.Fatal(out)
				}
				r.until("cluster", func() bool { return strings.Contains(cli(0, "CLUSTER", "INFO"), "cluster_state:ok") })
			case "sentinel":
				conf := filepath.Join(dir, "s.conf")
				if err := os.WriteFile(conf, []byte("protected-mode no\nsentinel monitor fixture 127.0.0.1 "+r.ports[0]+" 1\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				r.docker("cp", conf, r.id+":/tmp/s.conf")
				r.docker(append([]string{"exec", r.id, "redis-server", "/tmp/s.conf", "--sentinel", "--daemonize", "yes", "--tls-port", r.ports[1]}, tlsArgs...)...)
				time.Sleep(300 * time.Millisecond)
				cfg.Address, cfg.Master = "127.0.0.1:"+r.ports[1], "fixture"
			}
			cfg.Node = "127.0.0.1:" + r.ports[0]

			for _, c := range mtlsCases(t, serverCA, clientCA) {
				cfg := cfg
				cfg.CA, cfg.Cert, cfg.Key = c.ca, c.cert, c.key
				if !c.ok {
					if d, err := cfg.Connect(r.ctx); !errors.Is(err, errRedisConnect) {
						if err == nil {
							d.Close()
						}
						t.Errorf("%s: not refused: %v", c.name, err)
					}
					continue
				}
				nodes, err := cfg.Nodes(r.ctx)
				if err != nil || len(nodes) != 1 || nodes[0] != cfg.Node {
					t.Fatal(c.name, nodes, err)
				}
				d := r.connect(cfg)
				if err := d.Apply(r.ctx, r.snapshot(d, ""), RedisChange{Action: "create", Key: "key", Value: "value"}); err != nil {
					t.Fatal(c.name, err)
				}
				if v := cli(0, "GET", "key"); v != "value" {
					t.Fatal(c.name, v)
				}
				if err := d.Apply(r.ctx, r.snapshot(d, "key"), RedisChange{Action: "delete", Key: "key"}); err != nil {
					t.Fatal(c.name, err)
				}
				testRedisPubSub(t, nil, Target{}, d)
			}
			if n := cli(0, "DBSIZE"); n != "0" {
				t.Error("unexpected keys:", n)
			}
		})
	}
}
