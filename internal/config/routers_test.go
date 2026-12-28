package config

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func uiLabels(more map[string]any) map[string]any {
	labels := map[string]any{
		"traefik.enable":                                    "true",
		"traefik.http.routers.ui.rule":                      "Host(`firma.com`) && PathPrefix(`/app`)",
		"traefik.http.routers.ui.entryPoints":               "websecure",
		"traefik.http.routers.ui.tls":                       "true",
		"traefik.http.services.ui.loadbalancer.server.port": "80",
		"com.example.team":                                  "web",
	}
	for k, v := range more {
		if v == nil {
			delete(labels, k)
		} else {
			labels[k] = v
		}
	}
	return map[string]any{"labels": labels}
}

func TestRoutersFromLabels(t *testing.T) {
	// http led to https by a middleware of its own labels, and Traefik's own dashboard.
	r, why := routersFromLabels("web", uiLabels(map[string]any{
		"traefik.http.routers.a.rule":                           "Host(`firma.com`)",
		"traefik.http.routers.a.middlewares":                    "secure",
		"traefik.http.middlewares.secure.redirectscheme.scheme": "https",
		"traefik.http.routers.dash.rule":                        "Host(`t.firma.com`)",
		"traefik.http.routers.dash.service":                     "api@internal",
	}), "Label(`traefik.zone`, `x`)")
	if r == nil {
		t.Fatal(why)
	}
	want := map[string]string{
		"traefik.enable": "true",
		"traefik.http.routers.rihtim-web-ui.rule":               "Host(`firma.com`) && PathPrefix(`/app`)",
		"traefik.http.routers.rihtim-web-ui.entryPoints":        "websecure",
		"traefik.http.routers.rihtim-web-ui.tls":                "true",
		"traefik.http.routers.rihtim-web-ui.service":            "rihtim-web@file",
		"traefik.http.routers.rihtim-web-a.rule":                "Host(`firma.com`)",
		"traefik.http.routers.rihtim-web-a.middlewares":         "secure",
		"traefik.http.routers.rihtim-web-a.service":             "rihtim-web@file",
		"traefik.http.middlewares.secure.redirectscheme.scheme": "https",
		"traefik.http.routers.rihtim-web-dash.rule":             "Host(`t.firma.com`)",
		"traefik.http.routers.rihtim-web-dash.service":          "api@internal",
	}
	if !reflect.DeepEqual(r.Labels, want) {
		t.Errorf("labels %v", r.Labels)
	}
	if r.Route != "firma.com/app" || r.Host != "firma.com" || r.Path != "/app" || !r.TLS || r.Port != 80 || !reflect.DeepEqual(r.EntryPoints, []string{"websecure"}) {
		t.Errorf("shown %+v", r)
	}
	if len(r.Drop) != 10 || containsString(r.Drop, "com.example.team") {
		t.Errorf("off the container: %v", r.Drop)
	}
}

// Labels that would mean something else on another container stay, with a word on why.
func TestRoutersThatStayLabels(t *testing.T) {
	for name, tc := range map[string]struct {
		more        map[string]any
		constraints string
		why         string
	}{
		"no router":          {more: map[string]any{"traefik.http.routers.ui.rule": nil, "traefik.http.routers.ui.entryPoints": nil, "traefik.http.routers.ui.tls": nil}},
		"no rule":            {more: map[string]any{"traefik.http.routers.ui.rule": nil}, why: "has no rule"},
		"https in container": {more: map[string]any{"traefik.http.services.ui.loadbalancer.server.scheme": "https"}, why: "server.scheme"},
		"a constraint":       {constraints: "Label(`com.example.zone`, `x`)", why: "com.example.zone"},
		"two ports": {more: map[string]any{"traefik.http.services.admin.loadbalancer.server.port": "81", "traefik.http.routers.ui.service": "ui",
			"traefik.http.routers.admin.rule": "Host(`a.firma.com`)", "traefik.http.routers.admin.service": "admin"}, why: "more than one port"},
		"another's service": {more: map[string]any{"traefik.http.routers.ui.service": "other"}},
	} {
		r, why := routersFromLabels("web", uiLabels(tc.more), tc.constraints)
		if r != nil || !strings.Contains(why, tc.why) || (tc.why == "") != (why == "") {
			t.Errorf("%s: %+v %q", name, r, why)
		}
	}
}

// Only a service with a port on the developer's machine is touched; a plain path prefix is a route
// of rihtim's as before.
func TestHostRuleNeedsALocalPort(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	load := func(services string) *Config {
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"rihtim.yaml": "project: hosts\ncompose: {files: [c.yaml]}\n" + services,
			"c.yaml": "services:\n  ui:\n    image: busybox:1\n    labels:\n      - traefik.http.routers.ui.rule=Host(`firma.com`)\n" +
				"      - traefik.http.services.ui.loadbalancer.server.port=80\n" +
				"  api:\n    image: busybox:1\n    labels:\n      - traefik.http.routers.api.rule=PathPrefix(`/api`)\n" +
				"      - traefik.http.services.api.loadbalancer.server.port=8080\n",
		})
		c, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if s := load("").Service("ui"); s.Routers != nil || s.LocalPort != 0 || !s.HasRouterLabels() {
		t.Errorf("without a port: %+v", s)
	}
	c := load("services:\n  ui: {local_port: 5173, switch: true}\n  api: {local_port: 9000}\n")
	if s := c.Service("ui"); s.Routers == nil || s.Routers.Route != "firma.com" || s.Port != 80 || s.Route != "" {
		t.Errorf("with one: %+v", s)
	}
	if s := c.Service("api"); s.Routers != nil || s.Route != "/api" {
		t.Errorf("a path prefix: %+v", s)
	}
	if s := load("services:\n  ui: {local_port: 5173, route: /, port: 80}\n").Service("ui"); s.Routers != nil || s.Route != "/" {
		t.Errorf("rihtim.yaml's route: %+v", s)
	}
}
