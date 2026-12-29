package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/ownengine"
	"github.com/chtcngz/rihtim/internal/report"
)

// diagApp is an app whose log and settings are the test's own.
func diagApp(t *testing.T) (a *App, log func() string) {
	t.Helper()
	dir := t.TempDir()
	for _, v := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(v, dir)
	}
	names := anon.With(nil)
	if err := applog.Open(applog.Dir(), report.WindowLog, names); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(applog.Close)
	a = NewApp()
	a.ctx = context.Background()
	a.diag.names = names
	old := reportDir
	reportDir = func() string { return filepath.Join(dir, "out") }
	t.Cleanup(func() { reportDir = old })
	return a, func() string {
		b, _ := os.ReadFile(filepath.Join(applog.Dir(), "rihtim.log"))
		return string(b)
	}
}

func TestTaskIsWrittenWithItsOutput(t *testing.T) {
	a, log := diagApp(t)
	a.learnSnapshot(docker.Snapshot{Containers: []docker.Container{{Name: "kargo-siparis-1", Project: "kargo", Service: "siparis", Image: "acmehub/siparis:1"}}})
	id, err := a.startTask("Pull siparis", "siparis", false, func(_ context.Context, out *eventWriter) error {
		_, _ = out.Write([]byte("Pulling siparis\nunauthorized: kargo-siparis-1\n"))
		return errors.New("docker pull: exit status 1")
	})
	if err != nil {
		t.Fatal(err)
	}
	a.working.Wait()
	got := log()
	for _, s := range []string{"task: begins task=" + id, "ERROR task: failed task=" + id, "err=\"docker pull: exit status 1\"", "    | unauthorized: "} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing in\n%s", s, got)
		}
	}
	if strings.Contains(got, "siparis") || strings.Contains(got, "kargo") {
		t.Errorf("a name is in the log:\n%s", got)
	}
}

// A call that breaks is written with where, and without what it was given.
func TestBrokenCallHasItsPlaceNotItsArguments(t *testing.T) {
	_, log := diagApp(t)
	func() {
		defer func() {
			r := recover()
			wailsLog{}.Error(`process message error: C{"name":"main.App.RegistryLogin","args":["docker.io","ayse","hunter2"],"callbackID":"x-1"} -> ` + r.(error).Error())
		}()
		var none []int
		_ = none[len(os.Args)+3]
	}()
	got := log()
	if strings.Contains(got, "hunter2") || strings.Contains(got, "ayse") {
		t.Errorf("an argument is in the log:\n%s", got)
	}
	for _, s := range []string{"a call broke", "main.App.RegistryLogin", "index out of range", "TestBrokenCallHasItsPlace"} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing in\n%s", s, got)
		}
	}
}

func TestWindowsLinesAndFailedCalls(t *testing.T) {
	a, log := diagApp(t)
	a.WindowLog([]WindowEntry{{Level: "info", Text: "click", Name: "button view:docker"}, {Level: "error", Text: "the page broke", Detail: "TypeError: x\n    at y (app.js:3:4)"}, {Level: "warn", Text: "call failed", Name: "Up", MS: 12}})
	if got := callFailed(errors.New("there is no log")); got != "there is no log" {
		t.Errorf("the window gets %v", got)
	}
	got := log()
	for _, s := range []string{`INFO  window: click what="button view:docker"`, "ERROR window: the page broke", "    |     at y (app.js:3:4)", "WARN  window: call failed what=Up ms=12", "a call failed err=\"there is no log\""} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing in\n%s", s, got)
		}
	}
}

func TestEngineIsWrittenWhenItChanges(t *testing.T) {
	a, log := diagApp(t)
	for range 3 {
		a.trayDocker(docker.Snapshot{Error: "pipe not found"})
	}
	for range 3 {
		a.trayDocker(docker.Snapshot{Info: &docker.Info{Version: "29.1"}})
	}
	if got := log(); strings.Count(got, "Docker cannot be reached") != 1 || strings.Count(got, "Docker is there") != 1 {
		t.Errorf("%s", got)
	}
}

func TestMakeReport(t *testing.T) {
	a, _ := diagApp(t)
	old := ownSystem
	defer func() { ownSystem = old }()
	ownSystem.windows = false
	_, _ = a.startTask("Pull x", "x", false, func(context.Context, *eventWriter) error { return errors.New("no route to 10.9.8.7") })
	_, _ = a.startTask("Start eczane", "eczane", false, func(_ context.Context, out *eventWriter) error {
		_, _ = out.Write([]byte("relation randevu does not exist\n"))
		return errors.New("exit status 1")
	})
	_, _ = a.startTask("Pull klinik", "klinik", false, func(context.Context, *eventWriter) error { return nil })
	a.working.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	a.ctx = ctx
	f, err := a.MakeReport("Yıldızholding'de olmadı", []string{" Yıldızholding ", ""}, false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Path)
	if err != nil || f.KB == 0 {
		t.Fatal(err, f)
	}
	text := string(data)
	if strings.Contains(text, "Yıldız") || strings.Contains(text, "10.9.8.7") {
		t.Error("a word the person gave, or an address, is in the report")
	}
	for _, w := range []string{"eczane", "randevu", "klinik"} { // nobody told of them
		if strings.Contains(text, w) {
			t.Errorf("%q is in the report", w)
		}
	}
	for _, s := range []string{"1 ended without an error", " does not exist", "FAILED: exit status 1", "===== Connected engine =====", "===== Docker =====", "none is open", "FAILED: no route to ip-private-"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q is missing", s)
		}
	}
	if list, _ := os.ReadFile(f.Names); !strings.Contains(string(list), "= Yıldızholding") {
		t.Errorf("the list: %s", list)
	}
	if strings.HasPrefix(f.Names, filepath.Dir(f.Path)) {
		t.Error("the list lies beside the report: it would be shared with it")
	}
	var kept Settings
	raw, _ := os.ReadFile(settingsPath())
	_ = json.Unmarshal(raw, &kept)
	if len(kept.HiddenWords) != 1 || len(a.ReportInfo().Words) != 1 {
		t.Errorf("the words are not kept: %v", kept.HiddenWords)
	}
}

func TestReportOfTheOwnEngine(t *testing.T) {
	old := ownSystem
	defer func() { ownSystem = old }()
	ownSystem.windows, ownSystem.installed = true, func() bool { return true }
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := os.MkdirAll(ownengine.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"setup.json": `{"step":"image"}`,
		"network.json": `{"way":"auto","byWindows":true,"why":"proxy","proxy":"http://vekil.yildizholding.local:8080","vpn":["Yildizholding VPN"],
			"routes":["10.77.0.0/16"],"roots":["CN=Yildizholding Root CA"],"check":{"host":"registry-1.docker.io","code":"certificate",
			"web":{"ok":false,"ms":12,"error":"proxyconnect tcp: dial tcp: lookup vekil.yildizholding.local: no such host","issuer":"CN=Yildizholding Root CA"}}}`,
	} {
		if err := os.WriteFile(filepath.Join(ownengine.Dir(), name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := engineSection().Make(context.Background(), anon.With(nil))
	for _, s := range []string{"status.json", "setup.json", "network.json", "registry-1.docker.io", "no such host", `"certificate"`, "engine-logs.txt"} {
		if !strings.Contains(got, s) {
			t.Errorf("%s is missing: %s", s, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "yildizholding") {
		t.Error("the company is told:", got)
	}
}
