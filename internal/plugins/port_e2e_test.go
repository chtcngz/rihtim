//go:build e2e

package plugins

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/run"
)

// A port docker cannot give (held by another container) is put back, and the card says why; once
// no extension is left, the common project's network goes too.
// go test -tags e2e ./internal/plugins -run E2EPort -v
func TestE2EPort(t *testing.T) {
	ctx := context.Background()
	w := io.Writer(os.Stdout)
	m := New(t.TempDir())
	t.Cleanup(func() {
		_ = m.Uninstall(ctx, "akhq", io.Discard)
		_, _ = run.Output(ctx, "", "docker", "rm", "-f", "e2e-port-holder")
	})
	// A broker added by hand is enough for AKHQ to start.
	if err := m.Install(ctx, "akhq", nil, w); err != nil {
		t.Fatal(err)
	}
	if err := m.SetManual("akhq", []Connection{{Name: "local", Bootstrap: "localhost:9092"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	if _, err := run.Output(ctx, "", "docker", "run", "-d", "--name", "e2e-port-holder", "-p", "127.0.0.1:18080:80", "tchiotludo/akhq:0.29.2", "sleep", "300"); err != nil {
		t.Fatal(err)
	}

	err := m.CheckPort(ctx, "akhq", 18080)
	if err == nil || !strings.Contains(err.Error(), "e2e-port-holder") {
		t.Fatalf("the port held by a container is refused: %v", err)
	}

	if pc := m.ProbePort(ctx, "akhq", 18080); pc.Free || pc.Suggest != 18081 {
		t.Fatalf("probe: %+v", pc)
	}

	// Past the check (taken between the check and the start): it goes back to its port.
	old := portHolder
	portHolder = func(context.Context, int, string) string { return "" }
	err = m.SetPort(ctx, "akhq", 18080, nil, w)
	portHolder = old
	if err == nil || !strings.Contains(err.Error(), "back on port 8085") {
		t.Fatalf("got %v", err)
	}
	st := m.List(ctx, nil)[0]
	if st.Port != 8085 || st.State != "running" || !strings.Contains(st.Problem, "Could not move to port 18080: the port is already in use") {
		t.Fatalf("after going back: port %d, %s, %q", st.Port, st.State, st.Problem)
	}
	env, _ := os.ReadFile(m.pluginDir("akhq") + "/.env")
	if !strings.Contains(string(env), "AKHQ_PORT=8085") {
		t.Fatalf(".env: %s", env)
	}

	// A free port: moved, and the problem is gone.
	if err := m.SetPort(ctx, "akhq", 18086, nil, w); err != nil {
		t.Fatal(err)
	}
	if st := m.List(ctx, nil)[0]; st.Port != 18086 || st.State != "running" || st.Problem != "" {
		t.Fatalf("moved: port %d, %s, %q", st.Port, st.State, st.Problem)
	}

	if err := m.Uninstall(ctx, "akhq", w); err != nil {
		t.Fatal(err)
	}
	if networkExists(ctx, Project+"_default") {
		t.Fatal("the network is left after the last extension")
	}
}
