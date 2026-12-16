package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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

func TestSectionUsesFileAnchors(t *testing.T) {
	data := []byte(`x-infra-env: &infra-env
  restart: unless-stopped
  environment:
    TZ: Europe/Istanbul
services:
  redis:
    <<: *infra-env
    image: redis:7
  db:
    image: postgres
`)
	text, err := Section(data, "services", "redis")
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(text, "redis:7", "redis:8", 1)
	out, err := ReplaceSection(data, edited, "services", "redis")
	if err != nil {
		t.Fatalf("an entry using its file's anchor: %v", err)
	}
	if !strings.Contains(string(out), "<<: *infra-env\n    image: redis:8") {
		t.Fatalf("not put back as written:\n%s", out)
	}
	var v struct {
		Services map[string]struct {
			Restart string `yaml:"restart"`
			Image   string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(out, &v); err != nil || v.Services["redis"].Restart != "unless-stopped" || v.Services["redis"].Image != "redis:8" {
		t.Fatalf("file after: %+v %v", v, err)
	}

	// Lists added to it keep the alias.
	out, err = AppendItem(data, []string{"services", "redis"}, []string{"volumes"}, "redis:/data")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "*infra-env") || !strings.Contains(string(out), "- redis:/data") || strings.Contains(string(out), anchorsKey) {
		t.Fatalf("AppendItem:\n%s", out)
	}

	// An anchor the file does not have either is still wrong, at the entry's own line.
	_, err = ReplaceSection(data, "redis:\n  <<: *nope\n", "services", "redis")
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown anchor: %v", err)
	}
	// A syntax error after the alias gives the entry's line, not the hidden prefix's.
	_, err = ReplaceSection(data, "redis:\n  <<: *infra-env\n  image: [x\n", "services", "redis")
	if err == nil || !strings.Contains(err.Error(), "line ") {
		t.Fatalf("syntax error: %v", err)
	}
	t.Log(err)
}
