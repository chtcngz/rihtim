package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A registry whose certificate is from a company's own CA is read once that CA is given, and only
// then.
func TestRegistryOfAnOwnCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"schema":"\"string\""}`))
	}))
	defer srv.Close()
	if _, err := registryGet(t.Context(), srv.URL); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("an unknown CA was accepted: %v", err)
	}
	t.Setenv("RIHTIM_REGISTRY_CA", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	if s, err := registryGet(t.Context(), srv.URL); err != nil || s.Schema != `"string"` {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := registryGet(t.Context(), srv.URL+"/moved"); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("followed a redirect: %v", err)
	}
}

func TestRegistryClient(t *testing.T) {
	if _, err := registryClient("not a certificate"); err == nil {
		t.Fatal("accepted a CA that is none")
	}
	a, err := registryClient("")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := registryClient(""); a != b {
		t.Fatal("each request opens its own connection")
	}
}
