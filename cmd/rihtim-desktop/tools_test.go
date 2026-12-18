package main

import (
	"os"
	"path/filepath"
	"testing"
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
