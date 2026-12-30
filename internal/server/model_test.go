package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestFit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the paths are Linux's")
	}
	w := Workspace{Root: "/work/shop", Back: []string{"/work/shop/.rihtim/seen"}, Base: "/home/me/rihtim-workspaces/shop", Socket: "/run/user/1000/docker.sock"}
	var model map[string]any
	if err := json.Unmarshal([]byte(`{"services":{
	"api":{"profiles":["x"],"build":{"context":"/work/shop/api","secrets":[{"source":"token"}]},
	 "volumes":[{"type":"bind","source":"/work/shop/a$$b","target":"/a","read_only":true},{"type":"volume","source":"data","target":"/d"},
	  {"type":"bind","source":"/work/shop/.rihtim/seen","target":"/seen"},{"type":"bind","source":"/var/run/docker.sock","target":"/var/run/docker.sock"},
	  {"type":"bind","source":"/etc/localtime","target":"/etc/localtime"},{"type":"bind","source":"/work/common/x","target":"/x"},{"type":"bind","source":"/","target":"/host"}],
	 "ports":[{"target":80,"published":"8080"},{"target":81,"published":"8081","host_ip":"0.0.0.0"}],
	 "secrets":[{"source":"token"}]}},
	"volumes":{"data":{},"dir":{"driver_opts":{"type":"none","o":"bind","device":"/work/shop/dir"}}},
	"secrets":{"token":{"name":"shop_token","file":"/work/shop/token"},"env":{"environment":"X"}},
	"configs":{"c":{"file":"/work/shop/c.conf"}}}`), &model); err != nil {
		t.Fatal(err)
	}
	items, err := w.Fit(model)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.MarshalIndent(model, "", "")
	text := string(out)
	for _, want := range []string{
		`"source": "/home/me/rihtim-workspaces/shop/workspace/a$$b"`, `"source": "/home/me/rihtim-workspaces/shop/workspace/.rihtim/seen"`,
		`"source": "/run/user/1000/docker.sock"`, `"source": "/etc/localtime"`, `"source": "/"`, `"source": "/home/me/rihtim-workspaces/shop/outside/`,
		`"host_ip": "127.0.0.1"`, `"host_ip": "0.0.0.0"`, `"context": "/work/shop/api"`, `"device": "/home/me/rihtim-workspaces/shop/workspace/dir"`,
		`"file": "/home/me/rihtim-workspaces/shop/workspace/token"`, `"file": "/work/shop/token"`, `"source": "token_rihtim_build"`, `"target": "token"`,
		`"file": "/home/me/rihtim-workspaces/shop/workspace/c.conf"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %s in\n%s", want, text)
		}
	}
	if strings.Contains(text, "profiles") {
		t.Error("the profiles are still there")
	}
	var local []string
	for _, it := range items {
		local = append(local, it.Local)
		if it.Back != (it.Local == "/work/shop/.rihtim/seen") {
			t.Errorf("%+v", it)
		}
	}
	if !slices.Equal(local, []string{"/work/shop/a$b", "/work/shop/.rihtim/seen", "/work/common/x", "/work/shop/dir", "/work/shop/c.conf", "/work/shop/token"}) {
		t.Errorf("to copy: %q", local)
	}

	home, _ := os.UserHomeDir()
	model = map[string]any{"services": map[string]any{"a": map[string]any{"volumes": []any{map[string]any{"type": "bind", "source": filepath.Clean(home)}}}}}
	if _, err := w.Fit(model); err == nil {
		t.Error("a whole home folder would be copied")
	}
}

// The files of a workspace on Windows are found by their Windows paths and go to the server's.
func TestFitOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the paths are Windows's")
	}
	w := Workspace{Root: `C:\work\shop`, Base: "/home/me/rihtim-workspaces/shop", Socket: "/var/run/docker.sock"}
	model := map[string]any{"services": map[string]any{"web": map[string]any{"volumes": []any{
		map[string]any{"type": "bind", "source": `C:\work\shop\web\page`, "target": "/a"},
		map[string]any{"type": "bind", "source": `D:\common\x`, "target": "/b"},
	}}}}
	items, err := w.Fit(model)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(model)
	if !strings.Contains(string(out), `"/home/me/rihtim-workspaces/shop/workspace/web/page"`) || !strings.Contains(string(out), `"/home/me/rihtim-workspaces/shop/outside/`) {
		t.Errorf("%s", out)
	}
	if len(items) != 2 || items[0].Local != `C:\work\shop\web\page` || items[1].Local != `D:\common\x` {
		t.Errorf("to copy: %+v", items)
	}
}
