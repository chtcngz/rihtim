package docker

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Each call passes the engine's refusal on, and gives none for a result.
func TestEngineRefusals(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func() error{
		"run":        func() error { _, err := RunContainer(ctx, RunSpec{Image: "a"}); return err },
		"has image":  func() error { _, err := HasImage(ctx, "a"); return err },
		"defaults":   func() error { _, err := GetImageDefaults(ctx, "a"); return err },
		"volume":     func() error { return CreateVolume(ctx, "v") },
		"network":    func() error { return CreateNetwork(ctx, NetworkSpec{Name: "n"}) },
		"connect":    func() error { return ConnectNetwork(ctx, "n", "c", nil) },
		"disconnect": func() error { return DisconnectNetwork(ctx, "n", "c") },
		"top":        func() error { _, err := Top(ctx, "c"); return err },
		"changes":    func() error { _, err := ContainerChanges(ctx, "c"); return err },
		"debug":      func() error { _, err := StartDebug(ctx, "c"); return err },
		"open":       func() error { _, err := OpenVolume(ctx, "v"); return err },
		"close":      func() error { return RemoveTool(ctx, "c") },
		"tag":        func() error { return TagImage(ctx, "a", "b") },
		"history":    func() error { _, err := ImageHistory(ctx, "a"); return err },
		"save":       func() error { return SaveImages(ctx, []string{"a"}, filepath.Join(t.TempDir(), "x"), nil) },
	}
	refusal := map[string]struct {
		status int
		body   string
	}{}
	for _, m := range []string{"GET", "POST", "DELETE"} {
		for _, p := range []string{"/containers/create", "/containers/c/json", "/containers/c/top", "/containers/c/changes", "/containers/c", "/images/a/json", "/images/a/tag", "/images/a/history", "/images/get", "/volumes", "/volumes/v", "/volumes/create", "/networks/create", "/networks/n/connect", "/networks/n/disconnect"} {
			refusal[m+" "+p] = struct {
				status int
				body   string
			}{500, `{"message":"the disk is full"}`}
		}
	}
	scripted(t, refusal)
	for name, f := range calls {
		says(t, name, f(), "the disk is full")
	}
	// Without an engine there is a reason too.
	mgr := NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	c, err := mgr.Upsert(DockerContext{Name: "away", Host: "tcp://127.0.0.1:1", Type: ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	mgr.Switch(c.ID)
	old := DefaultManager()
	SetDefaultManager(mgr)
	defer SetDefaultManager(old)
	for name, f := range calls {
		if f() == nil {
			t.Errorf("%s: done without an engine", name)
		}
	}
	if _, err := LoadImages(ctx, os.Args[0], nil); err == nil {
		t.Error("loaded without an engine")
	}
}

func TestImageDefaults(t *testing.T) {
	scripted(t, answers{"GET /images/redis:7/json": {200, `{"Config":{"ExposedPorts":{"6380/tcp":{},"6379/tcp":{}},"Volumes":{"/data":{}},"Env":["A=1"],"Cmd":["redis-server"],"WorkingDir":"/data","User":"redis"}}`}})
	got, err := GetImageDefaults(context.Background(), "redis:7")
	want := ImageDefaults{Ports: []string{"6379/tcp", "6380/tcp"}, Volumes: []string{"/data"}, Env: []string{"A=1"}, Command: []string{"redis-server"}, Entrypoint: []string{}, WorkDir: "/data", User: "redis"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := GetImageDefaults(context.Background(), "--x"); err == nil {
		t.Error("an option for an image")
	}
}

func TestRunSpecEdges(t *testing.T) {
	for want, s := range map[string]RunSpec{
		"command: a quote":    {Image: "a", Command: "'x"},
		"entrypoint: a quote": {Image: "a", Entrypoint: `"x`},
		"port":                {Image: "a", Ports: []string{"x:1"}},
		"two mounts at /d":    {Image: "a", Mounts: []string{"one:/d", "two:/d/"}},
		"CPUs":                {Image: "a", CPUs: -1},
		"volume":              {Image: "a", Mounts: []string{"-v:/d"}},
	} {
		says(t, want, s.Check(), want)
	}
	b, err := RunSpec{Image: "a", Entrypoint: "sh -c", Ports: []string{" ", "80"}, Mounts: []string{""}}.body()
	if err != nil || !reflect.DeepEqual(b["Entrypoint"], []string{"sh", "-c"}) || len(b["ExposedPorts"].(map[string]any)) != 1 {
		t.Errorf("%v %v", b, err)
	}
}

// A container that neither starts nor goes away again is told of: it is left behind.
func TestRunContainerLeftBehind(t *testing.T) {
	scripted(t, answers{
		"POST /containers/create":   {201, `{"Id":"c1"}`},
		"POST /containers/c1/start": {500, `{"message":"port is taken"}`},
		"DELETE /containers/c1":     {500, `{"message":"stuck"}`},
	})
	_, err := RunContainer(context.Background(), RunSpec{Image: "a"})
	says(t, "why", err, "port is taken")
	says(t, "what is left", err, "could not be removed: stuck")
}

func TestHelperThatDoesNotStart(t *testing.T) {
	a := answers{
		"GET /volumes/v": {200, `{}`}, "GET /images/alpine:latest/json": {200, `{}`},
		"POST /containers/create":   {201, `{"Id":"h1"}`},
		"POST /containers/h1/start": {500, `{"message":"no room"}`},
		"DELETE /containers/h1":     {204, ``},
	}
	got := scripted(t, a)
	_, err := OpenVolume(context.Background(), "v")
	says(t, "start", err, "no room")
	if last := (*got)[len(*got)-1]; last.method != "DELETE" {
		t.Errorf("left behind: %+v", last)
	}
	// Nor one that cannot be made, whose image is pulled first where nothing else sees to it.
	delete(a, "GET /images/alpine:latest/json")
	a["POST /images/create"] = struct {
		status int
		body   string
	}{200, `{"status":"done"}`}
	a["POST /containers/create"] = struct {
		status int
		body   string
	}{500, `{"message":"no room at all"}`}
	_, err = OpenVolume(context.Background(), "v")
	says(t, "create", err, "no room at all")
}

func TestTopWithoutProcesses(t *testing.T) {
	scripted(t, answers{"GET /containers/c/top": {200, `{"Titles":["PID"]}`}})
	if p, err := Top(context.Background(), "c"); err != nil || p.Rows == nil {
		t.Errorf("%+v %v", p, err)
	}
}

func TestImageArchiveEdges(t *testing.T) {
	ctx := context.Background()
	useBody := "short"
	scripted(t, answers{"GET /images/get": {200, useBody}})
	dir := t.TempDir()
	says(t, "none", SaveImages(ctx, nil, filepath.Join(dir, "x"), nil), "no image")
	says(t, "bad name", SaveImages(ctx, []string{"-x"}, filepath.Join(dir, "x"), nil), "")
	says(t, "not whole", SaveImages(ctx, []string{"a"}, filepath.Join(dir, "x"), nil), "not whole")
	if SaveImages(ctx, []string{"a"}, filepath.Join(dir, "no", "x"), nil) == nil {
		t.Error("saved into a folder that is not there")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left behind %v", left)
	}
	if _, err := LoadImages(ctx, filepath.Join(dir, "none"), nil); err == nil {
		t.Error("loaded from a file that is not there")
	}
	if wholeArchive(closedFile(t), 10) == nil {
		t.Error("a file that cannot be read back")
	}
	if _, err := ImageHistory(ctx, "-x"); err == nil {
		t.Error("an option for an image")
	}
}

func closedFile(t *testing.T) io.ReaderAt {
	f, err := os.Create(filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	return f
}

func TestRegistriesSkipWhatIsNone(t *testing.T) {
	withConfig(t, `{"auths":{"https://":{"auth":"ZGV2OnB3"}}}`, nil)
	for _, r := range Registries() {
		if strings.TrimSpace(r.Host) == "" {
			t.Errorf("%+v", r)
		}
	}
}
