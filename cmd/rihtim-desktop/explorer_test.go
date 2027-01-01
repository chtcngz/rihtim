package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/pull"
)

// outdated is an engine with a datacc older than its registry's.
type outdated struct{ explorer.Engine }

func (outdated) ImageExists(context.Context, string) bool { return true }
func (outdated) ImageInfoAPI(context.Context, string) (docker.ImageInfo, error) {
	return docker.ImageInfo{ID: "x", Version: "0.1.0", Digests: []string{"getccapps/datacc@sha256:old"}}, nil
}
func (outdated) RegistryDigest(context.Context, string) (string, error) { return "sha256:new", nil }

// A datacc that updated itself says so, and that open panels stay; one that did not says where to.
func TestTellDatacc(t *testing.T) {
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	got := map[string]any{}
	eventsEmit = func(_ context.Context, name string, data ...any) { got[name] = data[0] }
	ctx := context.WithValue(context.Background(), "events", true)
	a := &App{ctx: ctx}
	for _, c := range []struct {
		news        explorer.DataccNews
		title, body string
	}{
		{explorer.DataccNews{Version: "0.19.0", Installed: true}, "datacc was updated to 0.19.0", "The panels open now keep the version they opened with."},
		{explorer.DataccNews{Version: "0.19.0"}, "A new version of datacc is out: 0.19.0", "Update it under Tools → Service UI Images."},
		{explorer.DataccNews{}, "A new version of datacc is out:", "Update it under Tools → Service UI Images."},
	} {
		a.tellDatacc(ctx, c.news)
		n, _ := got["notice"].(map[string]string)
		if n["title"] != c.title || n["body"] != c.body || got["explorer:newversion"] != c.news {
			t.Errorf("%+v: %v", c.news, got)
		}
	}
}

// A datacc newer than the one the developer chose is told in the window once, however often it is looked for.
func TestNewDataccIsTold(t *testing.T) {
	var mu sync.Mutex
	told := map[string]int{}
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	eventsEmit = func(_ context.Context, name string, _ ...any) { mu.Lock(); told[name]++; mu.Unlock() }
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), "events", true))
	defer cancel()
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return outdated{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	m.KeepDir = t.TempDir()
	// Chosen, so that neither the version inside this build nor Docker Hub's newest matters.
	for name, content := range map[string]string{"datacc.json": `{"version":"0.1.0","file":"datacc-x.tar.gz","chosen":true}`, "datacc-x.tar.gz": ""} {
		if err := os.WriteFile(filepath.Join(m.KeepDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Pulls.SetSettings(pull.Settings{Strict: true, Rules: []pull.Rule{{Source: "*", Targets: []string{"127.0.0.1:1"}}}}); err != nil {
		t.Fatal(err)
	}
	a := &App{ctx: ctx, explorers: m}
	done := make(chan struct{})
	go func() { a.watchDatacc(ctx, m, time.Millisecond, time.Millisecond); close(done) }()
	deadline := time.Now().Add(40 * time.Second)
	for {
		mu.Lock()
		n := told["explorer:newversion"]
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not told")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if told["explorer:newversion"] != 1 || told["notice"] != 1 {
		t.Fatalf("%v", told)
	}
	if _, err := os.Stat(filepath.Join(m.KeepDir, "check.json")); err != nil {
		t.Fatal(err)
	}
}

func TestDataccVersionsWithoutExplorers(t *testing.T) {
	a := &App{ctx: context.Background()}
	if _, err := a.DataccVersions(); err == nil {
		t.Error("versions without explorers")
	}
	if err := a.UseDataccVersion("0.14.0"); err == nil {
		t.Error("a version without explorers")
	}
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return nil, errors.New("no Docker") })
	if err != nil {
		t.Fatal(err)
	}
	a.explorers = m
	if _, err := a.DataccVersions(); err == nil {
		t.Error("versions without an engine")
	}
}

// Docker Desktop at tcp://localhost:2375 is this computer's engine: its service UIs open. Another
// computer's is refused by its address.
func TestExplorerEngineOverTCP(t *testing.T) {
	a := &App{contexts: docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))}
	t.Setenv("DOCKER_HOST", "tcp://localhost:2375")
	if eng, err := a.explorerEngine(); err != nil || eng == nil {
		t.Fatalf("localhost: %v", err)
	}
	t.Setenv("DOCKER_HOST", "tcp://docker.example.com:2375")
	if _, err := a.explorerEngine(); err == nil || !strings.Contains(err.Error(), "docker.example.com") {
		t.Fatalf("elsewhere: %v", err)
	}
}

// Another workspace leaves none of the panels of the one before; the Docker view keeps the databases'.
func TestPanelsOfAWorkspace(t *testing.T) {
	if got := strings.Join(panelsOf("/work/shop"), ","); got != "kafka,nats,http,postgres,redis" {
		t.Errorf("another workspace opened: %s", got)
	}
	if got := strings.Join(panelsOf(""), ","); got != "kafka,nats,http" {
		t.Errorf("to the Docker view and back: %s", got)
	}
}
