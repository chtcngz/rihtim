package stack

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/state"
)

// A container is made with the added Actuator and without it again; another image under the same name
// drops it.
func TestE2EActuator(t *testing.T) {
	project, image := e2eProject(t, "actuator")
	container := project + "-web-1"
	root := t.TempDir()
	e2eWrite(t, root, "compose.yml", "services:\n  web:\n    image: "+image+"\n    stop_grace_period: 0s\n")
	e2eWrite(t, root, "rihtim.yaml", "project: "+project+"\ncompose: {files: [compose.yml]}\ngateway: {kind: none}\nswitch: {image: "+image+"}\n")
	s := &Stack{Root: root, Store: state.NewStore(root)}
	var out bytes.Buffer
	if err := s.Up(t.Context(), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	add := func() {
		t.Helper()
		dir := state.ActuatorDir(root, "web")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		e2eWrite(t, dir, "a.jar", "x")
		value := "loggers"
		a := &state.Actuator{Image: e2eDocker(t, "inspect", "-f", "{{.Image}}", container), Command: []string{"sh", "added"}, Env: map[string]string{"LOADER_PATH": "/l"}}
		if err := s.SetActuator(t.Context(), &out, "web", a, map[string]*string{"EXPOSE": &value}, false); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
	}
	look := func() string {
		t.Helper()
		return e2eDocker(t, "inspect", "-f", "{{.State.Running}} {{json .Config.Cmd}} {{json .Config.Env}} {{len .Mounts}}", container)
	}
	with := func() {
		t.Helper()
		if got := look(); !strings.HasPrefix(got, `true ["added"]`) || !strings.Contains(got, "LOADER_PATH=/l") || !strings.Contains(got, "EXPOSE=loggers") || !strings.HasSuffix(got, " 1") {
			t.Fatal(got)
		}
	}
	without := func() {
		t.Helper()
		if got := look(); !strings.HasPrefix(got, "true null") || strings.Contains(got, "LOADER_PATH") || !strings.HasSuffix(got, " 0") {
			t.Fatal(got)
		}
		if _, err := os.Stat(state.ActuatorDir(root, "web")); !os.IsNotExist(err) {
			t.Fatal("its libraries are left", err)
		}
	}
	add()
	with()
	// It did not start with it: made again without it although it does not run.
	e2eDocker(t, "stop", "-t", "0", container)
	if err := s.SetActuator(t.Context(), &out, "web", nil, map[string]*string{"EXPOSE": nil}, true); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	without()

	add()
	with()
	// Of two parts one goes: what it alone needed goes with it, the other stays.
	dir := state.ActuatorDir(root, "web")
	e2eWrite(t, dir, "d.jar", "x")
	one := &state.Actuator{Image: e2eDocker(t, "inspect", "-f", "{{.Image}}", container), Command: []string{"sh", "added"}, Env: map[string]string{"LOADER_PATH": "/l"}, Parts: map[string][]string{state.DocsPart: {"d.jar"}}}
	expose := "loggers"
	if err := s.SetActuator(t.Context(), &out, "web", one, map[string]*string{"EXPOSE": &expose}, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	with()
	if files, _ := os.ReadDir(dir); len(files) != 1 || files[0].Name() != "d.jar" {
		t.Fatal(files)
	}
	img := t.TempDir()
	e2eWrite(t, img, "Dockerfile", "FROM "+image+"\nLABEL again=yes\n")
	e2eDocker(t, "build", "-q", "-t", image, img)
	if err := s.Up(t.Context(), &out, "web"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	without()
	if st, err := s.Store.Load(); err != nil || len(st.Actuators) != 0 {
		t.Fatal(st.Actuators, err)
	}
}
