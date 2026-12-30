package stack

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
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

// logged are lines a second apart: 01, 02…
func logged(lines ...string) []logLine {
	out := []logLine{}
	for i, l := range lines {
		out = append(out, logLine{fmt.Sprintf("%02d", i+1), l})
	}
	return out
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
		w := why(c, by, "api", func(string) containerFacts { return containerFacts{exit: 1, log: logged("starting", tc.log, "bye")} })
		if tc.cause == "" && w.Cause != "" || !strings.Contains(w.Cause, tc.cause) || w.Certain != tc.certain || w.Origin != "" {
			t.Errorf("%s: %+v", tc.name, w)
		}
		if strings.Contains(strings.Join(w.Advice, " "), "{") || tc.name == "placeholder" && !strings.Contains(w.Advice[0], "recreate api") {
			t.Errorf("%s: %q", tc.name, w.Advice)
		}
		if tc.cause != "" && (len(w.Lines) != 1 || w.Lines[0] != tc.log || w.At != "02") {
			t.Errorf("%s: lines %q at %q", tc.name, w.Lines, w.At)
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
		return containerFacts{exit: 1, log: logged("connect ECONNREFUSED db:5432")}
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
	if got, at := lastWords(logged(lines...)); strings.Join(got, "|") != "ERROR one|fatal: two" || at != "03" {
		t.Errorf("%q at %q", got, at)
	}
	if got, at := lastWords(logged("one", "two")); strings.Join(got, "|") != "one|two" || at != "" {
		t.Errorf("%q at %q", got, at)
	}
}

// A fault that is over (a password since corrected) is not told again from the log before the last start.
func TestWhyLooksAtTheLastRun(t *testing.T) {
	old := StartMark + " 1\n2026-12-30T10:00:01.000000000Z starting\n2026-12-30T10:00:02.000000000Z FATAL: password authentication failed\n"
	now := StartMark + "\n2026-12-30T11:00:01.000000000Z starting\n"
	cases := []struct {
		name, log string
		restarts  int
		cause, at string
	}{
		{"another fault now", old + now + "2026-12-30T11:00:02.000000000Z connect ECONNREFUSED db:5433\n", 0, "db works now", "2026-12-30T11:00:02.000000000Z"},
		{"started by hand since, nothing wrong said yet", old + now, 0, "", ""},
		{"restarted by Docker, not yet as far as its fault", old + now, 4, "password", "2026-12-30T10:00:02.000000000Z"},
		{"restarted by Docker, an error not recognised", old + now + "2026-12-30T11:00:02.000000000Z ERROR boom\n", 4, "", "2026-12-30T11:00:02.000000000Z"},
	}
	for _, tc := range cases {
		c, by := whyWorkspace()
		w := why(c, by, "api", func(string) containerFacts {
			f := containerFacts{exit: 1, restarts: tc.restarts}
			f.log, f.earlier = lastRuns(tc.log)
			return f
		})
		if (tc.cause == "") != (w.Cause == "") || !strings.Contains(w.Cause, tc.cause) || w.At != tc.at {
			t.Errorf("%s: %+v", tc.name, w)
		}
	}
}

// Java and PostgreSQL's driver name the address, not the service.
func TestWhyKnowsAnAddress(t *testing.T) {
	const nets = "net 172.20.0.0/16\ndbdbdb 172.20.0.4/16\ndbdbdb \n"
	facts := func(line string) containerFacts {
		return containerFacts{exit: 1, log: logged(line), peer: func(ip string) (string, bool) { return peerIn(nets, netip.MustParseAddr(ip)) }}
	}
	cases := []struct{ name, line, dbWhere, cause, origin string }{
		{"a service that works", "Connection to 172.20.0.4:5433 refused.", WhereDocker, "though db works now", ""},
		{"a service that does not", "Connection to 172.20.0.4:5433 refused.", WhereDown, "", "db"},
		{"nothing there, and the one it needs is down", "Connection to 172.20.0.9:5433 refused.", WhereDown, "", "db"},
		{"nothing there", "Connection to 172.20.0.9:5433 refused.", WhereDocker, "where nothing runs now", ""},
		{"outside", "Connection to 10.1.2.3:5433 refused.", WhereDocker, "not a service of this workspace", ""},
		{"itself", "Connection to 127.0.0.1:5433 refused.", WhereDocker, "the container itself", ""},
	}
	for _, tc := range cases {
		c, by := whyWorkspace()
		by["db"] = ServiceStatus{Name: "db", Enabled: true, Where: tc.dbWhere, Container: &Container{ID: "dbdb", State: "running"}}
		w := why(c, by, "api", func(id string) containerFacts {
			if id == "dbdb" {
				return containerFacts{exit: 1}
			}
			return facts(tc.line)
		})
		if !strings.Contains(w.Cause, tc.cause) || w.Origin != tc.origin {
			t.Errorf("%s: %+v", tc.name, w)
		}
	}
}

func TestWhySignsAreTranslated(t *testing.T) {
	i18n.SetLang(i18n.Turkish)
	defer i18n.SetLang(i18n.English)
	for _, s := range logSigns {
		for _, text := range []string{s.cause, s.advice} {
			if text != "" && i18n.T(text) == text {
				t.Errorf("no Turkish in tr.go for %q", text)
			}
		}
	}
}

// Between two crashes the container runs, for seconds: that is not working.
func TestWhyOfOneThatKeepsRestarting(t *testing.T) {
	for _, looping := range []bool{true, false} {
		c, by := whyWorkspace()
		by["api"] = ServiceStatus{Name: "api", Enabled: true, Where: WhereDocker, Container: &Container{ID: "a", State: "running", Status: "Up 2 seconds"}}
		w := why(c, by, "api", func(string) containerFacts {
			f := containerFacts{restarts: 5, looping: looping}
			f.log, f.earlier = lastRuns(StartMark + " 1\n2026-12-30T10:00:02.000000000Z FATAL: password authentication failed\n" + StartMark + "\n2026-12-30T11:00:01.000000000Z starting\n")
			return f
		})
		if w.Working == looping || strings.Contains(w.Cause, "password") != looping {
			t.Errorf("looping %v: %+v", looping, w)
		}
	}
}
