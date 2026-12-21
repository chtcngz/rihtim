package certgen

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func makeCA(t *testing.T, ec bool, years int) (string, string) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root", Organization: []string{"Rıhtım"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(years, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	var keyPEM []byte
	var der []byte
	var err error
	if ec {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
		b, _ := x509.MarshalPKCS8PrivateKey(k)
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b})
	} else {
		k, _ := rsa.GenerateKey(rand.Reader, 2048)
		der, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(keyPEM)
}

func TestIssue(t *testing.T) {
	for _, ec := range []bool{false, true} {
		caCert, caKey := makeCA(t, ec, 10)
		res, err := Issue(Request{
			CACert: caCert, CAKey: caKey,
			CommonName: "api.local", SANs: SplitSANs("api.local, DNS:*.api.local\n127.0.0.1 IP:::1 ops@example.com"),
			Organization: "Acme", OrganizationalUnit: "Dev", Country: "tr", Province: "İstanbul", Locality: "Kadıköy",
			Days: 365,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(res.Cert, "-----BEGIN CERTIFICATE-----") {
			t.Fatalf("cert: %q", res.Cert[:40])
		}
		if !strings.HasPrefix(res.Key, "-----BEGIN RSA PRIVATE KEY-----") {
			t.Fatalf("key: %q", res.Key[:40])
		}
		leaf, err := ParseCert(res.Cert)
		if err != nil {
			t.Fatal(err)
		}
		root, _ := ParseCert(caCert)
		pool := x509.NewCertPool()
		pool.AddCert(root)
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "x.api.local"}); err != nil {
			t.Fatalf("verify: %v", err)
		}
		if len(leaf.IPAddresses) != 2 || len(leaf.EmailAddresses) != 1 || len(leaf.DNSNames) != 2 {
			t.Fatalf("sans: %v %v %v", leaf.DNSNames, leaf.IPAddresses, leaf.EmailAddresses)
		}
		s := leaf.Subject
		if s.CommonName != "api.local" || s.Organization[0] != "Acme" || s.OrganizationalUnit[0] != "Dev" || s.Country[0] != "TR" || s.Province[0] != "İstanbul" || s.Locality[0] != "Kadıköy" {
			t.Fatalf("subject: %v", s)
		}
		if d := leaf.NotAfter.Sub(time.Now()); d < 364*24*time.Hour || d > 366*24*time.Hour {
			t.Fatalf("validity: %v", d)
		}
		k, err := ParseKey(res.Key)
		if err != nil || !samePublic(leaf.PublicKey, k.Public()) {
			t.Fatalf("key does not match: %v", err)
		}
		if len(res.Warnings) != 0 {
			t.Fatalf("warnings: %v", res.Warnings)
		}
	}
}

func TestIssueCNOnlyAndChain(t *testing.T) {
	caCert, caKey := makeCA(t, false, 1)
	res, err := Issue(Request{CACert: caCert, CAKey: caKey, CommonName: "db.local", Days: 800, Chain: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(res.Cert, "BEGIN CERTIFICATE") != 2 {
		t.Fatal("chain not appended")
	}
	if len(res.SANs) != 1 || res.SANs[0] != "db.local" || len(res.Warnings) != 2 {
		t.Fatalf("sans %v warnings %v", res.SANs, res.Warnings)
	}
}

func TestIssueErrors(t *testing.T) {
	caCert, caKey := makeCA(t, false, 1)
	_, otherKey := makeCA(t, false, 1)
	cases := map[string]Request{
		"mismatch": {CACert: caCert, CAKey: otherKey, CommonName: "a", Days: 1},
		"no name":  {CACert: caCert, CAKey: caKey, Days: 1},
		"no days":  {CACert: caCert, CAKey: caKey, CommonName: "a"},
		"country":  {CACert: caCert, CAKey: caKey, CommonName: "a", Days: 1, Country: "TUR"},
		"bad cert": {CACert: "junk", CAKey: caKey, CommonName: "a", Days: 1},
		"bad key":  {CACert: caCert, CAKey: caCert, CommonName: "a", Days: 1},
		"key bits": {CACert: caCert, CAKey: caKey, CommonName: "a", Days: 1, KeyBits: 1024},
		"bad dns":  {CACert: caCert, CAKey: caKey, SANs: []string{"a/b"}, Days: 1},
		"too long": {CACert: caCert, CAKey: caKey, CommonName: "a", Days: MaxDays + 1},
	}
	for name, r := range cases {
		if _, err := Issue(r); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestReadSubject(t *testing.T) {
	caCert, _ := makeCA(t, false, 1)
	s, err := ReadSubject(caCert)
	if err != nil || s.CommonName != "Test Root" || s.Organization != "Rıhtım" || !s.IsCA || s.Country != "" {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := ReadSubject("junk"); err == nil {
		t.Fatal("no error")
	}
}
