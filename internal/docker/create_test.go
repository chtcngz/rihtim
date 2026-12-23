package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSplitArgs(t *testing.T) {
	for in, want := range map[string][]string{
		``:                              nil,
		`sleep  600`:                    {"sleep", "600"},
		`sh -c "echo 'a b' && ls"`:      {"sh", "-c", "echo 'a b' && ls"},
		`--dir C:\app "C:\My Files" ''`: {"--dir", `C:\app`, `C:\My Files`, ""},
		`a\ b 'c\d' "x\"y"`:             {"a b", `c\d`, `x"y`},
	} {
		if got, err := SplitArgs(in); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("SplitArgs(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := SplitArgs(`sh -c "echo`); err == nil {
		t.Error("an open quote")
	}
}

func TestParsePort(t *testing.T) {
	for in, want := range map[string]struct {
		inside string
		b      portBinding
	}{
		"8080:80":             {"80/tcp", portBinding{"", "8080"}},
		"80":                  {"80/tcp", portBinding{}},
		"127.0.0.1:53:53/udp": {"53/udp", portBinding{"127.0.0.1", "53"}},
		"[::1]:8080:80":       {"80/tcp", portBinding{"::1", "8080"}},
		"127.0.0.1::80":       {"80/tcp", portBinding{"127.0.0.1", ""}},
	} {
		if inside, b, err := parsePort(in); err != nil || inside != want.inside || b != want.b {
			t.Errorf("parsePort(%q) = %q %+v %v", in, inside, b, err)
		}
	}
	for _, in := range []string{"", "x:80", "8080:", "8080:80/icmp", "70000:80", "host:1:2", "0"} {
		if _, _, err := parsePort(in); err == nil {
			t.Errorf("parsePort(%q) was taken", in)
		}
	}
}

func TestParseMount(t *testing.T) {
	for in, want := range map[string]mountSpec{
		"data:/var/lib/data":  {Type: "volume", Source: "data", Target: "/var/lib/data"},
		`C:\my site:/site:ro`: {Type: "bind", Source: `C:\my site`, Target: "/site", ReadOnly: true},
		"D:/x:/y":             {Type: "bind", Source: "D:/x", Target: "/y"},
		"/srv/a:/a:rw":        {Type: "bind", Source: "/srv/a", Target: "/a"},
		"/cache":              {Type: "volume", Target: "/cache"},
	} {
		if got, err := parseMount(in); err != nil || got != want {
			t.Errorf("parseMount(%q) = %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"data", "./src:/src", "a/b:/c", "data:/", "data:rel", `C:\only`, ":/x", "a:/b:c"} {
		if m, err := parseMount(in); err == nil {
			t.Errorf("parseMount(%q) was taken: %+v", in, m)
		}
	}
}

func TestRunSpecCheck(t *testing.T) {
	ok := RunSpec{Image: "nginx:1.27"}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*RunSpec){
		"image":   func(s *RunSpec) { s.Image = "../x" },
		"option":  func(s *RunSpec) { s.Image = "--privileged" },
		"name":    func(s *RunSpec) { s.Name = "a b" },
		"env":     func(s *RunSpec) { s.Env = []string{"NOVALUE"} },
		"restart": func(s *RunSpec) { s.Restart = "sometimes" },
		"rm":      func(s *RunSpec) { s.AutoRemove, s.Restart = true, "always" },
		"memory":  func(s *RunSpec) { s.MemoryMB = 1 },
		"targets": func(s *RunSpec) { s.Mounts = []string{"a:/x", "b:/x/"} },
	} {
		s := ok
		change(&s)
		if s.Check() == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// asked is a request a fake engine got.
type asked struct {
	method, path string
	body         map[string]any
}

// scripted is an engine answering by "METHOD /path": a status and a body.
func scripted(t *testing.T, answers map[string]struct {
	status int
	body   string
}) *[]asked {
	t.Helper()
	var got []asked
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := asked{method: r.Method, path: r.URL.RequestURI()}
		json.NewDecoder(r.Body).Decode(&a.body)
		got = append(got, a)
		x, ok := answers[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"no such thing"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(x.status)
		w.Write([]byte(x.body))
	}))
	return &got
}

type answers = map[string]struct {
	status int
	body   string
}

func TestRunContainer(t *testing.T) {
	got := scripted(t, answers{
		"POST /containers/create":   {201, `{"Id":"c1","Warnings":null}`},
		"POST /containers/c1/start": {204, ""},
	})
	res, err := RunContainer(context.Background(), RunSpec{
		Image: "nginx:1.27", Name: "web", Command: "nginx -g 'daemon off;'", Env: []string{"A=1=2", " "},
		Ports: []string{"8080:80", "8443:443"}, Mounts: []string{"data:/data"}, Network: "app_default", Restart: "always", MemoryMB: 64, CPUs: 1.5,
	})
	if err != nil || res.ID != "c1" || res.Warnings == nil {
		t.Fatalf("%+v %v", res, err)
	}
	a := (*got)[0]
	host := a.body["HostConfig"].(map[string]any)
	if a.path != "/containers/create?name=web" || !reflect.DeepEqual(a.body["Cmd"], []any{"nginx", "-g", "daemon off;"}) || !reflect.DeepEqual(a.body["Env"], []any{"A=1=2"}) {
		t.Errorf("asked %+v", a)
	}
	if host["Memory"] != float64(64<<20) || host["NanoCpus"] != 1.5e9 || host["NetworkMode"] != "app_default" || len(host["PortBindings"].(map[string]any)) != 2 {
		t.Errorf("host %+v", host)
	}
	// The image's own command and entrypoint stay when none is given.
	if _, set := a.body["Entrypoint"]; set {
		t.Error("the entrypoint was cleared")
	}
}

func TestRunContainerThatDoesNotStart(t *testing.T) {
	got := scripted(t, answers{
		"POST /containers/create":   {201, `{"Id":"c1"}`},
		"POST /containers/c1/start": {500, `{"message":"port is already allocated"}`},
		"DELETE /containers/c1":     {204, ""},
	})
	_, err := RunContainer(context.Background(), RunSpec{Image: "nginx", Ports: []string{"80:80"}})
	if err == nil || !strings.Contains(err.Error(), "already allocated") {
		t.Fatalf("%v", err)
	}
	if last := (*got)[len(*got)-1]; last.method != "DELETE" {
		t.Errorf("the container that did not start was left: %+v", *got)
	}
}

func TestHasImage(t *testing.T) {
	scripted(t, answers{"GET /images/here:1/json": {200, `{}`}, "GET /images/broken/json": {500, `{"message":"oops"}`}})
	ctx := context.Background()
	if ok, err := HasImage(ctx, "here:1"); !ok || err != nil {
		t.Errorf("%v %v", ok, err)
	}
	if ok, err := HasImage(ctx, "gone:1"); ok || err != nil {
		t.Errorf("a missing image: %v %v", ok, err)
	}
	if _, err := HasImage(ctx, "broken"); err == nil {
		t.Error("a failing engine is not a missing image")
	}
}

func TestCreateVolume(t *testing.T) {
	got := scripted(t, answers{"GET /volumes/taken": {200, `{}`}, "POST /volumes/create": {201, `{}`}})
	ctx := context.Background()
	if err := CreateVolume(ctx, "taken"); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("%v", err)
	}
	if err := CreateVolume(ctx, "../x"); err == nil {
		t.Error("a bad name")
	}
	if err := CreateVolume(ctx, "data"); err != nil {
		t.Fatal(err)
	}
	if last := (*got)[len(*got)-1]; last.path != "/volumes/create" || last.body["Name"] != "data" {
		t.Errorf("%+v", last)
	}
}

func TestNetworks(t *testing.T) {
	got := scripted(t, answers{
		"POST /networks/create": {201, `{}`}, "POST /networks/n1/connect": {200, ""}, "POST /networks/n1/disconnect": {200, ""},
	})
	ctx := context.Background()
	for _, bad := range []NetworkSpec{
		{Name: ""}, {Name: "a", Gateway: "10.0.0.1"}, {Name: "a", Subnet: "10.0.0.5/16"}, {Name: "a", Subnet: "10.0.0.0/16", Gateway: "10.1.0.1"},
	} {
		if CreateNetwork(ctx, bad) == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	if len(*got) != 0 {
		t.Fatal("the engine was asked for a bad network")
	}
	if err := CreateNetwork(ctx, NetworkSpec{Name: "apps", Subnet: "10.9.0.0/16", Gateway: "10.9.0.1", Internal: true}); err != nil {
		t.Fatal(err)
	}
	if b := (*got)[0].body; b["Driver"] != "bridge" || b["Internal"] != true || b["IPAM"] == nil {
		t.Errorf("%+v", b)
	}
	if err := ConnectNetwork(ctx, "n1", "c1", []string{"db", " "}); err != nil {
		t.Fatal(err)
	}
	if b := (*got)[1].body; b["Container"] != "c1" || !reflect.DeepEqual(b["EndpointConfig"], map[string]any{"Aliases": []any{"db"}}) {
		t.Errorf("%+v", b)
	}
	if err := ConnectNetwork(ctx, "n1", "c1", []string{"a b"}); err == nil {
		t.Error("a bad alias")
	}
	if err := DisconnectNetwork(ctx, "n1", "c1"); err != nil {
		t.Fatal(err)
	}
}

// An engine with no image and no volume has empty lists, not none: the screens count them.
func TestObjectsOfAnEmptyEngine(t *testing.T) {
	scripted(t, answers{"GET /system/df": {200, `{"Images":null,"Volumes":null,"BuildCache":null}`}, "GET /images/json": {200, `[]`}})
	o, err := GetObjects(context.Background())
	if err != nil || o.Images == nil || o.Volumes == nil {
		t.Errorf("%#v %v", o, err)
	}
}

// A container whose making is cancelled on its way is made by the engine all the same: it is removed.
func TestRunContainerCancelledWhileMade(t *testing.T) {
	for _, debug := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		var made, removed, started atomic.Bool
		useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "POST /containers/create":
				io.Copy(io.Discard, r.Body)
				cancel()
				time.Sleep(50 * time.Millisecond) // the engine finishes what it began
				made.Store(true)
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(`{"Id":"c1"}`))
			case "POST /containers/c1/start":
				started.Store(true)
				w.WriteHeader(http.StatusNoContent)
			case "DELETE /containers/c1":
				removed.Store(true)
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		_, err := RunContainer(ctx, RunSpec{Image: "app:1", Debug: debug})
		time.Sleep(100 * time.Millisecond)
		if !errors.Is(err, context.Canceled) || !made.Load() || !removed.Load() || started.Load() {
			t.Errorf("debug %v: err %v, made %v, removed %v, started %v", debug, err, made.Load(), removed.Load(), started.Load())
		}
		cancel()
	}
}
