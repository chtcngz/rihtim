package desktop

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestKindOf(t *testing.T) {
	pipe, tcp := "npipe:////./pipe/docker_engine", "tcp://localhost:2375"
	for _, c := range []struct {
		name         string
		os           string
		app, dockerd bool
		c            Connected
		want         string
	}{
		{"Docker Desktop", "windows", true, false, Connected{Host: pipe, Local: true, ID: "a", OS: osDesktop}, "desktop"},
		// 2026-12-26: Docker Desktop is installed, DOCKER_HOST leads to the engine in Ubuntu.
		{"DOCKER_HOST in WSL", "windows", true, false, Connected{Host: tcp, FromEnv: true, Local: true, ID: "b", OS: "Ubuntu 24.04.3 LTS"}, "wsl"},
		{"the same, stopped", "windows", true, false, Connected{Host: tcp, FromEnv: true, Local: true}, "wsl"},
		{"DOCKER_HOST elsewhere", "windows", true, false, Connected{Host: "tcp://build:2375", FromEnv: true, ID: "c", OS: "Debian"}, "other"},
		{"DOCKER_HOST elsewhere, stopped", "windows", true, false, Connected{Host: "tcp://build:2375", FromEnv: true}, "other"},
		{"DOCKER_HOST on Docker Desktop, stopped", "windows", true, false, Connected{Host: "npipe:////./pipe/dockerDesktopLinuxEngine", FromEnv: true, Local: true}, "desktop"},
		{"Docker Desktop stopped", "windows", true, false, Connected{Host: pipe, Local: true}, "desktop"},
		{"no Docker Desktop", "windows", false, false, Connected{Host: pipe, Local: true}, "wsl"},
		{"Linux, both", "linux", true, true, Connected{Host: "unix:///var/run/docker.sock", Local: true, ID: "d", OS: "Ubuntu"}, "engine"},
		{"Linux, stopped", "linux", false, true, Connected{Host: "unix:///var/run/docker.sock", Local: true}, "engine"},
		{"Linux, none", "linux", false, false, Connected{Host: "unix:///var/run/docker.sock", Local: true}, "none"},
		{"macOS, Colima", "darwin", true, false, Connected{Host: "unix:///Users/a/.colima/docker.sock", FromEnv: true, Local: true, ID: "e", OS: "Ubuntu"}, "other"},
		{"macOS, stopped", "darwin", true, false, Connected{Host: "unix:///var/run/docker.sock", Local: true}, "desktop"},
	} {
		if got := kindOf(c.os, c.app, c.dockerd, false, false, false, c.c); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// Rıhtım's own engine is set up. Docker Desktop, or an engine of the person's own, is never taken for it.
func TestKindOfOwn(t *testing.T) {
	usual, own := "npipe:////./pipe/docker_engine", "npipe:////./pipe/rihtim_engine"
	for _, c := range []struct {
		name string
		app  bool
		c    Connected
		want string
	}{
		{"it answers", false, Connected{Host: usual, Local: true, ID: "a", OS: "Alpine Linux v3.25"}, "own"},
		{"it does not", false, Connected{Host: usual, Local: true}, "own"},
		{"Docker Desktop came later", true, Connected{Host: usual, Local: true, ID: "b", OS: osDesktop}, "desktop"},
		{"the same, stopped", true, Connected{Host: usual, Local: true}, "desktop"},
		{"by its own address, beside Docker Desktop", true, Connected{Host: own, FromEnv: true, Local: true}, "own"},
		{"another at the usual address", false, Connected{Host: usual, Local: true, ID: "c", OS: "Ubuntu 24.04"}, "wsl"},
		{"DOCKER_HOST in WSL", false, Connected{Host: "tcp://localhost:2375", FromEnv: true, Local: true}, "wsl"},
	} {
		if got := kindOf("windows", c.app, false, true, false, false, c.c); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestOwnEngine(t *testing.T) {
	var did []string
	up := true
	o := newOwnEngine(&wslEngine{wsl: func(_ context.Context, in string, args ...string) (string, error) {
		did = append(did, args[1])
		return "{}", nil
	}}, "v9")
	o.stop = func(context.Context) error { up = false; did = append(did, "stop"); return nil }
	o.start = func(_ context.Context, app string) error { up = true; did = append(did, "start "+app); return nil }
	o.running = func(context.Context) bool { return up }
	m := &Manager{Kind: "own", os: "windows", control: o, Paths: Paths{Daemon: wslDaemon, Backups: t.TempDir()}}
	text := `{"debug":true}`
	var out bytes.Buffer
	if err := m.Apply(t.Context(), Change{Daemon: &text}, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	// Its daemon.json is kept and written while it is stopped, in its own distribution.
	if got := strings.Join(did, ","); got != "stop,rihtim-engine,rihtim-engine,start v9" {
		t.Error(got)
	}
	s, err := m.Read(t.Context(), nil)
	if err != nil || s.Distro != "rihtim-engine" || !s.Running || s.Daemon != "{}" || !s.DaemonWritable {
		t.Errorf("%+v %v", s, err)
	}
}

// fakeWSL is a computer with these distributions; engines: the ID of the Docker running in each,
// "" for one that has Docker, stopped.
type fakeWSL struct {
	running []string
	stopped []string
	engines map[string]string
	daemon  string
	did     []string
	// Docker Desktop's WSL integration: every distribution's docker.sock is Docker Desktop's.
	integrated bool
	// Docker's data is not in /var/lib/docker.
	moved bool
}

func (f *fakeWSL) run(_ context.Context, stdin string, args ...string) (string, error) {
	line := strings.Join(args, " ")
	if line == "--list --running --quiet" {
		return strings.Join(f.running, "\r\n"), nil
	}
	if line == "--list --verbose" {
		out := "  NAME STATE VERSION\r\n* docker-desktop Running 2\r\n"
		for _, d := range append(append([]string{}, f.running...), f.stopped...) {
			out += "  " + d + " Any 2\r\n"
		}
		return out, nil
	}
	if line == "--shutdown" {
		f.did = append(f.did, line)
		return "", nil
	}
	distro, script := args[1], args[len(args)-1]
	id, has := f.engines[distro]
	switch {
	case script == idScript:
		if id == "" || f.moved {
			return "", errors.New("exit status 1")
		}
		return id + "\n", nil
	case script == "{{.ID}}":
		if f.integrated {
			return "id-desktop\n", nil
		}
		if id == "" {
			return "", errors.New("cannot connect")
		}
		return id + "\n", nil
	case script == "command -v dockerd":
		if !has {
			return "", errors.New("exit status 127")
		}
		return "/usr/bin/dockerd\n", nil
	case script == readScript:
		return f.daemon, nil
	case script == writeScript:
		f.daemon = stdin
		f.did = append(f.did, "write "+distro)
	case script == stopScript:
		f.engines[distro] = ""
		f.did = append(f.did, "stop "+distro)
	case script == startScript:
		f.engines[distro] = "id-" + distro
		f.did = append(f.did, "start "+distro)
	default:
		return "", errors.New("not expected: " + line)
	}
	return "", nil
}

func (f *fakeWSL) engine(memory, distro string, c Connected) *wslEngine {
	c.Ask = func(context.Context) (string, error) {
		if f.engines[distro] == "" {
			return "", errors.New("refused")
		}
		return f.engines[distro], nil
	}
	return &wslEngine{engine: c, memory: memory, wsl: f.run, leave: func(args ...string) error {
		f.did = append(f.did, "stay in "+args[1])
		return nil
	}}
}

func TestStopIsForTheEngineInItsDistribution(t *testing.T) {
	memory := filepath.Join(t.TempDir(), "wsl-engine.json")
	f := &fakeWSL{running: []string{"Debian", "Ubuntu"}, stopped: []string{"Arch"}, engines: map[string]string{"Debian": "id-Debian", "Ubuntu": "id-Ubuntu", "Arch": ""}}
	host := "tcp://localhost:2375"
	w := f.engine(memory, "Ubuntu", Connected{Host: host, ID: "id-Ubuntu", OS: "Ubuntu"})
	if err := w.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Neither WSL nor another distribution's Docker was touched.
	if want := []string{"stop Ubuntu"}; !reflect.DeepEqual(f.did, want) {
		t.Fatalf("%v", f.did)
	}
	// Stopped, it cannot tell its ID: the distribution is remembered, for this address only.
	w = f.engine(memory, "Ubuntu", Connected{Host: host})
	if w.Running() {
		t.Error("runs")
	}
	if err := w.Start(); err != nil || !reflect.DeepEqual(f.did[1:], []string{"start Ubuntu", "stay in Ubuntu"}) || !w.Running() {
		t.Errorf("%v, %v", err, f.did)
	}
	if d, err := f.engine(memory, "Ubuntu", Connected{Host: "tcp://127.0.0.1:9999"}).find(context.Background()); err == nil {
		t.Errorf("guessed %s of three", d)
	}
}

func TestFindDistributionBesideDockerDesktop(t *testing.T) {
	for _, c := range []struct{ integrated, moved bool }{{true, false}, {false, true}} {
		f := &fakeWSL{running: []string{"Debian", "Ubuntu"}, engines: map[string]string{"Ubuntu": "id-Ubuntu"}, integrated: c.integrated, moved: c.moved}
		if d, err := f.engine("", "Ubuntu", Connected{Host: "tcp://localhost:2375", ID: "id-Ubuntu", OS: "Ubuntu"}).find(context.Background()); err != nil || d != "Ubuntu" {
			t.Errorf("%+v: %q, %v", c, d, err)
		}
	}
}

func TestFindDistribution(t *testing.T) {
	ctx := context.Background()
	f := &fakeWSL{running: []string{"Debian"}, stopped: []string{"Ubuntu"}, engines: map[string]string{"Ubuntu": ""}}
	if d, err := f.engine("", "Ubuntu", Connected{Host: "npipe"}).find(ctx); err != nil || d != "Ubuntu" {
		t.Errorf("the only one with Docker: %q, %v", d, err)
	}
	if _, err := f.engine("", "Ubuntu", Connected{Host: "tcp://x", ID: "podman"}).find(ctx); err == nil || !strings.Contains(err.Error(), "tcp://x") {
		t.Errorf("an engine that is in none: %v", err)
	}
	f.engines = map[string]string{}
	if _, err := f.engine("", "Ubuntu", Connected{}).find(ctx); err == nil {
		t.Error("no Docker anywhere")
	}
}

// Its daemon.json is the distribution's, not the one Docker Desktop reads on Windows.
func TestSettingsOfAnEngineInWSL(t *testing.T) {
	dir := t.TempDir()
	f := &fakeWSL{running: []string{"Ubuntu"}, engines: map[string]string{"Ubuntu": "id-Ubuntu"}, daemon: `{"debug": true}`}
	m := &Manager{Kind: "wsl", os: "windows", Threads: 8, MemoryMB: 16 << 10, Paths: Paths{Daemon: wslDaemon, WSL: filepath.Join(dir, ".wslconfig"), Backups: filepath.Join(dir, "backups")}}
	m.control = f.engine("", "Ubuntu", Connected{Host: "tcp://localhost:2375", ID: "id-Ubuntu", OS: "Ubuntu"})
	s, err := m.Read(context.Background(), []Distro{{Name: "Ubuntu", Running: true}, {Name: "Debian"}})
	if err != nil || s.Distro != "Ubuntu" || s.Daemon != `{"debug": true}` || !s.DaemonWritable || !s.Distros[0].On || s.Distros[1].On {
		t.Fatalf("%+v, %v", s, err)
	}
	text := "{\"debug\": false}"
	edits, err := m.edits(Change{Daemon: &text}, nil)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := m.backup(context.Background(), edits)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(backup, "daemon.json")); got != `{"debug": true}` {
		t.Errorf("backed up %q", got)
	}
	if err := m.writeFile(context.Background(), edits[0].path, edits[0].data); err != nil || f.daemon != text+"\n" {
		t.Errorf("%q, %v", f.daemon, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".docker")); err == nil {
		t.Error("written on Windows")
	}

	f.engines = map[string]string{"Ubuntu": "another"}
	m.control = f.engine("", "Ubuntu", Connected{Host: "tcp://localhost:2375", ID: "gone", OS: "Fedora"})
	if s, err = m.Read(context.Background(), nil); err != nil || s.DistroError == "" || s.Paths.Daemon != "" {
		t.Errorf("%+v, %v", s, err)
	}
}

func TestEngineOfSomethingElse(t *testing.T) {
	m := &Manager{Kind: "other", control: &otherEngine{host: "tcp://build:2375", up: true}}
	var out bytes.Buffer
	if err := m.Stop(context.Background(), &out); err == nil || !strings.Contains(err.Error(), "tcp://build:2375") {
		t.Errorf("%v", err)
	}
	if err := m.Start(context.Background(), &out); err == nil {
		t.Error("started")
	}
}

func TestNotes(t *testing.T) {
	yes := func() bool { return true }
	c := Connected{ID: "a"}
	for _, x := range []struct {
		m    *Manager
		cli  string
		want []Note
	}{
		{&Manager{Kind: "desktop", desktopRuns: yes}, "a", []Note{}},
		{&Manager{Kind: "wsl", desktopRuns: yes}, "", []Note{{"desktop-too"}}},
		{&Manager{Kind: "wsl"}, "b", []Note{{"cli-elsewhere"}}},
	} {
		if got := x.m.Notes(c, x.cli); !reflect.DeepEqual(got, x.want) {
			t.Errorf("%s: %v, want %v", x.m.Kind, got, x.want)
		}
	}
}
