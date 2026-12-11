package stack

import (
	"strings"
	"testing"
)

const localRunYAML = `# The workspace.
project: demo
compose:
  files:
    - docker-compose.yml
services:
  api:
    group: backend # its group
    local_port: 8081
    host_env:
      # where the database is
      DB_URL: jdbc:postgresql://localhost:5432/app
  web:
    enabled: false
`

// The Switch tab's fields go into the service's entry; its other keys, their comments and the rest of
// the file stay as they are.
func TestWriteLocalRun(t *testing.T) {
	out, err := writeLocalRun([]byte(localRunYAML), "api", LocalRunInput{
		Switch: true, LocalPort: 18081,
		Env: []LocalEnvPair{{"DB_URL", "jdbc:postgresql://localhost:15432/app"}, {"DEBUG", "true"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"# The workspace.\n",
		"    group: backend # its group\n",
		"    local_port: 18081\n",
		"    switch: true\n",
		"      # where the database is\n      DB_URL: jdbc:postgresql://localhost:15432/app\n",
		`      DEBUG: "true"` + "\n",
		"  web:\n    enabled: false\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	set, err := serviceSettings(out, "api")
	if err != nil {
		t.Fatal(err)
	}
	if !set.Switch || set.LocalPort == nil || *set.LocalPort != 18081 || len(set.HostEnv) != 2 {
		t.Errorf("read back: %+v", set)
	}
	if v, _ := set.HostEnv.Get("DEBUG"); v != "true" {
		t.Errorf("DEBUG is a string: %q", v)
	}

	// Off: the keys go, the entry and its other keys stay.
	out, err = writeLocalRun(out, "api", LocalRunInput{})
	if err != nil {
		t.Fatal(err)
	}
	got = string(out)
	if strings.Contains(got, "switch") || strings.Contains(got, "local_port") || strings.Contains(got, "host_env") {
		t.Errorf("not taken out:\n%s", got)
	}
	if !strings.Contains(got, "  api:\n    group: backend # its group\n") {
		t.Errorf("the entry's other keys:\n%s", got)
	}
}

// A service rihtim.yaml has no entry for gets one; a file with no services: gets that too.
func TestWriteLocalRunNewEntry(t *testing.T) {
	out, err := writeLocalRun([]byte(localRunYAML), "worker", LocalRunInput{LocalPort: 9000})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "  worker:\n    local_port: 9000\n") {
		t.Errorf("%s", out)
	}
	out, err = writeLocalRun([]byte("project: demo\n"), "api", LocalRunInput{Switch: true, LocalPort: 8081})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "services:\n  api:\n") || !strings.Contains(string(out), "    switch: true\n") {
		t.Errorf("%s", out)
	}
	// An entry with nothing under it.
	out, err = writeLocalRun([]byte("services:\n  api:\n"), "api", LocalRunInput{LocalPort: 8081})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "services:\n  api:\n    local_port: 8081\n" {
		t.Errorf("%q", out)
	}
}
