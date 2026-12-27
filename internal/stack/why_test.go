package stack

import (
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

func whyWorkspace() (*config.Config, map[string]ServiceStatus) {
	c := &config.Config{Services: config.Services{
		{Name: "web", Compose: map[string]any{"depends_on": []any{"api"}}},
		{Name: "api", Compose: map[string]any{"depends_on": map[string]any{"db": map[string]any{"condition": "service_healthy"}}}},
		{Name: "db", Compose: map[string]any{"container_name": "acme-db"}},
	}}
	return c, map[string]ServiceStatus{
		"web": {Name: "web", Enabled: true, Where: WhereMissing},
		"api": {Name: "api", Enabled: true, Where: WhereDown, Container: &Container{ID: "api", State: "exited", Status: "Exited (1)", ExitCode: 1}},
		"db":  {Name: "db", Enabled: true, Where: WhereDocker, Container: &Container{ID: "db", State: "running", Health: "healthy"}},
	}
}

func TestWhyFromTheLog(t *testing.T) {
	cases := []struct {
		name, log, cause string
		certain          bool
	}{
		{"refused password", `FATAL: password authentication failed for user "x"`, "refused its user name or password", true},
		{"localhost", "dial tcp 127.0.0.1:5432: connect: connection refused", "the container itself", true},
		{"node localhost", "Error: connect ECONNREFUSED ::1:5432", "the container itself", true},
		{"a service that works", "Error: connect ECONNREFUSED db:5433", "db works now", false},
		{"its container's name", "Connection to acme-db:5433 refused. Check that the hostname", "db works now", false},
		{"unknown host", "java.net.UnknownHostException: databse", `"databse"`, true},
		{"unknown host in node", "getaddrinfo ENOTFOUND databse", `"databse"`, true},
		{"outside", "dial tcp mail.acme.com:25: connect: connection refused", "not a service of this workspace", false},
		{"placeholder", "Could not resolve placeholder 'api.key' in value", "setting it needs is not given", true},
		{"memory", "java.lang.OutOfMemoryError: Java heap space", "ran out of the memory", true},
		{"nothing known", "boom happened", "", false},
	}
	for _, tc := range cases {
		c, by := whyWorkspace()
		w := why(c, by, "api", func(string) containerFacts { return containerFacts{exit: 1, log: []string{"starting", tc.log, "bye"}} })
		if tc.cause == "" && w.Cause != "" || !strings.Contains(w.Cause, tc.cause) || w.Certain != tc.certain || w.Origin != "" {
			t.Errorf("%s: %+v", tc.name, w)
		}
		if strings.Contains(strings.Join(w.Advice, " "), "{") || tc.name == "placeholder" && !strings.Contains(w.Advice[0], "recreate api") {
			t.Errorf("%s: %q", tc.name, w.Advice)
		}
		if tc.cause != "" && (len(w.Lines) != 1 || w.Lines[0] != tc.log) {
			t.Errorf("%s: lines %q", tc.name, w.Lines)
		}
	}
}

func TestWhyFollowsTheServicesItNeeds(t *testing.T) {
	c, by := whyWorkspace()
	by["db"] = ServiceStatus{Name: "db", Enabled: true, Where: WhereDown, Container: &Container{ID: "db", State: "exited", ExitCode: 137}}
	w := why(c, by, "web", func(id string) containerFacts {
		if id == "db" {
			return containerFacts{exit: 137, oom: true}
		}
		return containerFacts{exit: 1, log: []string{"connect ECONNREFUSED db:5432"}}
	})
	if w.Service != "web" || w.Origin != "db" || strings.Join(w.Path, ">") != "web>api>db" || !strings.Contains(w.Cause, "out of memory") {
		t.Errorf("%+v", w)
	}
}

func TestWhyWithoutALog(t *testing.T) {
	cases := []struct {
		ss    ServiceStatus
		facts containerFacts
		want  string
	}{
		{ServiceStatus{Where: WhereStopped}, containerFacts{}, "was stopped"},
		{ServiceStatus{Where: WhereOff}, containerFacts{}, "turned off"},
		{ServiceStatus{Where: WherePinned, LocalPort: 8081}, containerFacts{}, "8081"},
		{ServiceStatus{Where: WhereHost, LocalPort: 8081}, containerFacts{}, "own machine"},
		{ServiceStatus{Where: WhereDocker, Container: &Container{State: "running"}}, containerFacts{}, "works"},
		{ServiceStatus{Where: WhereDocker, Container: &Container{State: "running", Health: "unhealthy"}}, containerFacts{probe: "404"}, "healthcheck fails"},
		{ServiceStatus{Where: WhereDocker, Container: &Container{State: "running", Health: "starting"}}, containerFacts{}, "still starting"},
		{ServiceStatus{Where: WhereMissing, Container: &Container{State: "created"}}, containerFacts{err: "Bind for 0.0.0.0:80 failed: port is already allocated"}, "used by another program"},
		{ServiceStatus{Where: WhereDown, Container: &Container{State: "exited"}}, containerFacts{exit: 127}, "command not found"},
	}
	for _, tc := range cases {
		c, by := whyWorkspace()
		tc.ss.Name, tc.ss.Enabled = "db", true
		by["db"] = tc.ss
		if w := why(c, by, "db", func(string) containerFacts { return tc.facts }); !strings.Contains(w.Cause, tc.want) {
			t.Errorf("%s: %q", tc.want, w.Cause)
		}
	}
}

func TestLastWordsAndLogLines(t *testing.T) {
	lines := LogLines("\x1b[31mERROR one\x1b[0m\r\n\nfine\nfatal: two\n")
	if strings.Join(lines, "|") != "ERROR one|fine|fatal: two" {
		t.Fatalf("%q", lines)
	}
	if got := strings.Join(lastWords(lines), "|"); got != "ERROR one|fatal: two" {
		t.Errorf("%q", got)
	}
}
