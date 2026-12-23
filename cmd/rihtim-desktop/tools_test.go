package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/certgen"
)

func TestSafeCertName(t *testing.T) {
	for in, want := range map[string]string{"*.api.local": "wildcard.api.local", "a b/c": "a_b_c", "  ": "certificate"} {
		if got := safeCertName(in); got != want {
			t.Errorf("safeCertName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteCertPair(t *testing.T) {
	dir := t.TempDir()
	s, err := writeCertPair(filepath.Join(dir, "api.crt"), "CERT", "KEY")
	if err != nil {
		t.Fatal(err)
	}
	if s.Cert != filepath.Join(dir, "api.crt") || s.Key != filepath.Join(dir, "api.key") {
		t.Fatalf("paths: %+v", s)
	}
	if b, _ := os.ReadFile(s.Key); string(b) != "KEY" {
		t.Fatalf("key file: %q", b)
	}
	if _, err := readPEMFile(s.Cert); err != nil {
		t.Fatal(err)
	}
}

// A root made here, saved and read back from its files, signs a certificate.
func TestRootSavedAndUsed(t *testing.T) {
	a, dir := &App{}, t.TempDir()
	root, err := a.IssueRootCertificate(certgen.Request{CommonName: "Dev Root", Organization: "Acme", Days: 3650, KeyBits: 2048})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.SaveCertificate(dir, "Dev Root", root.Cert, root.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.CertFilesExist(dir, "Dev Root"); len(got) != 2 {
		t.Errorf("files: %v", got)
	}
	cert, err := readPEMFile(s.Cert)
	if err != nil {
		t.Fatal(err)
	}
	key, err := readPEMFile(s.Key)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := a.RootSubject(cert.Text)
	if err != nil || sub.CommonName != "Dev Root" || sub.Organization != "Acme" || !sub.IsCA {
		t.Errorf("subject: %+v %v", sub, err)
	}
	req := CertRequest{SANText: "api.local, 127.0.0.1"}
	req.CACert, req.CAKey, req.Days = cert.Text, key.Text, 90
	leaf, err := a.IssueCertificate(req)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.Issuer != root.Subject || len(leaf.Warnings) != 0 {
		t.Errorf("issuer %q, warnings %q", leaf.Issuer, leaf.Warnings)
	}
}
