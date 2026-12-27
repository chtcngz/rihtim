package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The playground example loads without a warning, each service is described, and the three made to be
// run from an IDE can be switched.
func TestPlaygroundExampleLoads(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root, _ := filepath.Abs("../../examples/playground")
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Gateway.Service != "traefik" || c.Gateway.Kind != Traefik {
		t.Errorf("gateway: %q %q", c.Gateway.Service, c.Gateway.Kind)
	}
	if len(c.Warnings) > 0 {
		t.Errorf("warnings: %v", c.Warnings)
	}
	if len(c.Services) < 18 {
		t.Errorf("%d services", len(c.Services))
	}
	for _, svc := range c.Services {
		if svc.Description == "" || svc.Group == "" {
			t.Errorf("%s has no description or group in rihtim.yaml", svc.Name)
		}
	}
	for name, want := range map[string]struct {
		route string
		local int
	}{"ui": {"/", 5173}, "catalog-service": {"/api/catalog", 8081}, "order-service": {"/api/orders", 8082}} {
		svc := c.Service(name)
		if svc == nil || svc.Route != want.route || svc.LocalPort != want.local || !svc.Switch {
			t.Errorf("%s: %+v", name, svc)
		}
	}
	if lab := c.Service("lab"); lab == nil || lab.Route != "/api/lab" || !lab.Strips() {
		t.Errorf("lab: %+v", lab)
	}
}

// Its services run from an IDE with no settings: their defaults are the ports the compose file
// publishes, and none of those is a usual one, so it runs beside another project.
func TestPlaygroundPorts(t *testing.T) {
	root := "../../examples/playground"
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	compose := read("docker-compose.yml")
	for _, usual := range []string{":-80}", ":-5432}", ":-6379}", ":-9092}", ":-4222}", ":-1025}"} {
		if strings.Contains(compose, usual) {
			t.Errorf("a usual port is published: %s", usual)
		}
	}
	for file, ports := range map[string][]string{
		"catalog-service/src/main/resources/application.yml": {"15432", "16379", "19092"},
		"order-service/src/main/resources/application.yml":   {"15432", "19092", "8180"},
		"ui/vite.config.js":  {"8180"},
		"workers/stores.go":  {"15432", "16379", "19092", "14222"},
		"workers/traffic.go": {"8180"},
	} {
		text := read(file)
		for _, port := range ports {
			if !strings.Contains(text, "localhost:"+port) && !strings.Contains(text, "PORT:"+port) {
				t.Errorf("%s does not name %s", file, port)
			}
			if !strings.Contains(compose, ":-"+port+"}") {
				t.Errorf("the compose file does not publish %s", port)
			}
		}
	}
}

// Data first, then the topics, the services, and last who calls them. The gateway waits for nobody, and
// a service in the IDE (its container is stopped) does not keep the page from starting.
func TestPlaygroundStartOrder(t *testing.T) {
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root, _ := filepath.Abs("../../examples/playground")
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	waits := func(name string) map[string]any {
		deps, _ := c.Service(name).Compose["depends_on"].(map[string]any)
		return deps
	}
	const healthy, done = "service_healthy", "service_completed_successfully"
	for name, want := range map[string]map[string]string{
		"postgres": {}, "ui": {"catalog-service": healthy, "order-service": healthy},
		"init":            {"postgres": healthy, "redis": healthy, "kafka": healthy, "nats": healthy},
		"catalog-service": {"init": done},
		"order-service":   {"init": done, "catalog-service": healthy},
		"payment":         {"init": done},
		"shipping":        {"init": done, "mailpit": healthy},
		"traffic":         {"init": done, "traefik": healthy, "catalog-service": healthy, "order-service": healthy},
	} {
		deps := waits(name)
		if len(deps) != len(want) {
			t.Errorf("%s waits for %v, want %v", name, deps, want)
		}
		for on, condition := range want {
			d, _ := deps[on].(map[string]any)
			if d["condition"] != condition {
				t.Errorf("%s waits for %s: %v, want %s", name, on, d, condition)
			}
			if strings.HasSuffix(on, "-service") && d["required"] != false {
				t.Errorf("%s does not start while %s is in the IDE", name, on)
			}
		}
	}
	for _, name := range []string{"traefik", "postgres", "catalog-service", "order-service", "ui"} {
		if c.Service(name) != nil && c.Service(name).Compose["healthcheck"] == nil {
			t.Errorf("%s has no healthcheck", name)
		}
	}
}
