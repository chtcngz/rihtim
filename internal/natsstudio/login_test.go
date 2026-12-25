package natsstudio

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nkeys"
)

func TestClientCertificate(t *testing.T) {
	dir := t.TempDir()
	issue := func(name string) {
		t.Helper()
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
		der, e := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			t.Fatal(e)
		}
		for ext, b := range map[string]*pem.Block{".pem": {Type: "CERTIFICATE", Bytes: der}, ".key": {Type: "PRIVATE KEY", Bytes: raw}} {
			if e := os.WriteFile(filepath.Join(dir, name+ext), pem.EncodeToMemory(b), 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	for _, name := range []string{"server", "client", "stranger"} {
		issue(name)
	}
	conf := `tls {cert_file:"/test/server.pem", key_file:"/test/server.key", ca_file:"/test/client.pem", verify:true}
jetstream {store_dir:"/tmp/store"}
`
	if e := os.WriteFile(filepath.Join(dir, "nats.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	port := testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: port, TLS: true, CA: filepath.Join(dir, "server.pem")}
	p.Cert, p.Key = filepath.Join(dir, "client.pem"), filepath.Join(dir, "client.key")
	s, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if r, e := m.Run(s.ID, Command{Op: "streams"}); e != nil || r.Inventory.Status != "ok" {
		t.Fatal(e)
	}
	p.Cert, p.Key = filepath.Join(dir, "stranger.pem"), filepath.Join(dir, "stranger.key")
	if _, e = m.Open(context.Background(), p); e == nil {
		t.Fatal("unknown client certificate accepted")
	}
	p.Cert, p.Key = "", ""
	if _, e = m.Open(context.Background(), p); e == nil {
		t.Fatal("missing client certificate accepted")
	}
}

// A server whose certificate no authority signed for this address, on a port this computer reaches only
// through Via: its own certificate alone is trusted, and the way is closed with the session.
func TestPinnedCertificateVia(t *testing.T) {
	dir := t.TempDir()
	issue := func() (*x509.Certificate, []byte) {
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "nats"}, DNSNames: []string{"nats"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		der, e := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := x509.MarshalPKCS8PrivateKey(key)
		cert, _ = x509.ParseCertificate(der)
		return cert, append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})...)
	}
	own, both := issue()
	other, _ := issue()
	if e := os.WriteFile(filepath.Join(dir, "s.pem"), both, 0600); e != nil {
		t.Fatal(e)
	}
	port := testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"--tls", "--tlscert=/test/s.pem", "--tlskey=/test/s.pem"})
	closed := make(chan bool, 2)
	via := &Via{Address: "shop-nats-1:4222", Close: func() { closed <- true }, Connect: func() (net.Conn, error) {
		return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}}
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: 1, TLS: true, Pinned: other, Via: via}
	if _, e := m.Open(context.Background(), p); e == nil {
		t.Fatal("another certificate was trusted")
	}
	p.Pinned = nil
	if _, e := m.Open(context.Background(), p); e == nil {
		t.Fatal("a certificate for another name was trusted")
	}
	p.Pinned = own
	c, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if c.Address != "shop-nats-1:4222" || len(closed) != 0 {
		t.Fatal(c.Address, len(closed))
	}
	m.Close(c.ID)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the way was left open")
	}
}

// An operator-mode server with accounts and a user signed in the test.
func TestCredentialsFile(t *testing.T) {
	pair := func(create func() (nkeys.KeyPair, error)) (nkeys.KeyPair, string) {
		t.Helper()
		k, e := create()
		if e != nil {
			t.Fatal(e)
		}
		pub, e := k.PublicKey()
		if e != nil {
			t.Fatal(e)
		}
		return k, pub
	}
	sign := func(by nkeys.KeyPair, issuer, sub, name string, claims map[string]any) string {
		t.Helper()
		claims["version"] = 2
		body, e := json.Marshal(map[string]any{"jti": name, "iat": time.Now().Unix(), "iss": issuer, "sub": sub, "name": name, "nats": claims})
		if e != nil {
			t.Fatal(e)
		}
		enc := base64.RawURLEncoding
		head := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ed25519-nkey"}`)) + "." + enc.EncodeToString(body)
		sig, e := by.Sign([]byte(head))
		if e != nil {
			t.Fatal(e)
		}
		return head + "." + enc.EncodeToString(sig)
	}
	op, opPub := pair(nkeys.CreateOperator)
	_, sysPub := pair(nkeys.CreateAccount)
	acc, accPub := pair(nkeys.CreateAccount)
	user, userPub := pair(nkeys.CreateUser)
	account := func(js int) map[string]any {
		return map[string]any{"type": "account", "limits": map[string]any{"subs": -1, "data": -1, "payload": -1, "imports": -1, "exports": -1, "wildcards": true, "conn": -1, "leaf": -1, "mem_storage": js, "disk_storage": js, "streams": js, "consumer": js}}
	}
	conf := fmt.Sprintf(`operator: %s
system_account: %s
resolver: MEMORY
resolver_preload: {
 %s: %s
 %s: %s
}
jetstream {store_dir:"/tmp/store"}
`, sign(op, opPub, opPub, "op", map[string]any{"type": "operator"}), sysPub,
		sysPub, sign(op, opPub, sysPub, "SYS", account(0)), accPub, sign(op, opPub, accPub, "APP", account(-1)))
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "nats.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	creds := func(name string, k nkeys.KeyPair) string {
		t.Helper()
		seed, e := k.Seed()
		if e != nil {
			t.Fatal(e)
		}
		token := sign(acc, accPub, userPub, "user", map[string]any{"type": "user", "pub": map[string]any{}, "sub": map[string]any{}, "subs": -1, "data": -1, "payload": -1})
		path := filepath.Join(dir, name)
		text := fmt.Sprintf("-----BEGIN NATS USER JWT-----\n%s\n------END NATS USER JWT------\n\n-----BEGIN USER NKEY SEED-----\n%s\n------END USER NKEY SEED------\n", token, seed)
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		return path
	}
	port := testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: port, Creds: creds("good.creds", user), Write: true}
	s, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if s.Account != accPub || !s.Write {
		t.Fatal("account not identified", s.Account, s.Write)
	}
	if r, e := m.Run(s.ID, Command{Op: "streams"}); e != nil || r.Inventory.Status != "ok" {
		t.Fatal(e)
	}
	other, _ := pair(nkeys.CreateUser)
	p.Creds = creds("bad.creds", other)
	if _, e = m.Open(context.Background(), p); e == nil || e.Error() != "auth" {
		t.Fatal("wrong seed", e)
	}
	p.Creds = filepath.Join(dir, "absent.creds")
	if _, e = m.Open(context.Background(), p); e == nil {
		t.Fatal("missing credentials file accepted")
	}
}
