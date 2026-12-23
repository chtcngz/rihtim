package stack

import (
	"net"
	"strconv"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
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

func TestFormatEnv(t *testing.T) {
	env := config.Pairs{{Key: "A", Value: "1"}, {Key: "B", Value: "x=y"}}
	if got := FormatEnv(env, ";"); got != "A=1;B=x=y" {
		t.Errorf("got %q", got)
	}
}
