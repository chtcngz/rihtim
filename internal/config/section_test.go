package config

import (
	"strings"
	"testing"
)

const sectionDoc = `# The stack
project: p
gateway:
  port: 80 # the port

services:
  # The API.
  api:
    image: a
    env:
      A: "1"   # kept

  # The web.
  web:
    image: w
repos: {}
`

func TestSection(t *testing.T) {
	got, err := Section([]byte(sectionDoc), "services", "api")
	if err != nil {
		t.Fatal(err)
	}
	if want := "api:\n  image: a\n  env:\n    A: \"1\"   # kept\n"; got != want {
		t.Errorf("api:\n%q\nwant\n%q", got, want)
	}
	if got, _ := Section([]byte(sectionDoc), "services", "web"); got != "web:\n  image: w\n" {
		t.Errorf("the last service: %q", got)
	}
	if got, _ := Section([]byte(sectionDoc), "gateway"); got != "gateway:\n  port: 80 # the port\n" {
		t.Errorf("gateway: %q", got)
	}
	if _, err := Section([]byte(sectionDoc), "services", "nope"); err == nil {
		t.Error("a missing service")
	}
}

func TestReplaceSection(t *testing.T) {
	out, err := ReplaceSection([]byte(sectionDoc), "api:\n  image: b\n  port: 8080\n", "services", "api")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sectionDoc, "  api:\n    image: a\n    env:\n      A: \"1\"   # kept\n", "  api:\n    image: b\n    port: 8080\n", 1)
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	if _, err := ReplaceSection([]byte(sectionDoc), "other:\n  image: b\n", "services", "api"); err == nil {
		t.Error("renaming must fail")
	}
	if _, err := ReplaceSection([]byte(sectionDoc), "api: [", "services", "api"); err == nil {
		t.Error("broken YAML must fail")
	}
	out, err = ReplaceSection([]byte("project: p\nservices:\n  a:\n    image: x\n"), "gateway:\n  kind: caddy\n", "gateway")
	if err != nil || !strings.HasSuffix(string(out), "    image: x\ngateway:\n  kind: caddy\n") {
		t.Errorf("a missing gateway is added: %v\n%s", err, out)
	}
	c, err := Parse(out, t.TempDir(), Vars(nil, nil))
	if err != nil || c.Gateway.Kind != Caddy {
		t.Errorf("parses: %v", err)
	}
}
