package main

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

// The settings are of the engine the connection leads to, told by what it says of itself; the window
// may be switched to another one.
func TestLocalEngineTellsWhatItIs(t *testing.T) {
	a, _ := engineApp(t, map[string]reply{"GET /info": {200, `{"ID":"abc","OperatingSystem":"Ubuntu 24.04"}`}})
	t.Setenv("DOCKER_HOST", docker.DefaultManager().ActiveClient().EffectiveHost())
	c := localEngine()
	if c.ID != "abc" || c.OS != "Ubuntu 24.04" || !c.FromEnv || !c.Local {
		t.Fatalf("%+v", c)
	}
	if id, err := c.Ask(t.Context()); err != nil || id != "abc" {
		t.Errorf("%q, %v", id, err)
	}
	if n := a.DockerNotes(); len(n) != 0 {
		t.Errorf("%v", n)
	}
	if p := a.daemonPath(nil); p != "" {
		t.Errorf("an engine that did not answer: %q", p)
	}
}
