package generate

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"gopkg.in/yaml.v3"
)

func TestStudioCompile(t *testing.T) {
	c := &config.Config{Root: t.TempDir(), Services: config.Services{{Name: "api", Port: 8000, LocalPort: 8090, Route: "/api", Switch: true}, {Name: "worker", Port: 9000}}}
	plan, err := BaseTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	rule := StudioRule{Name: "debug", Host: "demo.localhost", Path: "/api", Header: "X-Debug", Value: "yes", Mode: "ide", Target: "api", Priority: 101, Parallel: true, Rate: 10, TLS: true, Strip: true, Chain: "auth@file"}
	out, err := StudioCompile(c, plan, StudioPolicy{Rules: []StudioRule{rule}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Warnings) == 0 {
		t.Fatal("missing overlap warning")
	}
	for _, s := range []string{"# parallel api", "http://host.docker.internal:8090", "Header(", "auth@file", "stripPrefix", "rateLimit", "studio.crt"} {
		if !strings.Contains(out.Dynamic, s) {
			t.Errorf("missing %s in %s", s, out.Dynamic)
		}
	}
	var decoded map[string]any
	if err = yaml.Unmarshal([]byte(out.Dynamic), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*StudioRule){
		func(r *StudioRule) { r.Path = "/x\x60) || PathPrefix(\x60/" },
		func(r *StudioRule) { r.Host = "localhost:443" },
		func(r *StudioRule) { r.Entry = APIEntryPoint },
		func(r *StudioRule) { r.Mode = "mirror"; r.Secondary = "worker"; r.Percent = 50; r.Method = "POST" },
		func(r *StudioRule) { r.Chain = "bad" },
		func(r *StudioRule) { r.Mode = "inspect"; r.Seconds = 3601 },
		func(r *StudioRule) { r.Origin = "http://localhost/unsafe" },
	} {
		bad := rule
		mutate(&bad)
		if _, err = StudioCompile(c, plan, StudioPolicy{Rules: []StudioRule{bad}}); err == nil {
			t.Error("accepted", bad)
		}
	}
	duplicate := rule
	duplicate.Name = "duplicate"
	if _, err = StudioCompile(c, plan, StudioPolicy{Rules: []StudioRule{rule, duplicate}}); err == nil {
		t.Error("duplicate route accepted")
	}
}

// A browser's preflight is an OPTIONS request without the matched header: a route limited to a
// method has to take the preflight of that method, or CORS never works on it.
func TestStudioCORSPreflight(t *testing.T) {
	c := &config.Config{Root: t.TempDir(), Services: config.Services{{Name: "api", Port: 8000}}}
	plan, err := BaseTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	rule := StudioRule{Name: "cors", Path: "/api", Method: "PUT", Mode: "docker", Target: "api", Priority: 10, Origin: "http://localhost:5000"}
	compile := func(r StudioRule) StudioPlan {
		out, err := StudioCompile(c, plan, StudioPolicy{Rules: []StudioRule{r}})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	const preflight = "(Method(`PUT`) || (Method(`OPTIONS`) && Header(`Access-Control-Request-Method`, `PUT`)))"
	if out := compile(rule); !strings.Contains(out.Dynamic, preflight) || len(out.Warnings) != 0 {
		t.Errorf("no preflight in %s (%v)", out.Dynamic, out.Warnings)
	}
	header := rule
	header.Header, header.Value = "X-Debug", "yes"
	if out := compile(header); len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "preflight") {
		t.Errorf("a header matcher misses the preflight, not said: %v", out.Warnings)
	}
	rule.Origin = ""
	if out := compile(rule); strings.Contains(out.Dynamic, "OPTIONS") {
		t.Error("a route without CORS should not take OPTIONS")
	}
}

// Traefik refuses a whole file for one empty section ("standalone element"): without a
// middleware the section has to be left out.
func TestStudioLeavesOutEmptySections(t *testing.T) {
	c := &config.Config{Root: t.TempDir(), Services: config.Services{{Name: "api", Port: 8000}}}
	plan, err := BaseTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []StudioRule{
		{Name: "plain", Path: "/a", Mode: "docker", Target: "api", Priority: 10},
		{Name: "mock", Path: "/b", Mode: "mock", Status: 201, Seconds: 60, Priority: 10},
	} {
		out, err := StudioCompile(c, plan, StudioPolicy{Rules: []StudioRule{rule}})
		if err != nil {
			t.Fatal(err)
		}
		var doc struct{ HTTP map[string]map[string]any }
		if err := yaml.Unmarshal([]byte(out.Dynamic), &doc); err != nil {
			t.Fatal(err)
		}
		for section, entries := range doc.HTTP {
			if len(entries) == 0 {
				t.Errorf("%s: %s is empty:\n%s", rule.Name, section, out.Dynamic)
			}
		}
		if len(doc.HTTP["routers"]) != 1 || len(doc.HTTP["services"]) != 1 {
			t.Errorf("%s: route missing:\n%s", rule.Name, out.Dynamic)
		}
	}
}

// One field or matcher a Traefik version does not know makes it refuse the whole file.
func TestStudioTraefikVersions(t *testing.T) {
	for image, v2 := range map[string]bool{
		"traefik:v2.11": true, "traefik:2": true, "registry:5000/library/traefik:v2.11.3-windows": true, "traefik:v2.11@sha256:abc": true,
		"traefik:v3.0": false, "traefik:v3.6": false, "traefik": false, "traefik:latest": false, "registry:2000/traefik": false, "traefik:v20": false,
	} {
		c := &config.Config{Root: t.TempDir(), Gateway: config.Gateway{Kind: config.Traefik, Image: image}, Services: config.Services{{Name: "api", Port: 8000}, {Name: "other", Port: 8000}}}
		plan, err := BaseTraefik(c)
		if err != nil {
			t.Fatal(err)
		}
		out, err := StudioCompile(c, plan, StudioPolicy{Rules: []StudioRule{
			{Name: "a", Path: "/a", Mode: "mirror", Method: "GET", Target: "api", Secondary: "other", Percent: 5, Priority: 1, Header: "X-Debug", Value: "yes", Origin: "http://localhost:5000"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.Dynamic, "mirrorBody") {
			t.Error("mirrorBody is unknown before v3.1, and GET and HEAD have no body")
		}
		if got := strings.Contains(out.Dynamic, " Headers("); got != v2 || strings.Contains(out.Dynamic, " Header(") == v2 {
			t.Errorf("%s: header matcher: %s", image, out.Dynamic)
		}
		if err := CheckStudio(c, StudioPolicy{Trace: true}); (err != nil) != v2 {
			t.Errorf("%s: tracing: %v", image, err)
		}
	}
}

func TestStudioTLSRenewal(t *testing.T) {
	dir := t.TempDir()
	issue := func(version int64) string {
		if err := studioCertificate(dir, []string{"api.localhost"}, version); err != nil {
			t.Fatal(err)
		}
		pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "studio.crt"), filepath.Join(dir, "studio.key"))
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil || cert.VerifyHostname("api.localhost") != nil {
			t.Fatal(err)
		}
		if _, err = os.Stat(filepath.Join(dir, "studio.key")); err != nil {
			t.Fatal(err)
		}
		return cert.SerialNumber.String()
	}
	first := issue(1)
	if first != issue(1) || first == issue(2) {
		t.Fatal("certificate reuse/renewal")
	}
}
