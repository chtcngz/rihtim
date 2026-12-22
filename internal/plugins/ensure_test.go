package plugins

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestComposeImage(t *testing.T) {
	compose := `services:
  akhq:
    image: tchiotludo/akhq:${AKHQ_VERSION:-0.29.2}
    ports:
      - "8080"
  other:
    image: "redis:$REDIS_TAG"
`
	cases := []struct {
		service string
		env     map[string]string
		want    string
	}{
		{"akhq", nil, "tchiotludo/akhq:0.29.2"},
		{"akhq", map[string]string{"AKHQ_VERSION": "0.30.0"}, "tchiotludo/akhq:0.30.0"},
		{"other", map[string]string{"REDIS_TAG": "7"}, "redis:7"},
		{"missing", nil, ""},
	}
	for _, c := range cases {
		if got := composeImage(compose, c.service, c.env); got != c.want {
			t.Errorf("composeImage(%s, %v) = %q, want %q", c.service, c.env, got, c.want)
		}
	}
	env := parseEnv("# Written by Rıhtım.\nAKHQ_VERSION=0.29.2\n\nAKHQ_PORT = \"8085\"\n")
	if env["AKHQ_VERSION"] != "0.29.2" || env["AKHQ_PORT"] != "8085" || len(env) != 2 {
		t.Fatalf("parseEnv: %v", env)
	}
}

// The catalog's extensions name their image, with the version Rıhtım installs.
func TestInstalledImage(t *testing.T) {
	m := New(t.TempDir())
	for _, p := range Catalog() {
		if got := m.image(p); got != "" {
			t.Fatalf("%s not installed: %q", p.ID, got)
		}
		if err := m.writeFiles(p, &Installed{Version: p.Version, Port: p.Port}); err != nil {
			t.Fatal(err)
		}
		got := m.image(p)
		if got == "" || !strings.HasSuffix(got, ":"+p.Version) {
			t.Errorf("%s: image %q, version %s", p.ID, got, p.Version)
		}
	}
}

// A pull that fails is kept on the card (the problem, and that it was a pull) until one succeeds.
func TestEnsureKeepsAPullFailure(t *testing.T) {
	m := New(t.TempDir())
	p := Catalog()[0]
	inst := &Installed{Version: p.Version, Port: p.Port}
	if err := m.writeFiles(p, inst); err != nil {
		t.Fatal(err)
	}
	st := m.load()
	st.Plugins[p.ID] = inst
	if err := m.save(st); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := m.ensure(context.Background(), p, &out); err != nil {
		t.Fatalf("no Ensure: %v", err)
	}

	var asked []string
	fail := true
	m.Ensure = func(_ context.Context, image, reason string, _ io.Writer) error {
		asked = append(asked, image+" for "+reason)
		if fail {
			return errors.New("nexus.corp:8082: manifest unknown")
		}
		return nil
	}
	if err := m.ensure(context.Background(), p, &out); err == nil {
		t.Fatal("no error")
	}
	got := m.load().Plugins[p.ID]
	if !got.PullFailed || !strings.Contains(got.Problem, "Could not pull "+m.image(p)+": nexus.corp:8082: manifest unknown") {
		t.Fatalf("%+v", got)
	}
	if len(asked) != 1 || asked[0] != m.image(p)+" for extension "+p.Name {
		t.Fatalf("asked %v", asked)
	}

	fail = false
	if err := m.ensure(context.Background(), p, &out); err != nil {
		t.Fatal(err)
	}
	if got := m.load().Plugins[p.ID]; got.PullFailed || got.Problem != "" {
		t.Fatalf("not cleared: %+v", got)
	}
}
