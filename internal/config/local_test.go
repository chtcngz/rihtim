package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/state"
)

// The Switch tab's settings reach a compose workspace, also a service rihtim.yaml has no entry for; an
// entry two services share through an anchor is changed for one of them; ${VAR} is expanded; one the
// project does not have any more is nobody's trouble.
func TestLocalOverCompose(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("no docker compose")
	}
	root := t.TempDir()
	for name, text := range map[string]string{
		"rihtim.yaml":        "project: demo\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\nservices:\n  a: &both\n    local_port: 4000\n    host_env: {X: \"1\"}\n  b:\n    <<: *both\n    local_port: 4001\n",
		"docker-compose.yml": "services:\n  a: {image: x}\n  b: {image: x}\n  c: {image: x}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	on, port := true, 4005
	value, text := "${GREETING}!", "true"
	if _, err := state.NewStore(root).Update(func(st *state.State) {
		st.Local = map[string]state.Local{
			"a":    {Env: map[string]*string{"X": nil, "Y": &value}},
			"c":    {Switch: &on, Port: &port, Env: map[string]*string{"Z": &text}},
			"gone": {Port: &port},
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GREETING", "hello")
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	get := func(svc, key string) string { v, _ := c.Service(svc).HostEnv.Get(key); return v }
	if a := c.Service("a"); len(a.HostEnv) != 1 || get("a", "Y") != "hello!" || a.LocalPort != 4000 {
		t.Errorf("a: %+v", a)
	}
	if b := c.Service("b"); len(b.HostEnv) != 1 || get("b", "X") != "1" || b.LocalPort != 4001 {
		t.Errorf("b: %+v", b)
	}
	if s := c.Service("c"); !s.Switch || s.LocalPort != 4005 || get("c", "Z") != "true" {
		t.Errorf("c: %+v", s)
	}
	if len(c.Warnings) != 0 {
		t.Errorf("warnings: %q", c.Warnings)
	}
}
