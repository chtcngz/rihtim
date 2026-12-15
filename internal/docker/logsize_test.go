package docker

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestParseLogSizes(t *testing.T) {
	got := parseLogSizes("123 /var/lib/docker/containers/a/a-json.log\r\nnot a line\n0 /x y/z.log\nabc /bad\n")
	if len(got) != 2 || got["/var/lib/docker/containers/a/a-json.log"] != 123 || got["/x y/z.log"] != 0 {
		t.Fatalf("parseLogSizes = %v", got)
	}
}

func TestIsDesktopEngine(t *testing.T) {
	if !isDesktopEngine(&Info{OS: "Docker Desktop"}) || isDesktopEngine(&Info{OS: "Ubuntu 24.04"}) || isDesktopEngine(nil) {
		t.Fatal("isDesktopEngine")
	}
}

// RIHTIM_TEST_LOGPATH=<a container's LogPath> runs the helper against the local engine.
func TestLogSizesViaHelperLive(t *testing.T) {
	p := os.Getenv("RIHTIM_TEST_LOGPATH")
	if p == "" {
		t.Skip("RIHTIM_TEST_LOGPATH not set")
	}
	cl := NewClient(DockerContext{ID: "t", Type: ContextUnix, Host: "unix:///var/run/docker.sock"})
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := cl.LogSizesViaHelper(ctx, []string{p, "/no/such.log"})
	if err != nil {
		t.Fatal(err)
	}
	if got[p] <= 0 || len(got) != 1 {
		t.Fatalf("sizes = %v", got)
	}
	t.Logf("sizes = %v", got)
	list, err := cl.ContainersAPI(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Labels[HelperLabel] != "" {
			t.Fatalf("helper container left behind or listed: %s", c.Name)
		}
	}
}

// RIHTIM_TEST_LOGPATH set and run as a user who cannot read the engine's files: the collector
// falls back to the helper and the sizes show up.
func TestCollectorLogSizesLive(t *testing.T) {
	if os.Getenv("RIHTIM_TEST_LOGPATH") == "" {
		t.Skip("RIHTIM_TEST_LOGPATH not set")
	}
	sc := NewStatsCollector(NewContextManager(""), time.Second)
	ctx := context.Background()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		sc.collectOnce(ctx)
		for _, c := range sc.Latest().Containers {
			if c.LogSize > 0 {
				t.Logf("%s: %d bytes of log", c.Name, c.LogSize)
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("no log size seen")
}
