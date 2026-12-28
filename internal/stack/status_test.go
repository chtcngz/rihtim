package stack

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

func TestWhere(t *testing.T) {
	running := &Container{State: "running"}
	exited := &Container{State: "exited", ExitCode: 1}
	cases := []struct {
		name string
		s    ServiceStatus
		want string
	}{
		{"its process runs here", ServiceStatus{Enabled: true, Switch: true, LocalPort: 1, Listening: true, Container: exited}, WhereHost},
		{"the dev server of an unswitched UI wins once its container is gone", ServiceStatus{Enabled: false, LocalPort: 1, Listening: true}, WhereHost},
		{"the gateway prefers the UI's dev server to its container", ServiceStatus{Enabled: true, LocalPort: 1, Route: "/", Listening: true, Container: running}, WhereHost},
		{"an unrouted, unswitched service's container keeps running", ServiceStatus{Enabled: true, LocalPort: 1, Listening: true, Container: running}, WhereDocker},
		{"off", ServiceStatus{Enabled: false, Container: nil}, WhereOff},
		{"pinned, nothing listens yet", ServiceStatus{Enabled: true, Switch: true, Pinned: true, LocalPort: 1, Container: exited}, WherePinned},
		{"docker", ServiceStatus{Enabled: true, Container: running}, WhereDocker},
		{"stopped by the developer", ServiceStatus{Enabled: true, Stopped: true, Container: exited}, WhereStopped},
		{"crashed", ServiceStatus{Enabled: true, Container: exited}, WhereDown},
		{"a one-shot job that finished", ServiceStatus{Enabled: true, Container: &Container{State: "exited", ExitCode: 0}}, WhereDone},
		{"never started", ServiceStatus{Enabled: true}, WhereMissing},
		{"created, waiting for a dependency", ServiceStatus{Enabled: true, Container: &Container{State: "created"}}, WhereMissing},
		{"a server stopped cleanly", ServiceStatus{Enabled: true, serves: true, Container: &Container{State: "exited", ExitCode: 0}}, WhereStopped},
		{"stopped by docker stop", ServiceStatus{Enabled: true, Container: &Container{State: "exited", ExitCode: 143}}, WhereStopped},
		{"in a crash loop", ServiceStatus{Enabled: true, Container: &Container{State: "restarting", ExitCode: 1}}, WhereRestarting},
		{"a restarting container still yields to the developer's process", ServiceStatus{Enabled: true, Switch: true, LocalPort: 1, Listening: true, Container: &Container{State: "restarting"}}, WhereHost},
		{"a restarting container keeps an unrouted, unswitched service's port", ServiceStatus{Enabled: true, LocalPort: 1, Listening: true, Container: &Container{State: "restarting"}}, WhereRestarting},
		{"paused", ServiceStatus{Enabled: true, Container: &Container{State: "paused"}}, WherePaused},
		{"paused port belongs to Docker", ServiceStatus{Enabled: true, LocalPort: 1, Listening: true, Container: &Container{State: "paused"}}, WherePaused},
		{"its route goes to another service: its container keeps running", ServiceStatus{Enabled: true, LocalPort: 1, Route: "/api", RouteTo: "other", Listening: true, Container: running}, WhereDocker},
		{"killed", ServiceStatus{Enabled: true, Container: &Container{State: "exited", ExitCode: 137}}, WhereDown},
	}
	for _, c := range cases {
		if got := where(c.s); got != c.want {
			t.Errorf("%s: where = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestListening(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if !Listening(port) {
		t.Errorf("port %d listens", port)
	}
	l.Close()
	if Listening(port) || Listening(0) {
		t.Error("closed port " + strconv.Itoa(port))
	}
}

func TestFormatDotenv(t *testing.T) {
	for value, want := range map[string]string{
		"": "", "x=y": "x=y", "a;b": "a;b", `C:\src`: `C:\src`, `say "hi"`: `say "hi"`,
		// dotenv (Vite, Node) takes a # anywhere for a comment.
		"pass#1": `'pass#1'`, " a ": `' a '`, `"q"`: `'"q"'`,
		"it's #1": `"it's #1"`, "a\nb": `"a\nb"`, `\'#"`: `"\\'#\""`,
	} {
		env := config.Pairs{{Key: "A", Value: value}, {Key: "B", Value: "1"}}
		got := FormatDotenv(env)
		if got != "A="+want+"\nB=1" {
			t.Errorf("%q: got %s", value, got)
		}
		if read, err := config.ParseDotenvPairs(strings.NewReader(got)); err != nil || !slices.Equal(read, env) {
			t.Errorf("%q is read back as %q, %v", value, read, err)
		}
	}
}

func TestFormatIntelliJ(t *testing.T) {
	env := config.Pairs{{Key: "A", Value: "1"}, {Key: "B", Value: "x=y"}, {Key: "C", Value: `p;w"\`}, {Key: "D", Value: `"q"`}, {Key: "E", Value: `C:\src "x"`}}
	if got := FormatIntelliJ(env); got != `A=1;B=x=y;C="p;w\"\\";D="\"q\"";E=C:\src "x"` {
		t.Errorf("got %s", got)
	}
}

func TestMadeWithoutRihtim(t *testing.T) {
	for files, want := range map[string]bool{
		"":                             false, // no label: nothing is told
		"/src/shop/docker-compose.yml": true,
		`C:\src\shop\compose.yml`:      true,
		"/shop/a.yml,/shop/b.yml":      true,
		"/shop/a.yml,/ws/shop/.rihtim/generated/override.yaml":          false,
		`C:\src\compose.yml,C:\ws\shop\.rihtim\generated\override.yaml`: false,
		"/ws/shop/.rihtim/generated/compose.yaml":                       false,
	} {
		if got := madeWithoutRihtim(files); got != want {
			t.Errorf("madeWithoutRihtim(%q) = %v", files, got)
		}
	}
}

func TestAdopted(t *testing.T) {
	got := adopted(map[string]*Container{
		"web":    {State: "running", Adopted: true},
		"paused": {State: "paused", Adopted: true},
		"db":     {State: "exited", Adopted: true},
		"api":    {State: "running"},
	})
	if len(got) != 2 || !got["web"] || !got["paused"] {
		t.Errorf("adopted: %v", got)
	}
}

func TestServes(t *testing.T) {
	exposed.Store("listens", true)
	exposed.Store("silent", false)
	svc := func(name string, compose map[string]any) *config.Service {
		return &config.Service{Name: name, Compose: compose}
	}
	waits := svc("app", map[string]any{"depends_on": map[string]any{
		"migrate": map[string]any{"condition": "service_completed_successfully"},
		"cache":   map[string]any{"condition": "service_healthy"},
		"init":    map[string]any{"condition": "service_started"},
	}})
	for _, x := range []struct {
		svc       *config.Service
		container string
		want      bool
	}{
		{svc("web", map[string]any{"ports": []any{"80:80"}}), "silent", true},
		{svc("db", map[string]any{"healthcheck": map[string]any{}}), "silent", true},
		{svc("cache", nil), "silent", true},
		{svc("db", nil), "listens", true},
		{svc("init", nil), "silent", false},
		{svc("topics", map[string]any{"command": "create"}), "listens", false},
		{svc("migrate", map[string]any{"ports": []any{"80:80"}}), "listens", false},
	} {
		c := &config.Config{Services: []*config.Service{x.svc, waits}}
		if got := serves(t.Context(), c, x.svc, x.container); got != x.want {
			t.Errorf("serves(%s, %s) = %v", x.svc.Name, x.container, got)
		}
	}
}

// An engine that sleeps (Rıhtım's own) says so itself: asking it once more why would open it.
func TestDockerProblemOfAnEngineThatSleeps(t *testing.T) {
	old := engineAnswers
	t.Cleanup(func() { engineAnswers = old })
	asked := 0
	engineAnswers = func(ctx context.Context) error {
		asked++
		if !run.Looks(ctx) {
			t.Error("what only looked asks as somebody who uses it")
		}
		return errors.New("no")
	}
	ctx := run.Look(t.Context())
	if err := dockerProblem(ctx, errors.New("docker ps: "+run.AsleepText)); !run.Asleep(err) || asked != 0 {
		t.Errorf("%v, asked %d times", err, asked)
	}
	if err := dockerProblem(ctx, errors.New("other")); err == nil || asked != 1 {
		t.Errorf("%v, asked %d times", err, asked)
	}
}
