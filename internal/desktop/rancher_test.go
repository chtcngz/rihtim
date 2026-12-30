package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const rancherOS = "Rancher Desktop WSL Distribution"

func TestKindOfRancher(t *testing.T) {
	usual := "npipe:////./pipe/docker_engine"
	for _, c := range []struct {
		name                    string
		app, own, rancher, last bool
		c                       Connected
		want                    string
	}{
		{"it answers", false, false, true, true, Connected{Host: usual, Local: true, ID: "a", OS: rancherOS}, "rancher"},
		{"beside Docker Desktop and Rıhtım's own", true, true, true, true, Connected{Host: usual, Local: true, ID: "a", OS: rancherOS}, "rancher"},
		{"its app is not found", false, false, false, true, Connected{Host: usual, Local: true, ID: "a", OS: rancherOS}, "other"},
		{"on another computer", false, false, true, false, Connected{Host: "tcp://build:2375", FromEnv: true, ID: "a", OS: rancherOS}, "other"},
		{"stopped, the only one", false, false, true, false, Connected{Host: usual, Local: true}, "rancher"},
		{"stopped, the last of two", true, false, true, true, Connected{Host: usual, Local: true}, "rancher"},
		{"stopped, Docker Desktop was the last", true, false, true, false, Connected{Host: usual, Local: true}, "desktop"},
		{"stopped, Rıhtım's own was the last", false, true, true, false, Connected{Host: usual, Local: true}, "own"},
		{"Rıhtım's own by its address", false, true, true, true, Connected{Host: "npipe:////./pipe/rihtim_engine", FromEnv: true, Local: true}, "own"},
		{"Docker Desktop answers", true, false, true, false, Connected{Host: usual, Local: true, ID: "b", OS: osDesktop}, "desktop"},
		{"DOCKER_HOST in WSL, stopped", false, false, true, true, Connected{Host: "tcp://localhost:2375", FromEnv: true, Local: true}, "wsl"},
	} {
		if got := kindOf("windows", c.app, false, c.own, c.rancher, c.last, c.c); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestRancherLast(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "rancher-last")
	for i, c := range []struct {
		c    Connected
		want bool
	}{
		{Connected{}, false},
		{Connected{OS: rancherOS}, true},
		{Connected{}, true}, // stopped
		{Connected{OS: "Ubuntu", FromEnv: true}, true},
		{Connected{OS: osDesktop}, false},
		{Connected{}, false},
	} {
		if got := rancherLast(mark, c.c); got != c.want {
			t.Errorf("%d: %v", i, got)
		}
	}
}

func TestRancherIsFound(t *testing.T) {
	programs, elsewhere := t.TempDir(), t.TempDir()
	if got := rancherIn("", programs); got != "" {
		t.Error(got)
	}
	bin := filepath.Join(elsewhere, "resources", "resources", "win32", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe, tool := filepath.Join(elsewhere, rancherName), filepath.Join(bin, "rdctl.exe")
	for _, p := range []string{exe, tool} {
		if err := os.WriteFile(p, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := rancherIn(tool, programs); got != exe {
		t.Error(got)
	}
	if got := rdctl(exe); got != tool {
		t.Error(got)
	}
	if got := rdctl(filepath.Join(programs, rancherName)); got != "rdctl" {
		t.Error(got)
	}
}

// Its daemon.json is not Rıhtım's to change, WSL's limits are; its distributions are not the person's.
func TestRancherSettings(t *testing.T) {
	m, f := testManager(t)
	m.Kind, m.Paths.Store, m.Paths.Daemon = "rancher", "", ""
	s, err := m.Read(t.Context(), distros)
	if err != nil || s.WSL == nil || !s.WSLEngine || !s.Running || s.DaemonWritable {
		t.Errorf("%+v %v", s, err)
	}
	text := "{}"
	if err := m.Check(Change{Daemon: &text}, nil); err == nil || !strings.Contains(err.Error(), "daemon.json") {
		t.Error(err)
	}
	if err := m.Check(Change{WSL: &WSL{Memory: "8"}}, nil); err != nil {
		t.Error(err)
	}
	if len(f.did) != 0 {
		t.Error(f.did)
	}
	list := "  NAME STATE VERSION\n* Ubuntu Running 2\n  rancher-desktop Running 2\n  rancher-desktop-data Stopped 2\n"
	if got := parseDistros(list, "Ubuntu\nrancher-desktop"); len(got) != 1 || got[0].Name != "Ubuntu" {
		t.Errorf("%+v", got)
	}
}
