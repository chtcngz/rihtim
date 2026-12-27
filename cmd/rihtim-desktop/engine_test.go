package main

import (
	"testing"
	"time"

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
	if d, known := a.daemon(nil); known {
		t.Errorf("an engine that did not answer: %q", d)
	}
}

// Reading it runs wsl.exe: nobody waits for that, and it is not done with every reading of the engine.
func TestWSLDaemonIsReadBesideAndSeldom(t *testing.T) {
	var w wslDaemon
	reads := make(chan string, 9)
	text := "one"
	get := func(id string) (string, bool) {
		d, known := w.get(id, func() ([]byte, error) { reads <- id; return []byte(text), nil })
		return string(d), known
	}
	until := func(id, want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if d, known := get(id); known && d == want {
				return
			}
		}
		t.Fatalf("%s: never %q", id, want)
	}
	if d, known := get("a"); known {
		t.Errorf("known before it was read: %q", d)
	}
	until("a", "one")
	if len(reads) != 1 {
		t.Errorf("read %d times", len(reads))
	}
	w.put([]byte("mine")) // Rıhtım changes it: the first reading after it already has it
	if d, known := get("a"); !known || d != "mine" || len(reads) != 1 {
		t.Errorf("%q, %v, read %d times", d, known, len(reads))
	}
	text = "two"
	w.forget()
	until("a", "two")
	if d, known := get("b"); known {
		t.Errorf("another engine's: %q", d)
	}
}
