package stack

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/state"
)

// The gateway is on the port it was moved to, unless its port was changed in rihtim.yaml since.
func TestApplyGatewayMove(t *testing.T) {
	cases := []struct {
		name string
		port int
		move *state.PortMove
		want int
		kept bool
	}{
		{"not moved", 80, nil, 80, false},
		{"moved", 80, &state.PortMove{From: 80, To: 8080}, 8080, true},
		{"another port chosen since", 9000, &state.PortMove{From: 80, To: 8080}, 9000, false},
		{"the same port chosen since", 8080, &state.PortMove{From: 80, To: 8080}, 8080, false},
	}
	for _, tc := range cases {
		c, st := &config.Config{Gateway: config.Gateway{Port: tc.port}}, state.State{GatewayMoved: tc.move}
		applyGatewayMove(c, &st)
		if c.Gateway.Port != tc.want || (st.GatewayMoved != nil) != tc.kept {
			t.Errorf("%s: port %d, move %v; want port %d, move kept: %v", tc.name, c.Gateway.Port, st.GatewayMoved, tc.want, tc.kept)
		}
	}
}

// Only a program on the gateway's port needs no answer: a container can be stopped, and another
// service has no other port.
func TestPortClashMoves(t *testing.T) {
	cases := map[string]struct {
		clash PortClash
		want  bool
	}{
		"program, gateway":       {PortClash{Port: 80, Instead: 8080}, true},
		"program, other service": {PortClash{Port: 5432}, false},
		"container, gateway":     {PortClash{Port: 80, Container: "x", Instead: 8080}, false},
	}
	for name, tc := range cases {
		if got := tc.clash.Moves(); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// The free port is neither another container's nor the dashboard's.
func TestFreeGatewayPort(t *testing.T) {
	c := &config.Config{Project: "shop", Gateway: config.Gateway{Kind: config.Traefik, Port: 80}}
	first := freeGatewayPort(nil, c, state.State{})
	if first < 8080 {
		t.Fatalf("got %d, want one from 8080", first)
	}
	others := []docker.Container{{ID: "c1", Name: "x", State: "running", Project: "other", Ports: []docker.Port{{Public: first}}}}
	second := freeGatewayPort(others, c, state.State{})
	if second <= first {
		t.Fatalf("port %d is a container's: got %d", first, second)
	}
	c.Gateway.DashboardPort = second
	if third := freeGatewayPort(others, c, state.State{}); third <= second {
		t.Fatalf("port %d is the dashboard's: got %d", second, third)
	}
}

// A held port moves the gateway instead of leaving it out; the stack knows its new port, a start of
// one service leaves it there, and it goes back once its own is free.
func TestE2EGatewayMovesFromHeldPort(t *testing.T) {
	project, image := e2eProject(t, "gateway")
	port, release := holdPort(t)
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	root := t.TempDir()
	e2eWrite(t, root, "docker-compose.yml", fmt.Sprintf("services:\n  web:\n    image: %s\n", image))
	e2eWrite(t, root, "rihtim.yaml", fmt.Sprintf("project: %s\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  port: %d\n  image: %s\nswitch:\n  image: %s\n", project, port, image, image))
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var out bytes.Buffer
	up := func(names ...string) string {
		t.Helper()
		out.Reset()
		if err := s.Up(ctx, &out, names...); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return out.String()
	}
	published := func() string {
		t.Helper()
		return e2eDocker(t, "port", project+"-gateway-1", "80/tcp")
	}
	gatewayPort := func() int {
		t.Helper()
		c, _, err := s.Load()
		if err != nil {
			t.Fatal(err)
		}
		return c.Gateway.Port
	}

	_, clashes, err := StartClashes(ctx, root)
	if err != nil || len(clashes) != 1 || !clashes[0].Moves() {
		t.Fatalf("before the start: %v %v, want one clash the gateway moves from", clashes, err)
	}
	if text := up(); !strings.Contains(text, fmt.Sprintf("Warning: port %d is held", port)) {
		t.Errorf("no warning:\n%s", text)
	}
	moved := gatewayPort()
	if moved == port || !strings.Contains(published(), fmt.Sprintf(":%d", moved)) {
		t.Fatalf("the gateway is on %d, its container on %s; %d is held", moved, published(), port)
	}
	if _, clashes, err := StartClashes(ctx, root); err != nil || len(clashes) != 0 {
		t.Errorf("once moved: %v %v, want no clash", clashes, err)
	}
	if up(); gatewayPort() != moved {
		t.Errorf("a second start moved it from %d to %d", moved, gatewayPort())
	}

	release()
	released = true
	if up("web"); gatewayPort() != moved {
		t.Errorf("starting one service moved the gateway to %d", gatewayPort())
	}
	if up(); gatewayPort() != port || !strings.Contains(published(), fmt.Sprintf(":%d", port)) {
		t.Errorf("its port is free: the gateway is on %d, its container on %s; want %d", gatewayPort(), published(), port)
	}
}
