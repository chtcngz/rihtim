package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookupOf(vars map[string]string) Lookup {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func TestInterpolate(t *testing.T) {
	vars := lookupOf(map[string]string{"A": "a", "EMPTY": "", "B": "b"})
	cases := map[string]string{
		"plain":                  "plain",
		"$A-${A}":                "a-a",
		"${MISSING:-def}":        "def",
		"${EMPTY:-def}":          "def",
		"${EMPTY-def}":           "",
		"${MISSING-def}":         "def",
		"${MISSING:-${B:-x}}/y":  "b/y",
		"${MISSING:-${NONE:-x}}": "x",
		"$$MODULE and $$":        "$MODULE and $",
		"cost: 5$":               "cost: 5$",
		"${A:-x-y}":              "a",
		"${MISSING:-a:b}":        "a:b",
		"$MISSING.":              ".",
	}
	for in, want := range cases {
		got, err := Interpolate(in, vars)
		if err != nil || got != want {
			t.Errorf("Interpolate(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"${MISSING:?give it}", "${EMPTY:?}", "${A", "${1A}"} {
		if _, err := Interpolate(in, vars); err == nil {
			t.Errorf("Interpolate(%q): want an error", in)
		}
	}
	if _, err := Interpolate("${MISSING?give it}", vars); err == nil || !strings.Contains(err.Error(), "give it") {
		t.Errorf("required message lost: %v", err)
	}
}

func TestAnEmptyConfigSaysSo(t *testing.T) {
	for _, text := range []string{"", "\n# nothing yet\n"} {
		if _, err := Parse([]byte(text), t.TempDir(), nil); err == nil || err.Error() != "rihtim.yaml is empty" {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestParseDotenv(t *testing.T) {
	values, err := ParseDotenv(strings.NewReader("\ufeff# comment\r\nA=1\r\nexport B = two words # note\nC='lit $x # no'\nD=\"q\\\"n\\n\"\nE=\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "lit $x # no", "D": "q\"n\n", "E": ""}
	for k, v := range want {
		if values[k] != v {
			t.Errorf("%s = %q, want %q", k, values[k], v)
		}
	}
	if _, err := ParseDotenv(strings.NewReader("not a pair\n")); err == nil {
		t.Error("want an error for a line without =")
	}
}

// Keys docker compose takes (- . [ ]) and comments wherever they may stand.
func TestParseDotenvComposeKeysAndComments(t *testing.T) {
	src := `# profiles
CONFIG_PROFILE=foas
REALM=foas   # the realm
GOLGE_HOST=local.example.com
  # indented comment
#ikas=off
core=infra,golge
ikas=announce
ikas-tkm=announce	# tab, then a comment
ikas-say=announce
foas=midas,user-sync
COMPOSE_PROFILES="core,{foas}" # quoted, then a comment
COLOR=#fff
EMPTY= # nothing but a comment
app.name[0]=x
export   SPACED=1
`
	values, err := ParseDotenv(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"CONFIG_PROFILE": "foas", "REALM": "foas", "GOLGE_HOST": "local.example.com",
		"core": "infra,golge", "ikas": "announce", "ikas-tkm": "announce", "ikas-say": "announce",
		"foas": "midas,user-sync", "COMPOSE_PROFILES": "core,{foas}", "COLOR": "#fff", "EMPTY": "",
		"app.name[0]": "x", "SPACED": "1",
	}
	for k, v := range want {
		if got, ok := values[k]; !ok || got != v {
			t.Errorf("%s = %q (set %v), want %q", k, got, ok, v)
		}
	}
	if len(values) != len(want) {
		t.Errorf("got %d keys, want %d: %v", len(values), len(want), values)
	}
	for _, bad := range []string{"two words=1\n", "a$b=1\n", "=1\n"} {
		if _, err := ParseDotenv(strings.NewReader(bad)); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestVarsPrecedence(t *testing.T) {
	vars := Vars(map[string]string{"X": "dotenv", "Y": "dotenv"}, []string{"X=process", "BAD-NAME=1"})
	if vars["X"] != "process" || vars["Y"] != "dotenv" {
		t.Errorf("process environment must win over .env: %v", vars)
	}
	if vars[DeveloperVar] == "" {
		t.Error("DEVELOPER must always be set")
	}
	if _, ok := vars["BAD-NAME"]; ok {
		t.Error("names that are not variable names are skipped")
	}
}

func TestDeveloperIsSanitized(t *testing.T) {
	for in, want := range map[string]string{`CORP\Ayşe Yılmaz`: "ay-e-y-lmaz", "John.Doe": "john-doe", "___": "dev"} {
		t.Setenv("USER", in)
		if got := Developer(); got != want {
			t.Errorf("Developer() for %q = %q, want %q", in, got, want)
		}
	}
}

func TestRepositoryConfigLoads(t *testing.T) {
	root, _ := filepath.Abs("../../examples/microservices")
	data, err := os.ReadFile(filepath.Join(root, FileName))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data, root, Vars(nil, []string{"DEVELOPER=ayse", "GATEWAY_PORT=8080"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Gateway.Port != 8080 {
		t.Errorf("gateway port from the environment: got %d", c.Gateway.Port)
	}
	order := c.Service("order")
	if order == nil || order.Name != "order-service" {
		t.Fatal("order-service by its short name")
	}
	if order.Build.Ref != "main" {
		t.Errorf("an empty service ref falls back to the repo's: %q", order.Build.Ref)
	}
	if g, _ := order.Env.Get("ORDER_KAFKA_GROUP"); g != "order-service-local-ayse" {
		t.Errorf("group: %q", g)
	}
	if v, _ := c.Service("kafka").Env.Get("KAFKA_GROUP_MIN_SESSION_TIMEOUT_MS"); v != "3000" {
		t.Errorf("numbers are kept as written: %q", v)
	}
	if c.Service("ui").IsEnabled() || !c.Service("postgres").IsEnabled() {
		t.Error("enabled defaults to true, samples are off")
	}
	if c.Services[0].Name != "postgres" {
		t.Errorf("services keep the file's order, first: %s", c.Services[0].Name)
	}
	if df := c.Builders["maven-module"].Dockerfile; !strings.Contains(df, `-pl "$MODULE"`) {
		t.Errorf("$$ becomes $: %s", df)
	}
}

func TestValidation(t *testing.T) {
	cases := map[string]string{
		"no image": `
project: p
services:
  a: {port: 1}`,
		"route without port": `
project: p
services:
  a: {image: x, route: /a}`,
		"duplicate route": `
project: p
services:
  a: {image: x, route: /a, port: 1}
  b: {image: x, route: /a, port: 1}`,
		"switch without local port": `
project: p
services:
  a: {image: x, switch: true}`,
		"short name taken": `
project: p
services:
  a: {image: x}
  b: {image: x, short: a}`,
		"unknown repo": `
project: p
services:
  a: {build: {repo: r, dockerfile: Dockerfile}}`,
		"compose environment": `
project: p
services:
  a: {image: x, compose: {environment: {A: 1}}}`,
		"reserved name": `
project: p
services:
  gateway: {image: x}`,
		"bad project": `
project: My Stack
services:
  a: {image: x}`,
	}
	for name, doc := range cases {
		if _, err := Parse([]byte(doc), "/tmp", Vars(nil, nil)); err == nil {
			t.Errorf("%s: want a validation error", name)
		}
	}
	if _, err := Parse([]byte("project: p\nservices:\n  a: {image: x, route: /a, port: 1, enabled: false}\n  b: {image: x, route: /a, port: 1}\n"), "/tmp", Vars(nil, nil)); err != nil {
		t.Errorf("a disabled service's route is free: %v", err)
	}
}

func TestEnabledFromVariable(t *testing.T) {
	doc := "project: p\nservices:\n  a:\n    image: x\n    enabled: ${A_ON:-false}\n"
	c, err := Parse([]byte(doc), "/tmp", Vars(nil, []string{"A_ON=true"}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Services[0].IsEnabled() {
		t.Error("enabled from a variable")
	}
}

func TestPairsWith(t *testing.T) {
	p := Pairs{{"A", "1"}, {"B", "2"}}.With(map[string]string{"B": "x", "D": "4", "C": "3"})
	got := []string{}
	for _, pair := range p {
		got = append(got, pair.Key+"="+pair.Value)
	}
	if strings.Join(got, ",") != "A=1,B=x,C=3,D=4" {
		t.Errorf("got %v", got)
	}
}

func TestEnvFilesUnderEnv(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "envs"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "envs", "a.env"), []byte("A=1\nB=${HOST:-h}\nC=file\n"), 0o644)
	data := []byte(`project: p
services:
  s:
    image: x
    env_files: [./envs/a.env]
    env:
      C: yaml
      D: d
`)
	c, err := Parse(data, root, Vars(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	s := c.Service("s")
	want := []string{"A=1", "B=h", "C=yaml", "D=d"}
	if len(s.Env) != len(want) {
		t.Fatalf("env: %v", s.Env)
	}
	for i, p := range s.Env {
		if p.Key+"="+p.Value != want[i] {
			t.Errorf("env[%d] = %s=%s, want %s", i, p.Key, p.Value, want[i])
		}
	}
	if s.EnvSources["A"] != "./envs/a.env" || s.EnvSources["C"] != "rihtim.yaml" {
		t.Errorf("sources: %v", s.EnvSources)
	}
	if c.Gateway.Kind != Traefik {
		t.Errorf("default gateway: %s", c.Gateway.Kind)
	}
	if _, err := Parse([]byte("project: p\nservices:\n  s:\n    image: x\n    env_files: [missing.env]\n"), root, Vars(nil, nil)); err == nil {
		t.Error("a missing env file must fail")
	}
}
