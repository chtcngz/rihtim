package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

// An Actuator added from outside is in the container's compose service, until the service's own files
// start something else.
func TestActuator(t *testing.T) {
	for kind, files := range map[string]map[string]string{
		"rihtim":  {"rihtim.yaml": "project: demo\ngateway: {kind: none}\nservices:\n  shop:\n    image: shop:1\n    env: {A: b}\n    compose: {volumes: ['./x:/x'], command: [\"%s\"]}\n"},
		"compose": {"rihtim.yaml": "project: demo\ncompose: {files: [compose.yml]}\ngateway: {kind: none}\n", "compose.yml": "services:\n  shop:\n    image: shop:1\n    environment: {A: b}\n    command: [\"%s\"]\n"},
	} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			load := func(command string) *config.Config {
				t.Helper()
				for name, text := range files {
					if err := os.WriteFile(filepath.Join(root, name), []byte(strings.Replace(text, "%s", command, 1)), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				c, err := config.Load(root)
				if err != nil {
					t.Skip(err) // docker compose reads the project
				}
				return c
			}
			c := load("run")
			st := state.State{
				Env:       map[string]map[string]string{"shop": {"C": "d"}},
				Actuators: map[string]*state.Actuator{"shop": {From: ActuatorFrom(c, c.Service("shop")), Command: []string{"java", "$OPTS", "Main"}, Env: map[string]string{"LOADER_PATH": "/l"}}},
			}
			service := func(c *config.Config) (out struct {
				Entrypoint, Command any
				Environment         map[string]string
				Volumes             []any
			}) {
				t.Helper()
				make := Compose
				if c.IsCompose() {
					make = Override
				}
				text, _, err := make(c, st, "", "")
				if err != nil {
					t.Fatal(err)
				}
				var doc struct{ Services map[string]yaml.Node }
				if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
					t.Fatal(err)
				}
				node := doc.Services["shop"]
				if err := node.Decode(&out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			if s := service(c); s.Entrypoint != nil {
				t.Fatal("without its libraries on this computer:", s)
			}
			dir := state.ActuatorDir(root, "shop")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "a.jar"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			s := service(c)
			if e, _ := s.Entrypoint.([]any); len(e) != 1 || e[0] != "java" {
				t.Error(s.Entrypoint)
			}
			if e, _ := s.Command.([]any); len(e) != 2 || e[0] != "$$OPTS" {
				t.Error(s.Command)
			}
			if s.Environment["LOADER_PATH"] != "/l" || s.Environment["C"] != "d" {
				t.Error(s.Environment)
			}
			mount, _ := s.Volumes[len(s.Volumes)-1].(map[string]any)
			if mount["target"] != state.ActuatorTarget || mount["read_only"] != true {
				t.Error(s.Volumes)
			}
			if s := service(load("other")); s.Entrypoint != nil || s.Environment["LOADER_PATH"] != "" {
				t.Error("another command in the project:", s)
			}
		})
	}
}
