package explorer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testCA struct {
	t    *testing.T
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newTestCA(t *testing.T, parent *testCA) *testCA {
	t.Helper()
	ca := &testCA{t: t}
	var err error
	if ca.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: serial(t), Subject: pkix.Name{CommonName: "rihtim test CA " + serial(t).String()},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	signer, key := tpl, ca.key
	if parent != nil {
		signer, key = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, signer, &ca.key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if ca.cert, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	ca.pem = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return ca
}

func serial(t *testing.T) *big.Int {
	n, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// issue returns a leaf for 127.0.0.1, usable by a server and a client.
func (ca *testCA) issue(expires time.Time) (cert, key string) {
	ca.t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		ca.t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: serial(ca.t), Subject: pkix.Name{CommonName: "rihtim test"},
		NotBefore: time.Now().Add(-12 * time.Hour), NotAfter: expires, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &k.PublicKey, ca.key)
	if err != nil {
		ca.t.Fatal(err)
	}
	kd, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		ca.t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd}))
}

type mtlsCase struct {
	name          string
	ca, cert, key string
	ok            bool
}

// mtlsCases lists what a server trusting clientCA must accept and refuse.
func mtlsCases(t *testing.T, serverCA, clientCA *testCA) []mtlsCase {
	valid := time.Now().Add(12 * time.Hour)
	cert, key := clientCA.issue(valid)
	_, otherKey := clientCA.issue(valid)
	foreign, foreignKey := newTestCA(t, nil).issue(valid)
	expired, expiredKey := clientCA.issue(time.Now().Add(-time.Hour))
	middle := newTestCA(t, clientCA)
	chained, chainedKey := middle.issue(valid)
	return []mtlsCase{
		{"valid", serverCA.pem, cert, key, true},
		{"intermediate chain", serverCA.pem, chained + middle.pem, chainedKey, true},
		{"incomplete chain", serverCA.pem, chained, chainedKey, false},
		{"no certificate", serverCA.pem, "", "", false},
		{"certificate without key", serverCA.pem, cert, "", false},
		{"key without certificate", serverCA.pem, "", key, false},
		{"key of another certificate", serverCA.pem, cert, otherKey, false},
		{"another CA", serverCA.pem, foreign, foreignKey, false},
		{"expired", serverCA.pem, expired, expiredKey, false},
		{"untrusted server", clientCA.pem, cert, key, false},
	}
}

// A refused client must not get a single command, and so no password, through.
func TestRedisClientCertificate(t *testing.T) {
	serverCA, clientCA := newTestCA(t, nil), newTestCA(t, nil)
	cert, key := serverCA.issue(time.Now().Add(12 * time.Hour))
	pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(clientCA.cert)
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		var commands atomic.Int32
		l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: version, MaxVersion: version})
		if err != nil {
			t.Fatal(err)
		}
		addr := respServe(t, l, func(a []string) string {
			commands.Add(1)
			switch strings.ToUpper(a[0]) {
			case "INFO":
				return bulk("run_id:" + strings.Repeat("a", 40) + "\r\nredis_mode:standalone\r\n")
			case "AUTH":
				return "+OK\r\n"
			}
			return "-ERR unknown command\r\n"
		})
		for _, c := range mtlsCases(t, serverCA, clientCA) {
			t.Run(tls.VersionName(version)+"/"+c.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				commands.Store(0)
				d, err := RedisEndpoint{Mode: "standalone", Address: addr, Password: "secret-value", TLS: true, CA: c.ca, Cert: c.cert, Key: c.key}.Connect(ctx)
				if err == nil {
					d.Close()
				}
				if c.ok {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				// The fixed error cannot carry key material or a password.
				if !errors.Is(err, errRedisConnect) {
					t.Fatal("not refused:", err)
				}
				if n := commands.Load(); n != 0 {
					t.Fatalf("%d commands reached the server", n)
				}
			})
		}
	}
	// Certificates without TLS would silently connect in plain text.
	cert, key = clientCA.issue(time.Now().Add(time.Hour))
	if _, err := (RedisEndpoint{Address: "127.0.0.1:1", Cert: cert, Key: key}).client("127.0.0.1:1", false); !errors.Is(err, errRedisConnect) {
		t.Fatal("client certificate accepted without TLS", err)
	}
}
