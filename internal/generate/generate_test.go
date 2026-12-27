package generate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func repositoryConfig(t *testing.T) *config.Config {
	t.Helper()
	root, _ := filepath.Abs("../config/testdata/microservices")
	data, err := os.ReadFile(filepath.Join(root, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(data, t.TempDir(), config.Vars(nil, []string{"DEVELOPER=ayse", "KEYCLOAK_ISSUER_URI=https://kc/realms/$weird"}))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type composeDoc struct {
	Name     string                    `yaml:"name"`
	Services map[string]map[string]any `yaml:"services"`
}

func render(t *testing.T, c *config.Config, st state.State) (composeDoc, []string) {
	t.Helper()
	out, warnings, err := Compose(c, st, "c", "s")
	if err != nil {
		t.Fatal(err)
	}
	var doc composeDoc
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return doc, warnings
}

func TestComposeOfTheRepositoryConfig(t *testing.T) {
	c := repositoryConfig(t)
	doc, warnings := render(t, c, state.State{})
	if doc.Name != "shop-dev" {
		t.Errorf("name %q", doc.Name)
	}
	for _, off := range []string{"ui", "user-service", "report-service", "minio"} {
		if _, in := doc.Services[off]; in {
			t.Errorf("%s is off and must not be in the compose file", off)
		}
	}
	order := doc.Services["order-service"]
	if order["image"] != "shop-dev/order-service:local" {
		t.Errorf("order image %v", order["image"])
	}
	build := order["build"].(map[string]any)
	if !strings.Contains(build["dockerfile_inline"].(string), `-pl "$$MODULE"`) {
		t.Errorf("the Dockerfile's $ must reach compose as $$: %v", build["dockerfile_inline"])
	}
	env := order["environment"].(map[string]any)
	if env["ORDER_KAFKA_GROUP"] != "order-service-local-ayse" {
		t.Errorf("group %v", env["ORDER_KAFKA_GROUP"])
	}
	hosts := order["extra_hosts"].([]any)
	if len(hosts) != 1 || hosts[0] != hostGateway {
		t.Errorf("extra_hosts %v", hosts)
	}
	sw := doc.Services["switch"]["environment"].(map[string]any)
	if sw["SWITCH_SERVICES"] != "catalog-service=8081 order-service=8082" {
		t.Errorf("switched services: %v", sw["SWITCH_SERVICES"])
	}
	if sw["SWITCH_STANDINS"] != "catalog-service=8081 order-service=8082" || sw["SWITCH_STANDIN_IMAGE"] == "" {
		t.Errorf("stand-ins: %v, of %v", sw["SWITCH_STANDINS"], sw["SWITCH_STANDIN_IMAGE"])
	}
	if len(warnings) != 0 {
		t.Errorf("warnings %v", warnings)
	}
}

func TestStateChangesTheComposeFile(t *testing.T) {
	c := repositoryConfig(t)
	st := state.State{
		Enabled: map[string]bool{"report-service": true, "postgres": false},
		Env:     map[string]map[string]string{"report-service": {"SERVER_PORT": "9999", "EXTRA": "x$y"}},
	}
	doc, warnings := render(t, c, st)
	report, in := doc.Services["report-service"]
	if !in {
		t.Fatal("report-service turned on")
	}
	env := report["environment"].(map[string]any)
	if env["SERVER_PORT"] != "9999" || env["EXTRA"] != "x$$y" {
		t.Errorf("environment overrides: %v", env)
	}
	if env["SPRING_SECURITY_OAUTH2_RESOURCESERVER_JWT_ISSUER_URI"] != "https://kc/realms/$$weird" {
		t.Errorf("a $ from .env reaches compose escaped: %v", env["SPRING_SECURITY_OAUTH2_RESOURCESERVER_JWT_ISSUER_URI"])
	}
	deps := report["depends_on"].(map[string]any)
	if _, in := deps["postgres"]; in {
		t.Error("a dependency on a service that is off is dropped")
	}
	if len(warnings) == 0 {
		t.Error("want a warning for the dropped dependency")
	}
	// The config itself is untouched.
	if _, in := c.Service("report-service").Compose["depends_on"].(map[string]any)["postgres"]; !in {
		t.Error("generation must not change the loaded config")
	}
}

func TestCaddyfile(t *testing.T) {
	c := repositoryConfig(t)
	caddy := Caddyfile(c, state.State{})
	for _, want := range []string{
		"handle_path /order/* {\n\t\treverse_proxy host.docker.internal:8082 order-service:8082 {",
		"header_up X-Forwarded-Prefix /catalog",
		// Off, yet its dev server on the developer's machine is routed.
		"handle {\n\t\treverse_proxy host.docker.internal:5173 {",
		"handle_path /user/* {\n\t\treverse_proxy host.docker.internal:8083 {",
	} {
		if !strings.Contains(caddy, want) {
			t.Errorf("Caddyfile lacks %q:\n%s", want, caddy)
		}
	}
	if strings.Index(caddy, "handle {") < strings.Index(caddy, "handle_path /order/*") {
		t.Error("the catch-all comes last")
	}
	if c2 := Caddyfile(c, state.State{Enabled: map[string]bool{"ui": true}}); !strings.Contains(c2, "host.docker.internal:5173 ui:80") {
		t.Errorf("ui on: its container second:\n%s", c2)
	}
}

func TestWriteAndComposeAcceptsIt(t *testing.T) {
	c := repositoryConfig(t)
	store := state.NewStore(c.Root)
	if err := store.WriteSwitchFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(c, state.State{}); err != nil {
		t.Fatal(err)
	}
	files := FilesOf(c.HomeDir())
	script, err := os.ReadFile(files.Switch)
	if err != nil || strings.Contains(string(script), "\r") || !strings.HasPrefix(string(script), "#!/bin/sh") {
		t.Errorf("switch.sh must be written with LF: %v", err)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("no docker")
	}
	out, err := exec.Command("docker", "compose", "--env-file", files.EnvFile, "-f", files.Compose, "config", "--quiet").CombinedOutput()
	if err != nil {
		t.Fatalf("docker compose rejects the generated file: %v\n%s", err, out)
	}
}

// Traefik logs only errors by default: the gateway's Logs tab would stay empty while all is well.
func TestTraefikLogsAtInfo(t *testing.T) {
	c := repositoryConfig(t)
	plan, err := PlanTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	if logs, _ := plan.Static["log"].(map[string]any); logs["level"] != "INFO" {
		t.Errorf("log: %v", plan.Static["log"])
	}

	// The project's own level and file stay; the file is warned of.
	c.Gateway.Static = map[string]any{"log": map[string]any{"Level": "DEBUG", "filePath": "/logs/traefik.log"}}
	plan, err = PlanTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	logs, _ := plan.Static["log"].(map[string]any)
	if logs["Level"] != "DEBUG" || logs["level"] != nil {
		t.Errorf("log: %v", logs)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "/logs/traefik.log") {
		t.Errorf("warnings: %v", plan.Warnings)
	}
}

// A stand-in needs the one port others reach the service on.
func TestStandinPort(t *testing.T) {
	c := &config.Config{HostAccess: []config.HostAccess{{Service: "named", Port: 7000, HostPort: 27000}}}
	for name, x := range map[string]struct {
		svc  config.Service
		want int
	}{
		"its route's":             {config.Service{Name: "a", Port: 8080}, 8080},
		"the only one it exposes": {config.Service{Name: "a", Compose: map[string]any{"expose": []any{"9000"}}}, 9000},
		"several: not known":      {config.Service{Name: "a", Compose: map[string]any{"expose": []any{"9000", "9001"}}}, 0},
		"the one another names":   {config.Service{Name: "named"}, 7000},
		"none: a consumer, say":   {config.Service{Name: "worker"}, 0},
	} {
		if got := standinPort(c, &x.svc); got != x.want {
			t.Errorf("%s: %d, want %d", name, got, x.want)
		}
	}
}

// A broker's listener for the developer's machine goes into its container's environment, unless they
// set its listeners themselves: half of each would not start.
func TestListenerInTheEnvironment(t *testing.T) {
	c := &config.Config{HostListeners: map[string]config.Pairs{"kafka": {{Key: "KAFKA_LISTENERS", Value: "ours"}}}}
	st := func(env map[string]string) state.State {
		return state.State{Env: map[string]map[string]string{"kafka": env}}
	}
	if got := environment(c, st(map[string]string{"X": "1"}), "kafka"); len(got) != 2 || got["KAFKA_LISTENERS"] != "ours" || got["X"] != "1" {
		t.Errorf("%v", got)
	}
	if got := environment(c, st(map[string]string{"KAFKA_LISTENERS": "theirs"}), "kafka"); len(got) != 1 || got["KAFKA_LISTENERS"] != "theirs" {
		t.Errorf("%v", got)
	}
}
