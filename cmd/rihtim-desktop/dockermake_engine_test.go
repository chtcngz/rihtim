package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/audit"
	"github.com/chtcngz/rihtim/internal/desktop"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/dockertest"
	"github.com/chtcngz/rihtim/internal/stack"
)

func TestMain(m *testing.M) {
	dockertest.Main()
	os.Exit(m.Run())
}

// reply is what the fake engine answers to "METHOD /path".
type reply struct {
	status int
	body   string
}

// engineApp is the app on an engine that answers from a list, with an activity log of its own. asked
// tells what the engine got.
func engineApp(t *testing.T, replies map[string]reply) (a *App, asked func() string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		x, ok := replies[r.Method+" "+r.URL.Path]
		if !ok {
			x = reply{404, `{"message":"no such thing"}`}
		}
		w.WriteHeader(x.status)
		io.WriteString(w, x.body)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	mgr := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	c, err := mgr.Upsert(docker.DockerContext{Name: "fake", Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: docker.ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Switch(c.ID); err != nil {
		t.Fatal(err)
	}
	old := docker.DefaultManager()
	docker.SetDefaultManager(mgr)
	t.Cleanup(func() { docker.SetDefaultManager(old) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &App{ctx: ctx, tasks: map[string]*task{}, contexts: mgr, audit: audit.NewLogger(filepath.Join(dir, "audit.jsonl"))}, func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(got, "\n")
	}
}

// finish waits for a task and gives its error and its output.
func finish(t *testing.T, a *App, id string) (string, string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		a.mu.Lock()
		x := a.tasks[id]
		if x == nil {
			a.mu.Unlock()
			t.Fatalf("no task %q", id)
		}
		if !x.Running {
			defer a.mu.Unlock()
			return x.Error, string(x.out.kept.Bytes())
		}
		a.mu.Unlock()
	}
	t.Fatalf("%s does not end", id)
	return "", ""
}

// logged is the last thing in the activity log: action, target and how it went.
func logged(a *App) string {
	list := a.audit.List(100, audit.Filter{})
	if len(list) == 0 {
		return ""
	}
	return list[0].Action + " " + list[0].Target + " " + list[0].Status
}

func TestRunContainerFromTheWindow(t *testing.T) {
	replies := map[string]reply{
		"GET /images/web:1/json":                  {200, `{}`},
		"GET /images/broken/json":                 {500, `{"message":"engine trouble"}`},
		"POST /containers/create":                 {201, `{"Id":"0123456789abcdef","Warnings":["no swap"]}`},
		"POST /containers/0123456789abcdef/start": {204, ``},
	}
	a, asked := engineApp(t, replies)
	calls := dockertest.CLI(t, dockertest.Answer{Args: "pull new:1", Out: "pulled\n"}, dockertest.Answer{Args: "pull", Err: "manifest unknown", Code: 1})
	r, err := a.DockerRun(docker.RunSpec{Image: " web:1 ", Name: " w "})
	if err != nil || r.Task != "" || r.ID != "0123456789abcdef" || len(r.Warnings) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if got := logged(a); got != "run web:1 ok" {
		t.Errorf("logged %q", got)
	}
	if len(calls()) != 0 {
		t.Error("pulled an image that is here")
	}
	if _, err := a.DockerRun(docker.RunSpec{Image: "broken"}); err == nil {
		t.Error("an engine in trouble")
	}
	// One that is not here is pulled first, in a task; a pull that fails makes no container.
	if r, err = a.DockerRun(docker.RunSpec{Image: "new:1"}); err != nil || r.Task == "" {
		t.Fatalf("%+v %v", r, err)
	}
	if e, out := finish(t, a, r.Task); e != "" || !strings.Contains(out, "pulled") || !strings.Contains(out, "warning: no swap") || !strings.Contains(out, "0123456789ab runs") {
		t.Errorf("%q %q", e, out)
	}
	before := strings.Count(asked(), "/containers/create")
	r, _ = a.DockerRun(docker.RunSpec{Image: "none:1"})
	if e, _ := finish(t, a, r.Task); e == "" {
		t.Error("a pull that failed passed for one that did not")
	}
	if strings.Count(asked(), "/containers/create") != before {
		t.Error("a container was made without its image")
	}
	replies["POST /containers/create"] = reply{409, `{"message":"the name is taken"}`}
	r, _ = a.DockerRun(docker.RunSpec{Image: "new:1"})
	if e, _ := finish(t, a, r.Task); !strings.Contains(e, "the name is taken") {
		t.Errorf("%q", e)
	}
	if _, err := a.DockerRun(docker.RunSpec{Image: "web:1"}); err == nil || logged(a) != "run web:1 error" {
		t.Errorf("%v, logged %q", err, logged(a))
	}
}

func TestEngineObjectsFromTheWindow(t *testing.T) {
	a, asked := engineApp(t, map[string]reply{
		"GET /images/web:1/json":     {200, `{"Config":{"Cmd":["run"]}}`},
		"GET /images/web:1/history":  {200, `[{"Id":"x","Size":5}]`},
		"POST /images/web:1/tag":     {201, ``},
		"GET /containers/c1/top":     {200, `{"Titles":["PID"],"Processes":[["1"]]}`},
		"GET /containers/c1/changes": {200, `[{"Path":"/a","Kind":1}]`},
		"POST /volumes/create":       {201, `{"Name":"data"}`},
		"POST /networks/create":      {201, `{"Id":"n1"}`},
		"POST /networks/n1/connect":  {200, ``},
	})
	if d, err := a.DockerImageDefaults("web:1"); err != nil || len(d.Command) != 1 {
		t.Errorf("%+v %v", d, err)
	}
	if l, err := a.DockerImageHistory("web:1"); err != nil || len(l) != 1 {
		t.Errorf("%+v %v", l, err)
	}
	if p, err := a.DockerTop("c1"); err != nil || len(p.Rows) != 1 {
		t.Errorf("%+v %v", p, err)
	}
	if c, err := a.DockerChanges("c1"); err != nil || c.Total != 1 {
		t.Errorf("%+v %v", c, err)
	}
	for _, c := range []struct {
		name string
		do   func() error
		log  string
		ok   bool
	}{
		{"tag", func() error { return a.DockerTagImage("web:1", " team/web:2 ") }, "tag image:team/web:2 ok", true},
		{"volume", func() error { return a.DockerCreateVolume(" data ") }, "volume_create volume:data ok", true},
		{"network", func() error { return a.DockerCreateNetwork(docker.NetworkSpec{Name: "app"}) }, "network_create network:app ok", true},
		{"connect", func() error { return a.DockerConnectNetwork("n1", "c1", nil) }, "network_connect n1 ← c1 ok", true},
		{"disconnect", func() error { return a.DockerDisconnectNetwork("n1", "c1") }, "network_disconnect n1 ← c1 error", false},
	} {
		if err := c.do(); (err == nil) != c.ok || logged(a) != c.log {
			t.Errorf("%s: %v, logged %q", c.name, err, logged(a))
		}
	}
	if !strings.Contains(asked(), "POST /images/web:1/tag") {
		t.Errorf("asked %s", asked())
	}
}

func TestHelpersFromTheWindow(t *testing.T) {
	replies := map[string]reply{
		"GET /volumes/data":              {200, `{}`},
		"GET /images/alpine:latest/json": {200, `{}`},
		"POST /containers/create":        {201, `{"Id":"h1"}`},
		"POST /containers/h1/start":      {204, ``},
		"GET /containers/h1/json":        {200, `{"Id":"h1","Config":{"Labels":{"` + docker.InternalLabel + `":"true"}}}`},
		"DELETE /containers/h1":          {204, ``},
		"GET /containers/c1/json":        {200, `{"Id":"c1","Name":"/web","State":{"Running":true,"Status":"running"}}`},
	}
	a, asked := engineApp(t, replies)
	id, err := a.DockerOpenVolume("data")
	if err != nil || id != "h1" {
		t.Fatalf("%q %v", id, err)
	}
	if err := a.DockerCloseTool(id); err != nil || strings.Count(asked(), "DELETE /containers/h1") != 1 {
		t.Errorf("%v\n%s", err, asked())
	}
	// What is still open goes as the app quits.
	if id, err = a.DockerDebug("c1"); err != nil || id != "h1" {
		t.Fatalf("%q %v", id, err)
	}
	closeAllTools()
	if strings.Count(asked(), "DELETE /containers/h1") != 2 || len(tools.m) != 0 {
		t.Errorf("left open: %v", tools.m)
	}
	if _, err := a.DebugTerminalOpen("gone", docker.ExecOptions{}); err == nil {
		t.Error("a terminal in a helper that is not there")
	}
}

func TestImageFilesFromTheWindow(t *testing.T) {
	archive := "tar" + strings.Repeat("\x00", 1024)
	replies := map[string]reply{
		"GET /images/get":   {200, archive},
		"POST /images/load": {200, `{"stream":"Loaded image: web:1\n"}`},
	}
	a, _ := engineApp(t, replies)
	calls := dockertest.CLI(t, dockertest.Answer{Args: "push", Out: "pushed\n"})
	file, picked, pickErr := filepath.Join(t.TempDir(), "web.tar"), "", error(nil)
	oldS, oldO := saveFileDialog, openFileDialog
	defer func() { saveFileDialog, openFileDialog = oldS, oldO }()
	offered := ""
	saveFileDialog = func(_ context.Context, o runtime.SaveDialogOptions) (string, error) {
		offered = o.DefaultFilename
		return picked, pickErr
	}
	openFileDialog = func(context.Context, runtime.OpenDialogOptions) (string, error) { return picked, pickErr }

	if _, err := a.DockerSaveImage("-x"); err == nil {
		t.Error("not an image")
	}
	for _, e := range []error{nil, errors.New("no window")} {
		pickErr = e
		if id, err := a.DockerSaveImage("web:1"); id != "" || err != e {
			t.Errorf("save, none picked: %q %v", id, err)
		}
		if id, err := a.DockerLoadImages(); id != "" || err != e {
			t.Errorf("load, none picked: %q %v", id, err)
		}
	}
	picked, pickErr = file, nil
	id, err := a.DockerSaveImage("web:1")
	if err != nil {
		t.Fatal(err)
	}
	if e, out := finish(t, a, id); e != "" || !strings.Contains(out, "Saved") || offered != "web-1.tar" {
		t.Errorf("%q %q, offered %q", e, out, offered)
	}
	if b, _ := os.ReadFile(file); string(b) != archive {
		t.Errorf("%d bytes saved", len(b))
	}
	replies["GET /images/get"] = reply{200, "broken off"}
	id, _ = a.DockerSaveImage("web:1")
	if e, out := finish(t, a, id); e == "" || strings.Contains(out, "Saved") {
		t.Errorf("half an archive: %q %q", e, out)
	}
	id, _ = a.DockerLoadImages()
	if e, out := finish(t, a, id); e != "" || !strings.Contains(out, "Loaded web:1") {
		t.Errorf("%q %q", e, out)
	}
	replies["POST /images/load"] = reply{200, `{}`}
	id, _ = a.DockerLoadImages()
	if e, _ := finish(t, a, id); !strings.Contains(e, "no image in the file") {
		t.Errorf("%q", e)
	}
	id, _ = a.DockerPush("team/web:1")
	if e, out := finish(t, a, id); e != "" || out != "pushed\n" || calls()[0].Args != "push team/web:1" {
		t.Errorf("%q %q", e, out)
	}
}

func TestToldIsQuiet(t *testing.T) {
	w := newEventWriter(context.Background(), "x", "1", 1000)
	told(w)(5)
	w.Close()
	if w.kept.Len() != 0 {
		t.Error("told of every piece")
	}
}

func TestRegistriesFromTheWindow(t *testing.T) {
	a, _ := engineApp(t, map[string]reply{"GET /images/search": {200, `[{"name":"redis","is_official":true}]`}})
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	calls := dockertest.CLI(t, dockertest.Answer{Args: "login", Out: "ok"}, dockertest.Answer{Args: "logout", Out: "ok"})
	if r := a.DockerRegistries(); len(r) != 0 {
		t.Errorf("%+v", r)
	}
	if err := a.DockerLogin("https://nexus.corp:8082/", "dev", "s3cret"); err != nil || logged(a) != "login registry:nexus.corp:8082 ok" {
		t.Errorf("%v, logged %q", err, logged(a))
	}
	for _, e := range a.audit.List(100, audit.Filter{}) {
		if strings.Contains(e.Target+e.Detail, "s3cret") {
			t.Error("the password is in the activity log")
		}
	}
	if err := a.DockerLogout("nexus.corp:8082"); err != nil || len(calls()) != 2 {
		t.Error(err)
	}
	if err := a.DockerLogin("a b", "dev", "x"); err == nil || logged(a) != "login registry:? error" {
		t.Errorf("%v, logged %q", err, logged(a))
	}
	if f, err := a.DockerSearch("docker.io", "redis"); err != nil || len(f.Images) != 1 {
		t.Errorf("%+v %v", f, err)
	}
	if _, err := a.DockerTags("BAD NAME"); err == nil {
		t.Error("not a name")
	}
}

func TestBuildsFromTheWindow(t *testing.T) {
	a, _ := engineApp(t, nil)
	calls := dockertest.CLI(t,
		dockertest.Answer{Args: "buildx history ls", Out: `{"ref":"b/n/id1"}`}, dockertest.Answer{Args: "buildx history inspect", Out: `{}`},
		dockertest.Answer{Args: "buildx history rm"}, dockertest.Answer{Args: "buildx history logs"},
		dockertest.Answer{Args: "buildx ls", Out: `{"Name":"default","Driver":"docker"}`}, dockertest.Answer{Args: "buildx"}, dockertest.Answer{Args: "ps"})
	if l, err := a.DockerBuilds(""); err != nil || len(l) != 1 {
		t.Errorf("%+v %v", l, err)
	}
	if _, err := a.DockerBuild("", "id1"); err != nil {
		t.Error(err)
	}
	if err := a.DockerRemoveBuild("", "id1"); err != nil || logged(a) != "remove build:id1 ok" {
		t.Errorf("%v, logged %q", err, logged(a))
	}
	if l, err := a.DockerBuilders(); err != nil || len(l) != 1 || !l[0].Builtin {
		t.Errorf("%+v %v", l, err)
	}
	id, err := a.DockerBuilderAction("stop", "multi")
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := finish(t, a, id); e != "" {
		t.Error(e)
	}
	if id, err = a.DockerCreateBuilder("new", true); err != nil {
		t.Fatal(err)
	}
	if e, _ := finish(t, a, id); e != "" || calls()[len(calls())-1].Args != "buildx use --default new" {
		t.Errorf("%q, ran %v", e, calls())
	}
}

func TestWatchFromTheWindow(t *testing.T) {
	a, _ := engineApp(t, nil)
	if _, err := a.Watchable(); err == nil {
		t.Error("no workspace")
	}
	if _, err := a.Watch(); err == nil {
		t.Error("no workspace")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "rihtim.yaml"), []byte("version: 1\nproject: x\nservices: []\n"), 0o644)
	s, err := stack.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.stack = s
	if names, err := a.Watchable(); err == nil && len(names) != 0 {
		t.Errorf("%v", names)
	}
	id, err := a.Watch()
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := finish(t, a, id); e == "" {
		t.Error("watched nothing and said nothing")
	}
}

// With a Docker that has none of these settings nothing is started, and this computer's is not asked.
func TestDiskAndSharesNeedDockerDesktop(t *testing.T) {
	a, _ := engineApp(t, nil)
	old := engineManager
	defer func() { engineManager = old }()
	engineManager = func() *desktop.Manager { return &desktop.Manager{Kind: "engine"} }
	if _, err := a.DockerStorage(); err == nil {
		t.Error("storage")
	}
	if _, err := a.CheckDockerDisk(t.TempDir()); err == nil {
		t.Error("check")
	}
	if _, err := a.SetDockerShares([]string{"src"}, false); err == nil || len(a.tasks) != 0 {
		t.Errorf("a relative folder: %v", err)
	}
	for _, f := range []func() (string, error){
		func() (string, error) { return a.MoveDockerDisk(t.TempDir(), false) },
		func() (string, error) { return a.SetDockerShares([]string{t.TempDir()}, false) },
	} {
		id, err := f()
		if err != nil {
			t.Fatal(err)
		}
		if e, _ := finish(t, a, id); !strings.Contains(e, "Docker Desktop") {
			t.Errorf("%q", e)
		}
	}
	engineManager = func() *desktop.Manager { return &desktop.Manager{Kind: "none"} }
	if _, err := a.MoveDockerDisk(t.TempDir(), false); err == nil {
		t.Error("no Docker at all")
	}
}

func TestRemovePickedImagesFromTheWindow(t *testing.T) {
	a, asked := engineApp(t, map[string]reply{
		"GET /system/df":       {200, `{"Images":[{"Id":"a","RepoTags":["web:1"],"Size":5},{"Id":"b","RepoTags":["db:1"],"Size":5,"Containers":1}]}`},
		"DELETE /images/web:1": {200, `[]`},
	})
	res, err := a.DockerRemoveImages([]string{"a", "b"})
	if err != nil || res.Removed != 1 || len(res.Kept) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := asked(); !strings.Contains(got, "DELETE /images/web:1") || strings.Contains(got, "db:1") || strings.Contains(got, "prune") {
		t.Errorf("asked %s", got)
	}
	if l := a.audit.List(1, audit.Filter{Action: "prune"}); len(l) != 1 || l[0].Target != "images-picked" || !strings.Contains(l[0].Detail, "1 kept") {
		t.Errorf("activity: %+v", l)
	}
}
