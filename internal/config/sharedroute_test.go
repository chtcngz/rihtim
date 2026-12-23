package config

import (
	"os/exec"
	"strings"
	"testing"
)

// Variants of a service, each in its own compose file with the same Traefik rule: compose runs
// them, so the workspace must load too.
func sharedRouteProject(t *testing.T, services string) (*Config, error) {
	t.Helper()
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	service := func(name string) string {
		return "services:\n  " + name + ":\n    image: busybox:1\n    labels:\n" +
			"      - traefik.enable=true\n" +
			"      - traefik.http.routers." + name + ".rule=PathPrefix(`/api/user`)\n" +
			"      - traefik.http.services." + name + ".loadbalancer.server.port=8080\n"
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"rihtim.yaml":  "project: shared\ncompose:\n  files: [user.yaml, ter.yaml, central.yaml]\n" + services,
		"user.yaml":    service("user-service"),
		"ter.yaml":     service("user-service-ter"),
		"central.yaml": service("user--central-service"),
	})
	return Load(root)
}

func TestSameRouteInComposeFilesLoads(t *testing.T) {
	c, err := sharedRouteProject(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"user-service", "user-service-ter", "user--central-service"} {
		if s := c.Service(n); s == nil || s.Route != "/api/user" || !s.RouteOfLabels() {
			t.Errorf("%s: %+v", n, s)
		}
	}
	notes := strings.Join(c.Notes, "\n")
	if strings.Count(notes, "have the same route, /api/user") != 1 {
		t.Errorf("one note of the shared route: %q", notes)
	}
}

func TestSameRouteInRihtimYAML(t *testing.T) {
	// One of them given in rihtim.yaml: it has the route, nothing to reject.
	c, err := sharedRouteProject(t, "services:\n  user-service-ter: {route: /api/user, port: 8080}\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Service("user-service-ter").RouteOfLabels() {
		t.Error("rihtim.yaml's route is not the labels'")
	}
	// Two of them given in rihtim.yaml: a mistake in it.
	_, err = sharedRouteProject(t, "services:\n  user-service: {route: /api/user, port: 8080}\n  user-service-ter: {route: /api/user, port: 8080}\n")
	if err == nil || !strings.Contains(err.Error(), "/api/user is also") {
		t.Errorf("two same routes in rihtim.yaml: %v", err)
	}
	// Another route sets a service apart.
	c, err = sharedRouteProject(t, "services:\n  user-service-ter: {route: /api/user-ter, port: 8080}\n  user--central-service: {route: none}\n")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Join(c.Notes, "\n"); strings.Contains(n, "have the same route") {
		t.Errorf("no route is shared: %q", n)
	}
}
