package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/enginecopy"
	"github.com/chtcngz/rihtim/internal/ownengine"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// both is a computer with Docker Desktop and Rıhtım's own engine beside it.
func both(t *testing.T) (a *App, desktop *bool) {
	desktop = ownComputer(t)
	*desktop = true
	ownSystem.installed = func() bool { return true }
	was, mgr := copySystem, docker.DefaultManager()
	m := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	docker.SetDefaultManager(m)
	t.Cleanup(func() { copySystem = was; docker.SetDefaultManager(mgr) })
	journal := filepath.Join(t.TempDir(), "copy.json")
	copySystem.journal = func() string { return journal }
	copySystem.free = func() (int64, error) { return 1 << 40, nil }
	copySystem.start = func(context.Context) error { return nil }
	copySystem.lacks = func() (bool, error) { return false, nil }
	copySystem.leftover = func() (bool, error) { return false, nil }
	copySystem.gone = 0
	engine := func(id string) func() *docker.Client {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/info":
				json.NewEncoder(w).Encode(map[string]string{"ID": id, "OSType": "linux"})
			case "/volumes":
				io.WriteString(w, `{"Volumes":[]}`)
			case "/containers/json":
				io.WriteString(w, `[]`)
			default:
				io.WriteString(w, `{}`)
			}
		}))
		t.Cleanup(srv.Close)
		return func() *docker.Client {
			return docker.NewClient(docker.DockerContext{ID: id, Type: docker.ContextTCP, Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://")})
		}
	}
	copySystem.from, copySystem.to = engine("desktop"), engine("own")
	a = NewApp()
	a.ctx = t.Context()
	return a, desktop
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("waited for " + what)
		}
	}
}

func TestSetUpBesideDockerDesktop(t *testing.T) {
	a, _ := both(t)
	ownSystem.installed = func() bool { return false }
	if _, err := a.SetUpOwnEngine(false); err == nil {
		t.Error("the plain offer sets it up beside Docker Desktop")
	}
	var done atomic.Bool
	ownSystem.install = func(_ context.Context, anyway bool, _ string, _ func(ownengine.Setup), _ io.Writer) error {
		done.Store(anyway)
		return nil
	}
	if _, err := a.SetUpOwnEngineBeside(true); err != nil {
		t.Fatal(err)
	}
	a.working.Wait()
	if !done.Load() {
		t.Error("it was not set up")
	}
	was := openFileDialog
	t.Cleanup(func() { openFileDialog = was })
	openFileDialog = func(context.Context, runtime.OpenDialogOptions) (string, error) { return `E:\engine.zip`, nil }
	done.Store(false)
	if _, err := a.SetUpOwnEngineFrom(true); err != nil {
		t.Fatal(err)
	}
	a.working.Wait()
	if !done.Load() {
		t.Error("it was not set up from a file")
	}
	if o := a.OwnEngine(); o.Offer || !o.Desktop {
		t.Errorf("%+v", o)
	}
}

// Rıhtım's settings, Stop and Start are of the engine it is switched to.
func TestUseOwnEngine(t *testing.T) {
	a, _ := both(t)
	if a.OwnEngine().Used || usesOwnEngine(localClient()) {
		t.Error("it is used unasked")
	}
	if err := a.UseOwnEngine(true); err != nil {
		t.Fatal(err)
	}
	if !a.OwnEngine().Used || localClient().EffectiveHost() != ownengine.Host || strings.Join(localClient().CLIEnv(), " ") == "" {
		t.Errorf("the engine at %s is taken for this computer's", localClient().EffectiveHost())
	}
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	if connectedTo(localClient()).FromEnv {
		t.Error("DOCKER_HOST is taken for what gave its address")
	}
	t.Setenv("DOCKER_HOST", "")
	if err := a.UseOwnEngine(false); err != nil {
		t.Fatal(err)
	}
	if a.OwnEngine().Used || a.contexts.ActiveID() != docker.ContextLocal {
		t.Error("the way back does not lead back")
	}
	ownSystem.installed = func() bool { return false }
	if err := a.UseOwnEngine(true); err == nil {
		t.Error("one that is not there is used")
	}
}

func TestCopyFromDockerDesktop(t *testing.T) {
	a, _ := both(t)
	if p, err := a.EngineCopyPlan(); err != nil || p.Free != 1<<40 || p.Volumes == nil {
		t.Errorf("%+v %v", p, err)
	}
	if _, err := a.CopyToOwnEngine(enginecopy.Wish{}); err == nil {
		t.Error("nothing is copied, and nobody is told")
	}
	if _, err := a.CopyToOwnEngine(enginecopy.Wish{Volumes: []string{"gone"}}); err != nil {
		t.Fatal(err)
	}
	a.working.Wait()
	for _, x := range a.tasks {
		if x.Title == copyTask && !strings.Contains(x.Error, "no longer there") {
			t.Errorf("%q", x.Error)
		}
	}
	copySystem.to = copySystem.from
	if _, err := a.EngineCopyPlan(); err == nil || !strings.Contains(err.Error(), "same Docker") {
		t.Errorf("an engine is copied to itself: %v", err)
	}
	copySystem.from = func() *docker.Client {
		return docker.NewClient(docker.DockerContext{ID: "x", Type: docker.ContextTCP, Host: "tcp://127.0.0.1:1"})
	}
	if _, err := a.EngineCopyPlan(); err == nil || !strings.Contains(err.Error(), "does not run") {
		t.Errorf("%v", err)
	}
}

// Closing the app waits for the containers to be started again, not for ever.
func TestClosingEndsTheCopy(t *testing.T) {
	a, _ := both(t)
	a.endEngineCopy(time.Second) // none runs
	begun := make(chan bool)
	settled := false
	go a.copyEngine(t.Context(), func(ctx context.Context) error { begun <- true; <-ctx.Done(); settled = true; return ctx.Err() })
	<-begun
	a.endEngineCopy(5 * time.Second)
	if !settled {
		t.Error("it was not waited for")
	}
}

func TestWhatWasCutShortIsPutRight(t *testing.T) {
	a, _ := both(t)
	if err := os.WriteFile(copySystem.journal(), []byte(`{"stopped":[{"id":"db","name":"db"}],"volume":"half"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, end := context.WithCancel(t.Context())
	over := make(chan bool)
	go func() { a.watchDesktop(ctx, time.Millisecond); close(over) }()
	soon(t, "the journal to go", func() bool { return !enginecopy.Unfinished(copySystem.journal()) })
	end()
	<-over
}

func TestDockerDesktopIsRemoved(t *testing.T) {
	a, desktop := both(t)
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	var told atomic.Bool
	eventsEmit = func(_ context.Context, name string, _ ...any) {
		if name == "docker:context" {
			told.Store(true)
		}
	}
	a.ctx = context.WithValue(t.Context(), "events", true)
	if err := a.UseOwnEngine(true); err != nil {
		t.Fatal(err)
	}
	var brought, cleared atomic.Int32
	copySystem.lacks = func() (bool, error) { return brought.Load() < 2, nil }
	copySystem.bring = func(context.Context, io.Writer) error {
		if brought.Add(1) == 1 {
			return errors.New("no network")
		}
		return nil
	}
	copySystem.leftover = func() (bool, error) { cleared.Add(1); return true, nil }
	os.WriteFile(copySystem.journal(), []byte(`{"stopped":[{"id":"db","name":"db"}]}`), 0o600)

	*desktop = false
	copySystem.gone = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	a.watchDesktop(ctx, time.Millisecond)
	if cleared.Load() != 0 || brought.Load() != 0 || a.contexts.ActiveID() != ownContext {
		t.Error("an update of Docker Desktop is taken for its end")
	}

	copySystem.gone = 0
	ctx, end := context.WithCancel(t.Context())
	over := make(chan bool)
	go func() { a.watchDesktop(ctx, time.Millisecond); close(over) }()
	soon(t, "the docker command", func() bool { return brought.Load() == 2 })
	end()
	<-over
	a.working.Wait()
	if !told.Load() {
		t.Error("the window goes on showing the engine it was switched to")
	}
	if _, ok := a.contexts.Get(ownContext); ok || a.contexts.ActiveID() != docker.ContextLocal || cleared.Load() == 0 || enginecopy.Unfinished(copySystem.journal()) {
		t.Error("something of Docker Desktop is still waited for")
	}
}
