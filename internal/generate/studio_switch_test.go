package generate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
	"gopkg.in/yaml.v3"
)

type switchRoutesFile struct {
	HTTP struct {
		Routers     map[string]map[string]any
		Middlewares map[string]map[string]any
		Services    map[string]struct {
			LoadBalancer struct{ Servers []struct{ URL string } } `yaml:"loadBalancer"`
			Weighted     map[string]any
		}
	}
	TLS map[string]any
}

// runSwitch runs the switch's script until it has written the routes, with stand-ins for docker
// and nc: the ports of listening are open on the developer's machine.
func runSwitch(t *testing.T, script, studio string, env []string, listening ...int) switchRoutesFile {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the switch runs in a Linux container")
	}
	dir := t.TempDir()
	bin, routes, stateDir := filepath.Join(dir, "bin"), filepath.Join(dir, "routes"), filepath.Join(dir, "state")
	for _, d := range []string{bin, routes, stateDir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	open := " "
	for _, p := range listening {
		open += fmt.Sprint(p, " ")
	}
	write(filepath.Join(bin, "nc"), "#!/bin/sh\nfor p; do :; done\ncase '"+open+"' in *\" $p \"*) exit 0;; esac\nexit 1\n")
	write(filepath.Join(bin, "docker"), "#!/bin/sh\n[ \"$1\" = inspect ] && echo p\nexit 0\n")
	write(filepath.Join(bin, "hostname"), "#!/bin/sh\necho switch\n")
	if studio != "" {
		write(filepath.Join(stateDir, studioRoutesFile), studio)
	}
	script = strings.NewReplacer("/state/", stateDir+"/", "=/routes", "="+routes, "/tmp/switch", filepath.Join(dir, "work")).Replace(script)
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GATEWAY_KIND=traefik", "SWITCH_INTERVAL=0.1"), env...)
	var log strings.Builder
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var data []byte
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && len(data) == 0; time.Sleep(20 * time.Millisecond) {
		data, _ = os.ReadFile(filepath.Join(routes, "rihtim.yml"))
	}
	cmd.Process.Kill()
	cmd.Wait()
	if entries, _ := os.ReadDir(routes); len(entries) != 1 {
		// An older rihtim's switch writes rihtim.yml only: a rule elsewhere would outlive it.
		t.Errorf("the routes are in more than rihtim.yml: %v", entries)
	}
	var out switchRoutesFile
	if err := yaml.Unmarshal(data, &out); err != nil || len(data) == 0 {
		t.Fatalf("%v\n%s\n%s", err, data, log.String())
	}
	// Traefik refuses the whole file for an empty section.
	for _, section := range []string{"routers:\n", "middlewares:\n", "services:\n"} {
		if i := strings.Index(string(data), "  "+section); i >= 0 && !strings.HasPrefix(string(data)[i+2+len(section):], "    ") {
			t.Errorf("empty section %s:\n%s", section, data)
		}
	}
	return out
}

func (f switchRoutesFile) url(service string) string {
	if s := f.HTTP.Services[service].LoadBalancer.Servers; len(s) == 1 {
		return s[0].URL
	}
	return ""
}

func studioSwitchConfig(t *testing.T) *config.Config {
	return &config.Config{Root: t.TempDir(), Project: "p", Gateway: config.Gateway{Kind: config.Traefik, Port: 80}, Services: config.Services{
		{Name: "api", Port: 8000, LocalPort: 5001, Route: "/api", Switch: true, Image: "x"},
		{Name: "kept", Port: 8000, LocalPort: 5002, Image: "x"}, // the switch leaves it alone
		{Name: "user-a", Port: 8000, LocalPort: 5003, Route: "/user", Switch: true, Image: "x", Profiles: []string{"a"}},
		{Name: "user-b", Port: 8000, Route: "/user", Image: "x", Profiles: []string{"b"}},
	}}
}

// The switch stops a service's container while it runs on the developer's machine. A rule that
// named the container would answer nothing then: it goes where the service's own route goes.
func TestStudioRulesFollowTheSwitch(t *testing.T) {
	c := studioSwitchConfig(t)
	plan, err := BaseTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	const rev = 4102444800000 // 2100: the timed rules are on
	out, err := StudioCompile(c, plan, StudioPolicy{RevisionID: rev, Rules: []StudioRule{
		{Name: "docker", Path: "/d", Mode: "docker", Target: "api", Priority: 10, Strip: true, Header: "X-A", Value: `a"b\c d # until 1`},
		{Name: "kept", Path: "/k", Mode: "docker", Target: "kept", Priority: 10},
		{Name: "split", Path: "/s", Mode: "split", Target: "kept", Secondary: "api", Percent: 30, Priority: 10},
		{Name: "ide", Path: "/i", Mode: "ide", Target: "kept", Priority: 10},
		{Name: "slow", Path: "/c", Mode: "chaos", Target: "api", Status: 503, Seconds: 60, Priority: 10},
		{Name: "mock", Path: "/m", Mode: "mock", Status: 200, Seconds: 60, Priority: 10},
		{Name: "tls", Path: "/t", Host: "a.localhost", Mode: "docker", Target: "kept", Priority: 10, TLS: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Agents[0].Local != "http://host.docker.internal:5001" || out.Agents[1].Local != "" {
		t.Errorf("the agent does not know where the service goes: %+v", out.Agents)
	}
	st := state.State{Profiles: []string{"b"}}
	env := []string{"GATEWAY_ROUTES=" + strings.Join(switchRoutes(c, st), " ")}
	name := func(rule string) string { return fmt.Sprintf("studio-%s-%d", rule, int64(rev)) }
	const container, ide = "http://api:8000", "http://host.docker.internal:5001"
	for _, tc := range []struct {
		open []int
		api  string
	}{{nil, container}, {[]int{5001, 5002}, ide}} {
		got := runSwitch(t, switchScript, out.Routes, env, tc.open...)
		for service, want := range map[string]string{
			name("docker"): tc.api, name("split") + "-b": tc.api, "rihtim-api": tc.api,
			name("kept"): "http://kept:8000", name("split") + "-a": "http://kept:8000",
			name("ide"): "http://host.docker.internal:5002", name("mock"): "http://" + StudioAgent + ":8105",
			// The variant whose profile is on keeps its route (user-a has the same one).
			"rihtim-user-b": "http://user-b:8000",
		} {
			if got.url(service) != want {
				t.Errorf("open %v: %s goes to %q, want %q", tc.open, service, got.url(service), want)
			}
		}
		if len(got.HTTP.Routers) != 9 || got.HTTP.Services["rihtim-user-a"].LoadBalancer.Servers != nil {
			t.Errorf("open %v: routers %v", tc.open, got.HTTP.Routers)
		}
		if rule := got.HTTP.Routers["studio-docker"]["rule"]; rule != "PathPrefix(`/d`) && Header(`x-a`,`a\"b\\c d # until 1`)" {
			t.Errorf("rule: %v", rule)
		}
		if got.HTTP.Middlewares[name("docker")+"-strip"] == nil || got.HTTP.Middlewares["rihtim-strip-api"] == nil || got.TLS["certificates"] == nil {
			t.Errorf("middlewares %v, tls %v", got.HTTP.Middlewares, got.TLS)
		}
	}
}

// Timed rules end by themselves, whatever is left beside them; without a rule there is nothing of
// Studio in the routes.
func TestSwitchRetiresTimedStudioRules(t *testing.T) {
	c := studioSwitchConfig(t)
	plan, err := BaseTraefik(c)
	if err != nil {
		t.Fatal(err)
	}
	mock := StudioRule{Name: "mock", Path: "/m", Mode: "mock", Status: 200, Seconds: 60, Priority: 10}
	compile := func(at time.Time, rules ...StudioRule) string {
		out, err := StudioCompile(c, plan, StudioPolicy{RevisionID: at.UnixMilli(), Rules: rules})
		if err != nil {
			t.Fatal(err)
		}
		return out.Routes
	}
	now := time.Now()
	docker := StudioRule{Name: "docker", Path: "/d", Mode: "docker", Target: "api", Priority: 10}
	routes := []string{"GATEWAY_ROUTES=" + strings.Join(switchRoutes(c, state.State{}), " ")}
	for name, tc := range map[string]struct {
		studio string
		env    []string
		want   []string
	}{
		"on, no other route":     {compile(now, mock), nil, []string{"studio-mock"}},
		"over, no other route":   {compile(now.Add(-time.Hour), mock), nil, nil},
		"over, beside a lasting": {compile(now.Add(-time.Hour), mock, docker), nil, []string{"studio-docker"}},
		"over, beside routes":    {compile(now.Add(-time.Hour), mock), routes, []string{"rihtim-api", "rihtim-user-a"}},
		"no rule":                {"", routes, []string{"rihtim-api", "rihtim-user-a"}},
	} {
		var got []string
		for r := range runSwitch(t, switchScript, tc.studio, tc.env).HTTP.Routers {
			got = append(got, r)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// A rule can name a variant whose profile is off: that is said, not refused.
func TestStudioOffWarnings(t *testing.T) {
	c := studioSwitchConfig(t)
	st := state.State{Profiles: []string{"b"}}
	rules := []StudioRule{
		{Name: "on", Mode: "docker", Target: "user-b"},
		{Name: "off", Mode: "docker", Target: "user-a"},
		{Name: "second", Mode: "split", Target: "user-b", Secondary: "user-a"},
		{Name: "unused", Mode: "docker", Target: "user-b", Secondary: "user-a"},
		{Name: "ide", Mode: "ide", Target: "user-a"},
		{Name: "disabled", Mode: "docker", Target: "user-a", Disabled: true},
	}
	got := strings.Join(StudioOffWarnings(c, st, StudioPolicy{Rules: rules}), "\n")
	if strings.Count(got, "user-a is off") != 2 || !strings.Contains(got, "off: ") || !strings.Contains(got, "second: ") {
		t.Errorf("warnings: %q", got)
	}
}

func TestStudioStoreKeepsTenRevisions(t *testing.T) {
	var s StudioStore
	for i := range 12 {
		s = s.Next(StudioPolicy{Rules: []StudioRule{{Name: fmt.Sprint("r", i)}}})
	}
	if len(s.History) != 10 || s.Current.Rules[0].Name != "r11" || s.History[0].Rules[0].Name != "r10" || s.History[0].RevisionID >= s.Revision || s.Current.RevisionID != s.Revision {
		t.Errorf("%+v", s)
	}
}

// Settings saved by a build that could keep the container beside the IDE: the switch is not told.
func TestStudioIgnoresSavedParallel(t *testing.T) {
	c := studioSwitchConfig(t)
	if err := os.MkdirAll(filepath.Dir(StudioPath(c)), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := `{"Revision":1,"Current":{"Rules":[{"Name":"ide","Path":"/i","Mode":"ide","Target":"api","Priority":10,"Parallel":true}]}}`
	if err := os.WriteFile(StudioPath(c), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanTraefik(c)
	if err != nil || !strings.Contains(plan.Studio.Routes, "router studio-ide") || strings.Contains(strings.ToLower(plan.Studio.Routes), "parallel") {
		t.Errorf("%v: %s", err, plan.Studio.Routes)
	}
}
