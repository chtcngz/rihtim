package certgen

import (
	"crypto/x509"
	"strings"
	"testing"
	"time"
)

// A root made here signs a certificate that a client trusting only that root accepts.
func TestIssueRoot(t *testing.T) {
	root, err := IssueRoot(Request{CommonName: " Dev Root ", Organization: "Acme", Country: "tr", Days: 3650, KeyBits: 2048, SANs: []string{"ignored.example"}, Chain: true})
	if err != nil {
		t.Fatal(err)
	}
	ca, err := ParseCert(root.Cert)
	if err != nil {
		t.Fatal(err)
	}
	if !ca.IsCA || ca.CheckSignatureFrom(ca) != nil || ca.KeyUsage&x509.KeyUsageCertSign == 0 || len(ca.DNSNames) != 0 {
		t.Errorf("not a root: %+v", ca)
	}
	if root.Subject != root.Issuer || !strings.Contains(root.Subject, "CN=Dev Root") || !strings.Contains(root.Subject, "C=TR") {
		t.Errorf("subject %q issuer %q", root.Subject, root.Issuer)
	}
	if strings.Count(root.Cert, "BEGIN") != 1 {
		t.Error("more than the root in its file")
	}
	leaf, err := Issue(Request{CACert: root.Cert, CAKey: root.Key, CommonName: "api.local", Days: 90, Chain: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.Warnings) != 1 || strings.Count(leaf.Cert, "BEGIN") != 2 { // the CN put in the SANs
		t.Errorf("warnings %q", leaf.Warnings)
	}
	c, err := ParseCert(leaf.Cert)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := c.Verify(x509.VerifyOptions{Roots: pool, DNSName: "api.local"}); err != nil {
		t.Error(err)
	}
}

func TestIssueRootRefuses(t *testing.T) {
	ok := Request{CommonName: "x", Days: 1, KeyBits: 2048}
	for name, change := range map[string]func(*Request){
		"no CN":    func(r *Request) { r.CommonName = " " },
		"no days":  func(r *Request) { r.Days = 0 },
		"too long": func(r *Request) { r.Days = MaxDays + 1 },
		"country":  func(r *Request) { r.Country = "TUR" },
		"key size": func(r *Request) { r.KeyBits = 1024 },
	} {
		r := ok
		change(&r)
		if _, err := IssueRoot(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	r, err := issueRoot(ok, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || !strings.HasPrefix(r.NotAfter, "2030-01-02") {
		t.Errorf("%+v %v", r, err)
	}
}
