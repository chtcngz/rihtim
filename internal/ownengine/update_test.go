package ownengine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// engineFake is a distribution with several Dockers in it. What it knows of its containers is on its
// disk, a file, so that a copy of that brings it back.
type engineFake struct {
	b       *bench
	first   string // the one without a folder of its own
	folders map[string]bool
	link    string
	running string
	bad     map[string]error // versions that do not come up
	spoils  string           // a version that writes the disk over
	stuck   map[string]bool  // containers that do not start on DockerVersion
	up      []string
	config  error // what a new dockerd says of daemon.json
	scripts []string
	full    error // the copy cannot be made
	torn    error // or not be put back
	// Of a restore: daemon.json, and what is beside the data and it.
	conf, fresh, freshConf, before, beforeConf string
	swapped                                    bool
}

func (e *engineFake) disk() string { return filepath.Join(e.b.disk(), "ext4.vhdx") }

func (e *engineFake) read(out io.Writer, script string) error {
	if e.running != "" || script != pack(dockerData) {
		return errors.New("not now: " + script)
	}
	if e.full != nil {
		_, _ = io.WriteString(out, "the co")
		return e.full
	}
	data, err := os.ReadFile(e.disk())
	_, wrote := out.Write(data)
	return errors.Join(err, wrote)
}

func (e *engineFake) start() {
	v := e.link
	if v == "" {
		v = e.first
	}
	if e.running == v {
		return
	}
	e.running = v
	if v == e.spoils {
		_ = os.WriteFile(e.disk(), []byte("spoiled"), 0o600)
	}
	if e.bad[v] == nil {
		e.b.events().Add("started", nil)
	}
}
func (e *engineFake) stop() { e.running, e.up = "", nil }
func (e *engineFake) status() Status {
	switch {
	case e.running == "":
		return Status{State: agent.Stopped}
	case e.bad[e.running] != nil:
		return Status{State: agent.Failed, Problem: diagnose(e.bad[e.running].Error(), nil)}
	}
	return Status{State: agent.Running}
}

var folder = regexp.MustCompile(`docker-([\d.]+)`)

func (e *engineFake) sh(in io.Reader, script string) (string, error) {
	e.scripts = append(e.scripts, script)
	v := ""
	if m := folder.FindStringSubmatch(script); m != nil {
		v = strings.TrimSuffix(m[1], ".")
	}
	switch {
	case script == swapDone:
		e.fresh, e.freshConf, e.before, e.beforeConf, e.swapped = "", "", "", "", false
	case script == swapIn:
		if e.running != "" {
			return "", errors.New("it runs")
		}
		data, _ := os.ReadFile(e.disk())
		e.before, e.beforeConf, e.conf, e.swapped = string(data), e.conf, e.freshConf, true
		return "", os.WriteFile(e.disk(), []byte(e.fresh), 0o600)
	case script == swapBack:
		if e.swapped {
			e.conf = e.beforeConf
			_ = os.WriteFile(e.disk(), []byte(e.before), 0o600)
		}
		e.fresh, e.before, e.swapped = "", "", false
	case strings.Contains(script, "cat >/etc/docker"):
		data, err := io.ReadAll(in)
		e.freshConf = string(data)
		return "", err
	case strings.HasSuffix(script, "cat /etc/docker/daemon.json"):
		return e.conf, nil
	case strings.HasPrefix(script, unpack(dockerNew)):
		if e.torn != nil {
			return "", e.torn
		}
		data, err := io.ReadAll(in)
		e.fresh = string(data)
		return unpacked, errors.Join(err, errors.New("exit status 1")) // as wsl.exe may, though it went well
	case script == unpack(dockerData):
		if e.torn != nil {
			_ = os.WriteFile(e.disk(), []byte("half"), 0o600)
			return "", e.torn
		}
		data, err := io.ReadAll(in)
		return "", errors.Join(err, os.WriteFile(e.disk(), data, 0o600))
	case strings.HasPrefix(script, "du "):
		return "3\t/var/lib/docker\n", nil
	case strings.Contains(script, "tar -xzf"):
		e.folders[v] = true
		return "Docker version " + v + ", build x\n", nil
	case strings.Contains(script, "--validate"):
		if e.config != nil {
			return e.config.Error(), errors.New("exit status 1")
		}
	case strings.Contains(script, "readlink"):
		if e.link == v || e.link == "" && !e.folders[v] {
			return "yes\n", nil
		}
		return "no\n", nil
	case strings.Contains(script, "ln -sfn"):
		if e.link = ""; e.folders[v] {
			e.link = v
		}
	case strings.HasPrefix(script, "for d in"):
		for d := range e.folders {
			if !strings.Contains(script, "docker-"+d) {
				delete(e.folders, d)
			}
		}
	}
	return "", nil
}

func newUpdate(t *testing.T, first, to string) (*bench, *engineFake) {
	b := newBench(t)
	was, pause := DockerVersion, retryStart
	DockerVersion, retryStart = to, 0
	t.Cleanup(func() { DockerVersion, retryStart = was, pause })
	e := &engineFake{b: b, first: first, folders: map[string]bool{}, bad: map[string]error{}, stuck: map[string]bool{}}
	b.pc.engine = e
	if err := os.MkdirAll(b.disk(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.disk(), []byte("the containers"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = b.mark(func(m *marker) { m.Done, m.Docker = time.Now(), first })
	e.start()
	e.up = []string{"web", "db"}
	docker := b.Docker
	b.Docker = func(ctx context.Context, in io.Reader, args ...string) (string, error) {
		if s := e.status(); s.State != agent.Running {
			return "", errors.New("Rıhtım's Docker engine is stopped")
		}
		switch args[0] {
		case "version":
			return e.running + "\n", nil
		case "ps":
			return strings.Join(e.up, "\n"), nil
		case "start":
			if e.stuck[args[1]] && e.running == DockerVersion {
				return "", errors.New("mounts denied")
			}
			e.up = append(e.up, args[1])
			return "", nil
		case "inspect":
			if args[len(args)-1] == "gone" {
				return "", errors.New("Error: No such object: gone")
			}
			if args[2] == "{{.Name}}" {
				return "/" + args[3] + "\n", nil
			}
		}
		return docker(ctx, in, args...)
	}
	return b, e
}

// as checks what is left of a change: which Docker runs, that its containers do and that nothing lies about.
func (b *bench) as(t *testing.T, e *engineFake, version string) marker {
	t.Helper()
	if e.running != version || !slices.Equal(e.up, []string{"web", "db"}) {
		t.Errorf("%q runs with %v, want %s", e.running, e.up, version)
	}
	m := readMarker(b.marker())
	if m.version() != version || m.Change != nil {
		t.Errorf("%+v", m)
	}
	list, _ := os.ReadDir(b.disk())
	copies, _ := os.ReadDir(filepath.Dir(b.kept()))
	if len(list) != 1 || len(copies) != 0 {
		t.Error("left on the disk:", list, copies)
	}
	if _, err := os.Stat(b.cache()); err == nil {
		t.Error("the downloads were left")
	}
	return m
}

func TestUpdate(t *testing.T) {
	b, e := newUpdate(t, "29.10.2", "29.11.0")
	_ = b.mark(func(m *marker) { m.Docker = "" }) // set up by the first release that had an engine
	if v := versionsIn(b.Dir); v != (Versions{Now: "29.10.2", To: "29.11.0"}) {
		t.Errorf("%+v", v)
	}
	if err := b.Update(t.Context()); err != nil {
		t.Fatal(err, b.log.String())
	}
	if got := b.states(); got != "computer:done download:done place:done switch:done try:done again:done" {
		t.Error(got)
	}
	b.as(t, e, "29.11.0")
	if v := versionsIn(b.Dir); v != (Versions{Now: "29.11.0", Back: "29.10.2"}) {
		t.Errorf("%+v", v)
	}
	if data, _ := os.ReadFile(filepath.Join(b.bin(), "docker.exe")); string(data) != "cli" {
		t.Errorf("the docker command: %q", data)
	}
	if err := b.Update(t.Context()); err == nil {
		t.Error("updated to the same")
	}

	// And the way back, as the person asks for it.
	if err := b.Back(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.as(t, e, "29.10.2")
	if v := versionsIn(b.Dir); v.To != "29.11.0" || v.Back != "" || v.Refused == nil || v.Refused.Problem != nil {
		t.Errorf("%+v", v)
	}
	if err := b.Back(t.Context()); err == nil {
		t.Error("nowhere to go back to")
	}
}

// Whatever is wrong with the new one, the one before is back with its containers, and why is kept.
func TestUpdateGoesBack(t *testing.T) {
	for name, c := range map[string]struct {
		break_ func(*bench, *engineFake)
		why    string
	}{
		"it does not start":            {func(_ *bench, e *engineFake) { e.bad["29.11.0"] = errors.New("no such device") }, "no such device"},
		"a container does not":         {func(_ *bench, e *engineFake) { e.stuck["db"] = true }, "the container db ran before and does not start: mounts denied"},
		"an agent that knows no other": {func(*bench, *engineFake) {}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b, e := newUpdate(t, "29.10.2", "29.11.0")
			c.break_(b, e)
			if c.why == "" {
				docker := b.Docker
				b.Docker = func(ctx context.Context, in io.Reader, args ...string) (string, error) {
					if args[0] == "version" {
						return "29.10.2\n", nil
					}
					return docker(ctx, in, args...)
				}
				c.why = "Docker 29.10.2 runs instead of 29.11.0"
			}
			err := b.Update(t.Context())
			if err == nil || !strings.Contains(err.Error(), c.why) {
				t.Fatal(err)
			}
			if !strings.HasSuffix(b.states(), "back:done") {
				t.Error(b.states())
			}
			m := b.as(t, e, "29.10.2")
			if m.Refused == nil || m.Refused.Version != "29.11.0" || !strings.Contains(m.Refused.Problem.Text, c.why) || m.Before != "" {
				t.Errorf("%+v", m.Refused)
			}
			if ev := b.events().Last(1)[0]; ev.Kind != "back" {
				t.Errorf("%+v", ev)
			}
		})
	}
}

// A new major version may change its data: the copy of the disk is what is gone back to.
func TestUpdateToAMajorVersion(t *testing.T) {
	b, e := newUpdate(t, "28.5.2", "29.10.2")
	e.spoils, e.bad["29.10.2"] = "29.10.2", errors.New("cannot read its data")
	if v := versionsIn(b.Dir); !v.Major {
		t.Errorf("%+v", v)
	}
	if err := b.Update(t.Context()); err == nil {
		t.Fatal("it does not start")
	}
	b.as(t, e, "28.5.2")
	if data, _ := os.ReadFile(e.disk()); string(data) != "the containers" {
		t.Errorf("%q", data)
	}
	delete(e.bad, "29.10.2")
	e.spoils = ""
	if err := b.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.states(); !strings.Contains(got, "place:done keep:done switch:done") {
		t.Error(got)
	}
	if m := b.as(t, e, "29.10.2"); m.Before != "" || m.Refused != nil {
		t.Errorf("%+v", m)
	}
}

// A copy that was left there by a major update long ago is not what a later one goes back to.
func TestUpdateLeavesAnOldCopy(t *testing.T) {
	b, e := newUpdate(t, "29.10.2", "29.11.0")
	e.bad["29.11.0"] = errors.New("broken")
	os.MkdirAll(filepath.Dir(b.kept()), 0o755)
	os.WriteFile(b.kept(), []byte("last year"), 0o600)
	if err := b.Update(t.Context()); err == nil {
		t.Fatal("it does not start")
	}
	now, _ := os.ReadFile(e.disk())
	old, _ := os.ReadFile(b.kept())
	if string(now) != "the containers" || string(old) != "last year" || e.running != "29.10.2" {
		t.Errorf("%q %q %s", now, old, e.running)
	}
}

// What is wrong is found while the old engine still runs.
func TestUpdateIsLookedAtFirst(t *testing.T) {
	for name, do := range map[string]func(*bench, *engineFake){
		"config": func(_ *bench, e *engineFake) {
			e.config = errors.New("unable to configure the Docker daemon with file x")
		},
		"disk":    func(b *bench, _ *engineFake) { b.pc.free = 1 << 30 },
		"network": func(b *bench, _ *engineFake) { delete(b.served, engineFile.Name) },
		"crash":   func(_ *bench, e *engineFake) { e.running = "" },
	} {
		b, e := newUpdate(t, "29.10.2", "29.11.0")
		do(b, e)
		problem(t, b.Update(t.Context()), name)
		if name != "crash" && (e.running != "29.10.2" || len(e.up) != 2 || e.link != "") {
			t.Errorf("%s: %+v", name, e)
		}
		if m := readMarker(b.marker()); m.Change != nil || m.Refused != nil {
			t.Errorf("%s: %+v", name, m)
		}
	}
}

func TestUpdateIsCancelledDuringTheCopy(t *testing.T) {
	b, e := newUpdate(t, "28.5.2", "29.10.2")
	ctx, cancel := context.WithCancel(t.Context())
	show := b.Show
	b.Show = func(s Setup) {
		show(s)
		if l := s.Steps[len(s.Steps)-1]; l.ID == StepKeep && l.State == "doing" {
			cancel()
		}
	}
	if err := b.Update(ctx); err == nil {
		t.Fatal("not cancelled")
	}
	if e.running != "28.5.2" || !slices.Equal(e.up, []string{"web", "db"}) || versionsIn(b.Dir).Unfinished {
		t.Errorf("%+v", e)
	}
}

// Where the copy cannot be made nothing is changed.
func TestUpdateWithoutACopy(t *testing.T) {
	b, e := newUpdate(t, "28.5.2", "29.10.2")
	e.full = errors.New("There is not enough space on the disk.")
	problem(t, b.Update(t.Context()), DiskFull)
	m := b.version28(t, e)
	if m.Refused != nil {
		t.Errorf("%+v", m)
	}
	e.full = nil
	if err := b.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, s := range b.setup.Steps {
		if s.ID == StepKeep && (s.Total != 3<<10 || s.Done != int64(len("the containers")) || s.State != "done") {
			t.Errorf("%+v", s)
		}
	}
}

func (b *bench) version28(t *testing.T, e *engineFake) marker {
	t.Helper()
	if copies, _ := os.ReadDir(filepath.Dir(b.kept())); len(copies) != 0 {
		t.Error("left:", copies)
	}
	if e.running != "28.5.2" || !slices.Equal(e.up, []string{"web", "db"}) || versionsIn(b.Dir).Unfinished {
		t.Errorf("%+v", e)
	}
	return readMarker(b.marker())
}

// Rıhtım was closed, or the computer went off, at each point an update can be at.
func TestResume(t *testing.T) {
	change := func(b *bench, switched time.Time) {
		_ = b.mark(func(m *marker) {
			m.Change = &Change{From: "28.5.2", To: "29.10.2", Switched: switched, Copied: !switched.IsZero(), Containers: []string{"web", "db", "gone"}}
		})
	}
	begin := func(t *testing.T) (*bench, *engineFake) {
		b, e := newUpdate(t, "28.5.2", "29.10.2")
		e.stop()
		e.folders["29.10.2"] = true
		os.MkdirAll(filepath.Dir(b.kept()), 0o755)
		return b, e
	}
	noGone := func(b *bench) {
		docker := b.Docker
		b.Docker = func(ctx context.Context, in io.Reader, args ...string) (string, error) {
			if args[0] == "start" && args[1] == "gone" {
				return "", errors.New("Error response from daemon: No such container: gone")
			}
			return docker(ctx, in, args...)
		}
	}
	t.Run("during the copy", func(t *testing.T) {
		b, e := begin(t)
		noGone(b)
		change(b, time.Time{})
		os.WriteFile(b.part(), []byte("the con"), 0o600)
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.as(t, e, "28.5.2")
	})
	t.Run("after it was turned over", func(t *testing.T) {
		b, e := begin(t)
		noGone(b)
		change(b, time.Now())
		e.link = "29.10.2"
		os.WriteFile(b.kept(), []byte("the containers"), 0o600)
		if err := b.Update(t.Context()); err != nil { // asked for once more: the same
			t.Fatal(err)
		}
		b.as(t, e, "29.10.2")
	})
	t.Run("noted, and not turned over yet", func(t *testing.T) {
		b, e := begin(t)
		noGone(b)
		change(b, time.Now().Add(-time.Minute))
		os.WriteFile(b.kept(), []byte("the containers"), 0o600)
		e.start() // the one before, when the computer came on
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.as(t, e, "28.5.2")
		if _, err := os.Stat(b.kept()); err == nil {
			t.Error("the copy was left")
		}
	})
	t.Run("while the copy was put back", func(t *testing.T) {
		b, e := newUpdate(t, "28.5.2", "29.10.2")
		e.spoils, e.bad["29.10.2"], e.torn = "29.10.2", errors.New("cannot read its data"), errors.New("the power went")
		if err := b.Update(t.Context()); err == nil || !versionsIn(b.Dir).Unfinished {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(b.kept()); string(data) != "the containers" {
			t.Fatalf("the copy is gone: %q", data)
		}
		e.torn = nil
		// Not even an engine that runs now takes the place of the copy.
		delete(e.bad, "29.10.2")
		e.stop()
		if err := b.Resume(t.Context()); err == nil {
			t.Fatal("it went back")
		}
		b.as(t, e, "28.5.2")
		if data, _ := os.ReadFile(e.disk()); string(data) != "the containers" {
			t.Errorf("%q", data)
		}
	})
	t.Run("used since, and broken now", func(t *testing.T) {
		b, e := begin(t)
		change(b, time.Now().Add(-time.Hour))
		e.link = "29.10.2"
		os.WriteFile(b.kept(), []byte("the containers"), 0o600)
		os.WriteFile(e.disk(), []byte("with an hour's work"), 0o600)
		e.start()
		e.stop()
		e.bad["29.10.2"] = errors.New("broken")
		err := b.Resume(t.Context())
		if err == nil || !strings.Contains(err.Error(), b.kept()) {
			t.Error(err)
		}
		if data, _ := os.ReadFile(e.disk()); string(data) != "with an hour's work" {
			t.Errorf("what was done since is gone: %q", data)
		}
		if _, err := os.Stat(b.kept()); err != nil || versionsIn(b.Dir).Unfinished {
			t.Error(err)
		}
	})
}

// Plugins of the person's own are left; those Rıhtım put there are replaced.
func TestUpdateOfThePlugins(t *testing.T) {
	b, _ := newUpdate(t, "29.10.2", "29.11.0")
	os.MkdirAll(b.Plugins, 0o755)
	compose, buildx := filepath.Join(b.Plugins, "docker-compose.exe"), filepath.Join(b.Plugins, "docker-buildx.exe")
	os.WriteFile(compose, []byte("ours before"), 0o755)
	os.WriteFile(buildx, []byte("mine"), 0o755)
	sum, _ := sumOf(compose)
	earlier["docker-compose.exe"] = []string{sum}
	defer delete(earlier, "docker-compose.exe")
	if err := b.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, _ := os.ReadFile(compose)
	x, _ := os.ReadFile(buildx)
	if string(c) != "compose" || string(x) != "mine" {
		t.Errorf("%s %s", c, x)
	}
}

// A disk that is full does not even take down how far an update is: then nothing is begun, and nothing
// is wiped that could not be gone on with.
func TestUpdateThatCannotBeWrittenDown(t *testing.T) {
	was := replaceFile
	t.Cleanup(func() { replaceFile = was })
	full := errors.New("write setup.json: There is not enough space on the disk.")
	for _, c := range []struct {
		what    string
		to      string
		refuses func(m string) bool
		bad     bool
	}{
		{"at the start", "29.11.0", func(m string) bool { return strings.Contains(m, `"change"`) }, false},
		{"after the copy", "30.0.0", func(m string) bool { return strings.Contains(m, `"copied"`) }, false},
		{"when it is turned over", "29.11.0", func(m string) bool { return strings.Contains(m, `"switched"`) }, false},
	} {
		t.Run(c.what, func(t *testing.T) {
			b, e := newUpdate(t, "29.10.2", c.to)
			replaceFile = func(path string, data []byte, perm os.FileMode) error {
				if c.refuses(string(data)) {
					return full
				}
				return was(path, data, perm)
			}
			err := b.Update(t.Context())
			if err == nil || problemOf(err).Code != DiskFull {
				t.Errorf("%v", err)
			}
			if e.running != "29.10.2" || !slices.Contains(e.up, "web") {
				t.Errorf("%q runs with %v", e.running, e.up)
			}
			if m := readMarker(b.marker()); m.version() != "29.10.2" || m.Change != nil {
				t.Errorf("%+v", m)
			}
			if data, _ := os.ReadFile(e.disk()); string(data) != "the containers" {
				t.Errorf("the data: %q", data)
			}
		})
	}
	t.Run("before the copy is put back", func(t *testing.T) {
		b, e := newUpdate(t, "29.10.2", "30.0.0")
		e.bad["30.0.0"], e.spoils = errors.New("made to fail"), "30.0.0"
		replaceFile = func(path string, data []byte, perm os.FileMode) error {
			if strings.Contains(string(data), `"restoring"`) {
				return full
			}
			return was(path, data, perm)
		}
		if err := b.Update(t.Context()); err == nil {
			t.Error("it worked")
		}
		if slices.Contains(e.scripts, unpack(dockerData)) {
			t.Error("the data was wiped, and nobody would know it")
		}
		if data, _ := os.ReadFile(b.kept()); string(data) != "the containers" {
			t.Errorf("the copy: %q", data)
		}
		replaceFile = was // there is room again, and Rıhtım is opened
		if err := b.Resume(t.Context()); err == nil {
			t.Error("the update is not told to have failed")
		}
		if data, _ := os.ReadFile(e.disk()); string(data) != "the containers" {
			t.Errorf("the data: %q", data)
		}
		b.as(t, e, "29.10.2")
	})
}
