package ownengine

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestPaths(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\Ayşe\proje`:            "/mnt/c/Users/Ayşe/proje",
		`d:/veri`:                        "/mnt/d/veri",
		`C:\`:                            "/mnt/c",
		`C:`:                             "/mnt/c",
		`//c/Users/x`:                    "/mnt/c/Users/x",
		`/run/desktop/mnt/host/c/x`:      "/mnt/c/x",
		`/c/Users/x`:                     "/mnt/c/Users/x",
		`/x`:                             "/x",
		`/host_mnt/D/x`:                  "/mnt/d/x",
		`/var/run/docker.sock`:           "/var/run/docker.sock",
		`//var/run/docker.sock`:          "//var/run/docker.sock",
		`veri`:                           "veri",
		`\\wsl.localhost\Ubuntu\home\me`: `\\wsl.localhost\Ubuntu\home\me`,
	} {
		if got := toLinux(in); got != want {
			t.Errorf("toLinux(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"/mnt/c/Users/x": `C:\Users\x`, "/mnt/c": `C:\`, "/mnt/wsl/x": "/mnt/wsl/x", "/var/lib/docker": "/var/lib/docker",
	} {
		if got := toWindows(in); got != want {
			t.Errorf("toWindows(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`C:\a b\c:/data:ro`: "/mnt/c/a b/c:/data:ro", "veri:/data": "veri:/data", "/x:/y": "/x:/y", `C:\only`: `C:\only`,
	} {
		if got := bind(in, toLinux); got != want {
			t.Errorf("bind(%q) = %q, want %q", in, got, want)
		}
	}
}

func same(t *testing.T, got []byte, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestCreate(t *testing.T) {
	do := rewrites(httptest.NewRequest("POST", "/v1.51/containers/create?name=a", nil))
	for in, want := range map[string]string{
		`{"Image":"a","HostConfig":{"Memory":9007199254740993,"Binds":["C:\\x:/x"],"Mounts":[{"Type":"bind","Source":"C:\\y"},{"Type":"volume","Source":"v"}]}}`: `{"Image":"a","HostConfig":{"Memory":9007199254740993,"Binds":["/mnt/c/x:/x"],"Mounts":[{"Type":"bind","Source":"/mnt/c/y"},{"Type":"volume","Source":"v"}],"ExtraHosts":["host.docker.internal:host-gateway"]}}`,
		`{"Image":"a"}`: `{"Image":"a","HostConfig":{"ExtraHosts":["host.docker.internal:host-gateway"]}}`,
		`{"HostConfig":{"ExtraHosts":["a:1.2.3.4","host.docker.internal:10.0.0.1"]}}`: `{"HostConfig":{"ExtraHosts":["a:1.2.3.4","host.docker.internal:10.0.0.1"]}}`,
		`{"HostConfig":{"NetworkMode":"container:abc"}}`:                              `{"HostConfig":{"NetworkMode":"container:abc"}}`,
		`null`: `null`,
	} {
		same(t, do([]byte(in)), want)
	}
	if got := string(do([]byte("not json"))); got != "not json" {
		t.Error(got)
	}
	v := rewrites(httptest.NewRequest("POST", "/volumes/create", nil))
	same(t, v([]byte(`{"Name":"v","DriverOpts":{"o":"bind","device":"C:\\x"}}`)), `{"Name":"v","DriverOpts":{"o":"bind","device":"/mnt/c/x"}}`)
	if rewrites(httptest.NewRequest("POST", "/containers/create/x", nil)) != nil || rewrites(httptest.NewRequest("GET", "/containers/create", nil)) != nil {
		t.Error("another request is changed")
	}
}

func TestAnswers(t *testing.T) {
	list := answers(httptest.NewRequest("GET", "/v1.51/containers/json?all=1", nil))
	same(t, list([]byte(`[{"Id":"1","Mounts":[{"Type":"bind","Source":"/mnt/c/x"}]},{"Id":"2"}]`)), `[{"Id":"1","Mounts":[{"Type":"bind","Source":"C:\\x"}]},{"Id":"2"}]`)
	one := answers(httptest.NewRequest("GET", "/containers/abc/json", nil))
	same(t, one([]byte(`{"HostConfig":{"Binds":["/mnt/c/x:/y:ro","v:/z"]},"Mounts":[{"Type":"bind","Source":"/mnt/c/x"}]}`)), `{"HostConfig":{"Binds":["C:\\x:/y:ro","v:/z"]},"Mounts":[{"Type":"bind","Source":"C:\\x"}]}`)
	if answers(httptest.NewRequest("GET", "/images/json", nil)) != nil {
		t.Error("images are changed")
	}
}
