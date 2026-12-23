package lab

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestInspect(t *testing.T) {
	c := &config.Config{Project: "dev", Services: config.Services{
		{Name: "api", LocalPort: 9000, Env: config.Pairs{
			{Key: "DB_URL", Value: "postgres://db:5432/x"}, {Key: "EMPTY", Value: ""}, {Key: "PASSWORD", Value: "sensitive"},
			{Key: "OTHER", Value: "http://db2:80"}, {Key: "QUEUE", Value: "amqp://broker:5672"},
		}, HostEnv: config.Pairs{{Key: "PASSWORD", Value: "local-secret"}}, Compose: map[string]any{"depends_on": []any{"cache", "gone"}}},
		{Name: "db"}, {Name: "cache", Compose: map[string]any{"depends_on": map[string]any{"db": map[string]any{}}}},
		{Name: "rabbit", Compose: map[string]any{"container_name": "broker"}},
	}}
	m := Inspect(c, state.State{})
	raw, _ := json.Marshal(m)
	if strings.Contains(string(raw), "sensitive") || strings.Contains(string(raw), "local-secret") {
		t.Fatal("a value leaked")
	}
	s := m.Services[0]
	// A container_name is a name of the service too; db2 is not db.
	want := []Link{{"cache", "depends_on"}, {"db", "env: DB_URL"}, {"gone", "depends_on"}, {"rabbit", "env: QUEUE"}}
	if !slices.Equal(s.Links, want) {
		t.Fatal(s.Links)
	}
	if !slices.Equal(m.Services[2].Links, []Link{{"db", "depends_on"}}) {
		t.Fatal(m.Services[2].Links)
	}
	if e := s.Env[1]; e.Key != "EMPTY" || e.Docker != empty || e.IDE != absent || e.Comparison != oneSided {
		t.Fatal(e)
	}
	// What the window reads is a list, never null.
	if strings.Contains(string(raw), "null") {
		t.Fatal(string(raw))
	}
}

// An app override (state) counts, and the IDE gets the addresses of this machine.
func TestInspectOverrides(t *testing.T) {
	c := &config.Config{Compose: &config.ComposeProject{}, Services: config.Services{
		{Name: "api", Env: config.Pairs{{Key: "MODE", Value: "a"}, {Key: "DB", Value: "postgres://db:5432/x"}}},
		{Name: "db", Port: 5432, LocalPort: 5432, Compose: map[string]any{"ports": []any{"15432:5432"}}},
	}}
	env := Inspect(c, state.State{Env: map[string]map[string]string{"api": {"NEW": "x"}}}).Services[0].Env
	if len(env) != 3 || env[0].Key != "DB" || env[0].Comparison != different || env[1].Comparison != equal || env[2].Key != "NEW" {
		t.Fatal(env)
	}
}

func TestPortOwnership(t *testing.T) {
	c := &config.Config{Services: config.Services{
		{Name: "one", LocalPort: 9000, Compose: map[string]any{"ports": []any{"127.0.0.1:8000:80", "10.0.0.1:8001:80", "8002:80/udp", "8003:80"}}},
		{Name: "two", LocalPort: 9000},
	}}
	for port, want := range map[int]bool{9000: false, 8001: false, 8002: false, 8000: true, 8003: true, 1: false} {
		if Allows(c, "one", port) != want {
			t.Errorf("port %d: want %v", port, want)
		}
	}
	if Allows(c, "two", 8000) {
		t.Error("another service's port")
	}
}

func TestDiagnostics(t *testing.T) {
	hosts := map[string]string{"db": "db"}
	for in, want := range map[[2]string]string{
		{"DB_HOST", "db"}: "", {"DB_HOST", "localhost"}: warnLoopback, {"DB_HOST", ""}: warnEmptyHost, {"DB_HOST", "dv"}: warnOtherHost,
		{"DB_HOST", "db.example.com"}: "", {"HTTP_PORT", "80a"}: warnPort, {"HTTP_PORT", "8080"}: "", {"PORT", "70000"}: warnPort,
		{"API_URL", "http://db:80/x"}: "", {"API_URL", "http://127.0.0.1:80"}: warnLoopback, {"API_URL", "http://"}: warnURL,
		{"API_URL", "${BASE}/x"}: warnUnresolved, {"NAME", "localhost"}: "",
	} {
		if got := diagnostics(hosts, in[0], in[1]); got != want {
			t.Errorf("%s=%s: %q, want %q", in[0], in[1], got, want)
		}
	}
}

// A key given twice is not an error: a container takes the last.
func TestComparePairsRepeatedKey(t *testing.T) {
	rows := comparePairs(nil, config.Pairs{{Key: "A", Value: "1"}, {Key: "A", Value: "2"}}, config.Pairs{{Key: "A", Value: "2"}, {Key: "B", Value: ""}})
	if len(rows) != 2 || rows[0].Comparison != equal || rows[1] != (Variable{"B", absent, empty, oneSided, ""}) {
		t.Fatal(rows)
	}
}

func TestReport(t *testing.T) {
	now := time.Now().UTC()
	text := func(service string, at time.Time) string {
		return fmt.Sprintf(`{"Service":%q,"At":%q,"Values":{"MODE":"debug","SECRET":"hidden-value"},"Missing":["OLD","NEVER"]}`, service, at.Format(time.RFC3339Nano))
	}
	start := now.Add(-time.Minute)
	for name, raw := range map[string]string{
		"another service": text("web", now), "too old": text("api", now.Add(-31*time.Second)), "from the future": text("api", now.Add(time.Minute)),
		"not JSON": "x", "no values": `{"Service":"api"}`, "too large": text("api", now) + strings.Repeat(" ", reportLimit),
	} {
		if _, err := readReport(raw, "api", start, now); err == nil {
			t.Error("accepted", name)
		}
	}
	if _, err := readReport(text("api", now.Add(-time.Second)), "api", now, now); err == nil {
		t.Error("accepted a report from before the start")
	}
	r, err := readReport(text("api", now), "api", start, now)
	if err != nil {
		t.Fatal(err)
	}
	rows := compareReport(nil, config.Pairs{{Key: "MODE", Value: "prod"}, {Key: "OLD", Value: "1"}, {Key: "UNREPORTED", Value: "1"}}, r)
	got, _ := json.Marshal(rows)
	if strings.Contains(string(got), "hidden-value") {
		t.Fatal("a value leaked")
	}
	want := []Variable{{"MODE", masked, masked, different, ""}, {"NEVER", absent, absent, equal, ""}, {"OLD", masked, absent, oneSided, ""}, {"SECRET", absent, masked, oneSided, ""}}
	if !slices.Equal(rows, want) {
		t.Fatal(rows)
	}
}

func BenchmarkInspect(b *testing.B) {
	c := &config.Config{Project: "demo"}
	for i := range 250 {
		c.Services = append(c.Services, &config.Service{Name: fmt.Sprintf("service-%d", i), Env: config.Pairs{{Key: "URL", Value: "http://service-1:80"}}})
	}
	b.ReportAllocs()
	for b.Loop() {
		Inspect(c, state.State{})
	}
}
