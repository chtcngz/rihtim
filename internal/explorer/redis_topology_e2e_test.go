//go:build e2e

package explorer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Host and container ports match so advertised addresses also work on
// Docker Desktop without a hosts-file change.
func TestRedisTopologyE2E(t *testing.T) {
	for _, mode := range []string{"tls", "cluster", "sentinel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			run := func(args ...string) string {
				b, e := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
				if e != nil {
					t.Fatalf("%s %v %s", args[0], e, b)
				}
				return strings.TrimSpace(string(b))
			}
			free := func() string {
				l, e := net.Listen("tcp", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				defer l.Close()
				return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
			}
			p := free()
			sp := free()
			addr := "127.0.0.1:" + p
			cfg := RedisEndpoint{Mode: mode, Address: addr, Password: "test-only"}
			args := []string{"run", "--pull=never", "-d", "-p", addr + ":" + p}
			if mode == "sentinel" {
				args = append(args, "-p", "127.0.0.1:"+sp+":"+sp)
			}
			args = append(args, redisTestImage(), "sleep", "90")
			id := run(args...)
			if !containerIDPattern.MatchString(id) {
				t.Fatal(id)
			}
			defer run("rm", "-fv", id)
			server := []string{"exec", id, "redis-server", "--daemonize", "yes", "--port", p, "--requirepass", cfg.Password, "--logfile", "/tmp/server.log"}
			if mode == "cluster" {
				server = append(server, "--cluster-enabled", "yes", "--cluster-announce-ip", "127.0.0.1", "--cluster-port", "16379", "--cluster-announce-port", p)
				server = append(server, redisTestCluster()...)
			}
			if mode == "tls" {
				cfg.Mode = "standalone"
				cfg.TLS = true
				fixture := httptest.NewTLSServer(nil)
				cert := fixture.TLS.Certificates[0]
				fixture.Close()
				der, e := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
				if e != nil {
					t.Fatal(e)
				}
				cfg.CA = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
				key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
				if _, e = tls.X509KeyPair([]byte(cfg.CA), []byte(key)); e != nil {
					t.Fatal(e)
				}
				root := t.TempDir()
				for name, data := range map[string]string{"cert.pem": cfg.CA, "key.pem": key} {
					file := filepath.Join(root, name)
					if err := os.WriteFile(file, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
					run("cp", file, id+":/tmp/"+name)
				}
				server = append(server, "--port", "0", "--tls-port", p, "--tls-cert-file", "/tmp/cert.pem", "--tls-key-file", "/tmp/key.pem", "--tls-ca-cert-file", "/tmp/cert.pem", "--tls-auth-clients", "no")
			}
			run(server...)
			time.Sleep(350 * time.Millisecond)
			if mode == "cluster" {
				result := run("exec", id, "redis-cli", "-p", p, "--no-auth-warning", "-a", "test-only", "cluster", "addslotsrange", "0", "16383")
				if result != "OK" {
					t.Fatal(result)
				}
				// The node refuses writes until it has seen its slots for a while.
				for !strings.Contains(run("exec", id, "redis-cli", "-p", p, "--no-auth-warning", "-a", "test-only", "cluster", "info"), "cluster_state:ok") {
					time.Sleep(50 * time.Millisecond)
				}
			}
			if mode == "sentinel" {
				cfg.Master = "fixture"
				cfg.Address = "127.0.0.1:" + sp
				cfg.SentinelPassword = "sentinel-test"
				conf := "port " + sp + "\nrequirepass sentinel-test\nsentinel monitor fixture 127.0.0.1 " + p + " 1\nsentinel auth-pass fixture test-only\n"
				file := filepath.Join(t.TempDir(), "sentinel.conf")
				if e := os.WriteFile(file, []byte(conf), 0600); e != nil {
					t.Fatal(e)
				}
				run("cp", file, id+":/tmp/sentinel.conf")
				run("exec", id, "redis-server", "/tmp/sentinel.conf", "--daemonize", "yes", "--sentinel")
				time.Sleep(350 * time.Millisecond)
			}
			if mode == "tls" {
				bad := cfg
				bad.CA = ""
				if d, e := bad.Connect(ctx); e == nil {
					d.Close()
					t.Fatal("untrusted certificate accepted")
				}
			} else {
				nodes, e := cfg.Nodes(ctx)
				if e != nil || len(nodes) != 1 || nodes[0] != addr {
					t.Fatalf("nodes %v %v", nodes, e)
				}
				cfg.Node = nodes[0]
			}
			d, e := cfg.Connect(ctx)
			if e != nil {
				t.Fatal(e, run("exec", id, "tail", "-4", "/tmp/server.log"))
			}
			defer d.Close()
			q := RedisQuery{Cursor: "0", Pattern: "*"}
			page, e := d.Read(ctx, q)
			if e != nil {
				t.Fatal(e)
			}
			snap, ok := Snapshot(q, page)
			if !ok {
				t.Fatal("no snapshot")
			}
			if e := d.Apply(ctx, snap, RedisChange{Action: "create", Key: "key", Value: "value"}); e != nil {
				t.Fatal(e)
			}
			key := "a2V5"
			q.Key = &key
			page, e = d.Read(ctx, q)
			if e != nil || len(page.Items) != 1 || page.Items[0] != "dmFsdWU=" {
				t.Fatal(page, e)
			}
			if mode == "cluster" {
				q.DB = 1
				if _, e = d.Read(ctx, q); e == nil {
					t.Fatal("cluster DB 1 accepted")
				}
			}
		})
	}
}
