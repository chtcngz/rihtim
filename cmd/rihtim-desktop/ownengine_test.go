package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/ownengine"
)

// ownComputer is a Windows of the test's, without Docker.
func ownComputer(t *testing.T) *bool {
	t.Helper()
	was := ownSystem
	t.Cleanup(func() { ownSystem = was })
	t.Setenv("DOCKER_HOST", "")
	no := func() bool { return false }
	docker := false
	ownSystem.windows, ownSystem.installed, ownSystem.begun = true, no, no
	ownSystem.desktop, ownSystem.rancher = func() bool { return docker }, no
	ownSystem.status = func(context.Context) ownengine.Status { return ownengine.Status{State: "stopped"} }
	ownSystem.versions = func() ownengine.Versions { return ownengine.Versions{Now: "29.10.2"} }
	ownSystem.launch = func(context.Context, string) error { return nil }
	ownSystem.change = func(context.Context, bool, string, func(ownengine.Setup), io.Writer) error {
		t.Error("it was changed")
		return nil
	}
	ownSystem.look = func() []ownengine.Found { return nil }
	ownSystem.install = func(context.Context, bool, string, func(ownengine.Setup), io.Writer) error {
		t.Error("it was set up")
		return nil
	}
	ownSystem.remove = func(context.Context) error { t.Error("it was removed"); return nil }
	never := func(context.Context, string, func(ownengine.Setup), io.Writer) error {
		t.Error("it was backed up or restored")
		return nil
	}
	ownSystem.backup, ownSystem.restore = never, never
	return &docker
}

// Docker Desktop is worked with, never replaced.
func TestOwnEngineIsNotOfferedBesideDockerDesktop(t *testing.T) {
	desktop := ownComputer(t)
	*desktop = true
	a := NewApp()
	a.ctx = t.Context()
	if o := a.OwnEngine(); o.Offer || o.Installed {
		t.Errorf("%+v", o)
	}
	if _, err := a.SetUpOwnEngine(true); err == nil {
		t.Error("it is set up beside Docker Desktop")
	}
	*desktop = false
	ownSystem.answers = func(context.Context, *docker.Client) bool { return false }
	for _, rancher := range []bool{false, true} {
		ownSystem.rancher = func() bool { return rancher }
		if o := a.OwnEngine(); o.Offer == rancher {
			t.Errorf("Rancher Desktop installed %v, stopped: offered %v", rancher, o.Offer)
		}
	}
	ownSystem.rancher = func() bool { return false }
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	if o := a.OwnEngine(); o.Offer {
		t.Error("offered though DOCKER_HOST names an engine")
	}
	if _, err := a.RemoveOwnEngine(); err == nil {
		t.Error("one that is not there is removed")
	}
}

// What is in the way is told with the offer, in the window's language; nothing is looked for elsewhere.
func TestOwnEngineTellsWhatIsInTheWay(t *testing.T) {
	desktop := ownComputer(t)
	i18n.SetLang("tr")
	defer i18n.SetLang("en")
	ownSystem.answers = func(context.Context, *docker.Client) bool { return false }
	looked := 0
	ownSystem.look = func() []ownengine.Found {
		looked++
		return []ownengine.Found{{Code: ownengine.NoVirtualization, Text: "the processor's virtualization is turned off", Stops: true}}
	}
	a := NewApp()
	a.ctx = t.Context()
	if o := a.OwnEngine(); !o.Offer || len(o.Found) != 1 || !o.Found[0].Stops || o.Found[0].Text != "işlemcinin sanallaştırması kapalı" {
		t.Errorf("%+v", o)
	}
	*desktop = true
	if o := a.OwnEngine(); looked != 1 || o.Found != nil {
		t.Errorf("%d %+v", looked, o)
	}
}

func TestSetUpOwnEngine(t *testing.T) {
	ownComputer(t)
	a := NewApp()
	a.ctx = t.Context()
	i18n.SetLang("tr")
	defer i18n.SetLang("en")
	step := make(chan bool)
	fail := true
	ownSystem.install = func(_ context.Context, anyway bool, _ string, show func(ownengine.Setup), log io.Writer) error {
		if !anyway {
			t.Error("it was not told to go on")
		}
		p := &ownengine.Problem{Code: ownengine.Declined, Text: "Windows' administrator question was answered with No, or closed"}
		s := ownengine.Setup{Steps: []ownengine.Step{{ID: ownengine.StepWSL, State: "doing"}}}
		show(s)
		step <- true
		<-step
		if !fail {
			return nil
		}
		s.Problem = p
		show(s)
		return p
	}
	run := func() OwnEngine {
		t.Helper()
		if _, err := a.SetUpOwnEngine(true); err != nil {
			t.Fatal(err)
		}
		<-step
		if o := a.OwnEngine(); !o.Busy || o.Setup == nil || o.Setup.Steps[0].State != "doing" {
			t.Errorf("%+v", o)
		}
		if _, err := a.SetUpOwnEngine(true); err == nil {
			t.Error("two setups at once")
		}
		step <- true
		for end := time.Now().Add(5 * time.Second); a.OwnEngine().Busy && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		a.working.Wait()
		return a.OwnEngine()
	}
	if o := run(); o.Busy || o.Setup == nil || o.Setup.Problem.Text != "Windows'un yönetici sorusuna Hayır dendi ya da pencere kapatıldı" {
		t.Errorf("%+v %+v", o, o.Setup)
	}
	fail = false
	if o := run(); o.Setup != nil {
		t.Errorf("%+v", o)
	}
}

func TestOwnEngineTellsWhy(t *testing.T) {
	ownComputer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ownSystem.installed = func() bool { return true }
	ownSystem.status = func(context.Context) ownengine.Status {
		return ownengine.Status{State: "failed", Problem: &ownengine.Problem{Code: ownengine.DiskFull, Text: "no space left on device"}}
	}
	removed := make(chan bool, 1)
	ownSystem.remove = func(context.Context) error { removed <- true; return errors.New("busy") }
	(&ownengine.Events{Path: ownengine.Dir() + "/events.jsonl"}).Add("crashed", &ownengine.Problem{Code: ownengine.DiskFull})
	a := NewApp()
	a.ctx = t.Context()
	o := a.OwnEngine()
	if o.Offer || !o.Installed || o.Status.Problem.Code != ownengine.DiskFull || len(o.Events) != 1 {
		t.Error(fmt.Sprintf("%+v", o))
	}
	if _, err := a.RemoveOwnEngine(); err != nil {
		t.Fatal(err)
	}
	<-removed
	a.working.Wait()
}

func TestOwnEngineNetwork(t *testing.T) {
	ownComputer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ownSystem.installed = func() bool { return true }
	state := "stopped"
	ownSystem.status = func(context.Context) ownengine.Status { return ownengine.Status{State: state} }
	ownSystem.network = func(context.Context) (ownengine.NetworkState, error) {
		return ownengine.NetworkState{Way: ownengine.WayAuto, ByWindows: true, Why: "vpn"}, nil
	}
	var asked []string
	ownSystem.way = func(_ context.Context, w string) error { asked = append(asked, w); return nil }
	ownSystem.check = func(_ context.Context, h string) (ownengine.NetworkCheck, error) {
		asked = append(asked, h)
		return ownengine.NetworkCheck{Host: h, Code: ownengine.NetworkOffline}, nil
	}
	a := NewApp()
	a.ctx = t.Context()
	if o := a.OwnEngine(); o.Network != nil {
		t.Error("asked of an engine that is stopped")
	}
	state = "running"
	if o := a.OwnEngine(); o.Network == nil || o.Network.Why != "vpn" {
		t.Errorf("%+v", o.Network)
	}
	if err := a.OwnEngineWay("windows"); err != nil {
		t.Error(err)
	}
	if k, err := a.CheckOwnEngineNetwork("r.example"); err != nil || k.Code != ownengine.NetworkOffline {
		t.Error(k, err)
	}
	ownSystem.nap = func(_ context.Context, n int) error { asked = append(asked, fmt.Sprint(n)); return nil }
	if err := a.OwnEngineNap(60); err != nil || asked[2] != "60" {
		t.Error(asked, err)
	}
	asked = asked[:2]
	if len(asked) != 2 || asked[0] != "windows" || asked[1] != "r.example" {
		t.Error(asked)
	}
}

func TestOwnEngineIsUpdated(t *testing.T) {
	ownComputer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := NewApp()
	a.ctx = t.Context()
	if _, err := a.UpdateOwnEngine(); err == nil {
		t.Error("there is none to update")
	}
	ownSystem.installed = func() bool { return true }
	v := ownengine.Versions{Now: "28.5.2", To: "29.10.2", Major: true}
	ownSystem.versions = func() ownengine.Versions { return v }
	var asked []bool
	ownSystem.change = func(_ context.Context, back bool, _ string, show func(ownengine.Setup), _ io.Writer) error {
		asked = append(asked, back)
		p := &ownengine.Problem{Code: ownengine.Crashed, Text: "Rıhtım's Docker engine is stopped"}
		show(ownengine.Setup{Kind: ownengine.KindUpdate, To: "29.10.2", Problem: p})
		v.Refused = &ownengine.Refusal{Version: "29.10.2", Problem: p}
		return p
	}
	if o := a.OwnEngine(); o.Version != "28.5.2" || o.Versions.To != "29.10.2" {
		t.Errorf("%+v", o)
	}
	i18n.SetLang("tr")
	defer i18n.SetLang("en")
	for _, do := range []func() (string, error){a.UpdateOwnEngine, a.OwnEngineBack} {
		if _, err := do(); err != nil {
			t.Fatal(err)
		}
		a.working.Wait()
	}
	if len(asked) != 2 || asked[0] || !asked[1] {
		t.Error(asked)
	}
	o := a.OwnEngine()
	if o.Busy || o.Setup == nil || o.Setup.Kind != ownengine.KindUpdate || o.Versions.Refused.Problem.Text != "Rıhtım'ın Docker motoru durduruldu" {
		t.Errorf("%+v %+v", o, o.Versions.Refused)
	}

	// Cut short, it is finished as Rıhtım opens; otherwise nothing is changed by itself.
	a.keepOwnEngine(a.ctx)
	a.working.Wait()
	if len(asked) != 2 {
		t.Error("updated without being asked")
	}
	v.Unfinished = true
	a.keepOwnEngine(a.ctx)
	a.working.Wait()
	if len(asked) != 3 || asked[2] {
		t.Error(asked)
	}
}

// A Mac is offered no setup; the window is told whether Docker Desktop is only closed.
func TestMacWithoutDocker(t *testing.T) {
	for _, tc := range []struct {
		desktop bool
		host    string
		want    string
	}{{false, "", "none"}, {true, "", "stopped"}, {false, "tcp://127.0.0.1:1", ""}} {
		desktop := ownComputer(t)
		*desktop = tc.desktop
		ownSystem.windows, ownSystem.mac = false, true
		ownSystem.answers = func(context.Context, *docker.Client) bool { return false }
		t.Setenv("DOCKER_HOST", tc.host)
		a := NewApp()
		a.ctx = t.Context()
		if o := a.OwnEngine(); o.Mac != tc.want || o.Offer {
			t.Errorf("Docker Desktop %v, DOCKER_HOST %q: %q, offered %v", tc.desktop, tc.host, o.Mac, o.Offer)
		}
		t.Setenv("DOCKER_HOST", "")
		ownSystem.answers = func(context.Context, *docker.Client) bool { return true }
		if o := a.OwnEngine(); o.Mac != "" {
			t.Errorf("Docker answers, and it is told %q", o.Mac)
		}
	}
}

// A new Docker is told in the window, and looked for only where the engine can be.
func TestWatchDocker(t *testing.T) {
	ownComputer(t)
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	told := make(chan map[string]string, 9)
	eventsEmit = func(_ context.Context, name string, data ...any) {
		if n, ok := data[0].(map[string]string); ok && name == "notice" {
			told <- n
		}
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), "events", true))
	a := &App{ctx: ctx}
	answers := []string{"", "29.11.0", ""}
	asked := 0
	ownSystem.news = func(context.Context) (string, error) {
		asked++
		if asked > len(answers) {
			cancel()
			return "", errors.New("no answer")
		}
		return answers[asked-1], nil
	}
	a.watchDocker(ctx, 0, time.Millisecond)
	if len(told) != 1 {
		t.Fatalf("told %d times", len(told))
	}
	if n := <-told; n["title"] != "Docker 29.11.0 is out" {
		t.Error(n)
	}
	ownSystem.windows = false
	a.watchDocker(t.Context(), 0, time.Hour) // returns
	if asked != len(answers)+1 {
		t.Error("asked elsewhere than on Windows")
	}
}

func TestWatchRoom(t *testing.T) {
	ownComputer(t)
	old := eventsEmit
	t.Cleanup(func() { eventsEmit = old })
	var told []string
	eventsEmit = func(_ context.Context, name string, data ...any) {
		if n, ok := data[0].(map[string]string); ok && name == "notice" {
			told = append(told, n["title"])
		}
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), "events", true))
	a := &App{ctx: ctx}
	looks := []bool{false, true, true, false, true}
	n := 0
	ownSystem.installed = func() bool { return true }
	ownSystem.status = func(context.Context) ownengine.Status {
		if n++; n >= len(looks) {
			cancel()
		}
		return ownengine.Status{State: "running", Full: looks[min(n, len(looks))-1]}
	}
	a.watchRoom(ctx, time.Millisecond)
	if len(told) != 2 || told[0] != "The disk is almost full" {
		t.Error(told)
	}
	ownSystem.windows = false
	a.watchRoom(t.Context(), time.Hour) // returns
}

// Without internet: the file is asked for, and nothing begins without one.
func TestOwnEngineFromAFile(t *testing.T) {
	ownComputer(t)
	a := NewApp()
	a.ctx = t.Context()
	was, app := openFileDialog, version
	t.Cleanup(func() { openFileDialog, version = was, app })
	chosen := ""
	openFileDialog = func(_ context.Context, o runtime.OpenDialogOptions) (string, error) {
		if !strings.Contains(o.Title, ownengine.PackageName()) || o.Filters[0].Pattern != "*.zip" {
			t.Errorf("%+v", o)
		}
		return chosen, nil
	}
	if id, err := a.SetUpOwnEngineFrom(true); id != "" || err != nil {
		t.Error(id, err)
	}
	got := make(chan string, 1)
	ownSystem.install = func(_ context.Context, anyway bool, from string, _ func(ownengine.Setup), _ io.Writer) error {
		if !anyway {
			t.Error("it was not told to go on")
		}
		got <- from
		return nil
	}
	ownSystem.change = func(_ context.Context, back bool, from string, _ func(ownengine.Setup), _ io.Writer) error {
		got <- fmt.Sprint(back, from)
		return nil
	}
	chosen = `E:\engine.zip`
	if _, err := a.SetUpOwnEngineFrom(true); err != nil || <-got != chosen {
		t.Error("not set up from the file", err)
	}
	a.working.Wait()
	if _, err := a.UpdateOwnEngineFrom(); err == nil {
		t.Error("one that is not there is updated")
	}
	ownSystem.installed = func() bool { return true }
	if _, err := a.UpdateOwnEngineFrom(); err != nil || <-got != "false"+chosen {
		t.Error("not updated from the file", err)
	}
	a.working.Wait()
	version = "v1.2.3"
	if p := a.OwnEngine().Package; p.URL != "https://github.com/chtcngz/rihtim/releases/tag/v1.2.3" || p.Name != ownengine.PackageName() {
		t.Errorf("%+v", p)
	}
	if p := enginePackage("dev"); p.URL != "https://github.com/chtcngz/rihtim/releases" {
		t.Errorf("%+v", p)
	}
}

func TestOwnEngineBackup(t *testing.T) {
	ownComputer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := NewApp()
	a.ctx = t.Context()
	if _, err := a.BackUpOwnEngine(); err == nil {
		t.Error("there is none to back up")
	}
	if _, err := a.RestoreOwnEngine("x"); err == nil {
		t.Error("there is none to restore")
	}
	ownSystem.installed = func() bool { return true }
	path := ""
	save, open := saveFileDialog, openFileDialog
	t.Cleanup(func() { saveFileDialog, openFileDialog = save, open })
	saveFileDialog = func(context.Context, runtime.SaveDialogOptions) (string, error) { return path, nil }
	openFileDialog = func(context.Context, runtime.OpenDialogOptions) (string, error) { return path, nil }
	if id, err := a.BackUpOwnEngine(); id != "" || err != nil {
		t.Error("no file was chosen:", id, err)
	}
	if b, err := a.ChooseOwnEngineBackup(); b.Path != "" || err != nil {
		t.Error("no file was chosen:", b, err)
	}
	path = filepath.Join(t.TempDir(), "docker.tar.zst")
	ownSystem.backup = func(_ context.Context, to string, show func(ownengine.Setup), _ io.Writer) error {
		show(ownengine.Setup{Kind: ownengine.KindBackup, To: to})
		return os.WriteFile(to, []byte("all"), 0o600)
	}
	if _, err := a.BackUpOwnEngine(); err != nil {
		t.Fatal(err)
	}
	a.working.Wait()
	if o := a.OwnEngine(); o.Setup != nil || o.Busy {
		t.Errorf("%+v", o.Setup)
	}
	ownSystem.read = func(string) (ownengine.Backup, error) {
		return ownengine.Backup{Docker: "29.10.2", Containers: 2, Config: "with a proxy's password"}, nil
	}
	if b, err := a.ChooseOwnEngineBackup(); err != nil || b.Path != path || b.Size != 3 || b.Containers != 2 || b.Config != "" {
		t.Errorf("%+v %v", b, err)
	}
	ownSystem.restore = func(_ context.Context, from string, show func(ownengine.Setup), _ io.Writer) error {
		show(ownengine.Setup{Kind: ownengine.KindRestore, To: from, Notes: []string{"the container web ran before and does not start: no"}})
		return nil
	}
	i18n.SetLang("tr")
	defer i18n.SetLang("en")
	if _, err := a.RestoreOwnEngine(path); err != nil {
		t.Fatal(err)
	}
	a.working.Wait()
	if s := a.OwnEngine().Setup; s == nil || len(s.Notes) != 1 || s.Notes[0] != "web konteyneri önceden çalışıyordu, şimdi başlamıyor: no" {
		t.Errorf("what did not start is not told: %+v", s)
	}
	a.OwnEngineNotesRead()
	if a.OwnEngine().Setup != nil {
		t.Error("it was read")
	}
}

// One that was cut short is finished under its own name.
func TestOwnEngineFinishesAJob(t *testing.T) {
	ownComputer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ownSystem.installed = func() bool { return true }
	ownSystem.versions = func() ownengine.Versions {
		return ownengine.Versions{Now: "29.10.2", Unfinished: true, Job: ownengine.KindBackup}
	}
	done := 0
	ownSystem.change = func(context.Context, bool, string, func(ownengine.Setup), io.Writer) error { done++; return nil }
	a := NewApp()
	a.ctx = t.Context()
	a.keepOwnEngine(t.Context())
	a.working.Wait()
	if list := a.Tasks(); done != 1 || len(list) == 0 || list[0].Title != resumeTask {
		t.Errorf("%d %+v", done, list)
	}
}

func TestOwnEngineDisk(t *testing.T) {
	ownComputer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ownSystem.drives = func() ([]ownengine.Drive, error) {
		return []ownengine.Drive{{Root: `C:\`, Here: true}, {Root: `D:\`, Free: 9}}, nil
	}
	var asked []string
	ownSystem.resize = func(_ context.Context, to string, _ func(ownengine.Setup), _ io.Writer) error {
		asked = append(asked, "to "+to)
		return nil
	}
	a := NewApp()
	a.ctx = t.Context()
	if _, err := a.CompactOwnEngine(); err == nil {
		t.Error("there is none")
	}
	ownSystem.installed = func() bool { return true }
	ownSystem.status = func(context.Context) ownengine.Status { return ownengine.Status{State: "stopped", Used: 3} }
	ownSystem.disk = func(used int64) (ownengine.DiskState, error) {
		return ownengine.DiskState{Folder: `C:\x`, File: 7, Used: used}, nil
	}
	if o := a.OwnEngine(); o.Disk == nil || o.Disk.File != 7 || o.Disk.Used != 3 {
		t.Errorf("%+v", o.Disk)
	}
	for _, root := range []string{`C:\`, `X:\`, `D:\..`, ""} {
		if _, err := a.MoveOwnEngine(root); err == nil {
			t.Error("moved to", root)
		}
	}
	if _, err := a.CompactOwnEngine(); err != nil {
		t.Error(err)
	}
	a.working.Wait()
	if _, err := a.MoveOwnEngine(`D:\`); err != nil {
		t.Error(err)
	}
	a.working.Wait()
	if len(asked) != 2 || asked[0] != "to " || asked[1] != `to D:\` {
		t.Error(asked)
	}
}
