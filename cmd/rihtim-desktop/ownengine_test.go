package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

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
	ownSystem.desktop = func() bool { return docker }
	ownSystem.status = func(context.Context) ownengine.Status { return ownengine.Status{State: "stopped"} }
	ownSystem.install = func(context.Context, func(ownengine.Setup), io.Writer) error { t.Error("it was set up"); return nil }
	ownSystem.remove = func(context.Context) error { t.Error("it was removed"); return nil }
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
	if _, err := a.SetUpOwnEngine(); err == nil {
		t.Error("it is set up beside Docker Desktop")
	}
	*desktop = false
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	if o := a.OwnEngine(); o.Offer {
		t.Error("offered though DOCKER_HOST names an engine")
	}
	if _, err := a.RemoveOwnEngine(); err == nil {
		t.Error("one that is not there is removed")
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
	ownSystem.install = func(_ context.Context, show func(ownengine.Setup), log io.Writer) error {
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
		if _, err := a.SetUpOwnEngine(); err != nil {
			t.Fatal(err)
		}
		<-step
		if o := a.OwnEngine(); !o.Busy || o.Setup == nil || o.Setup.Steps[0].State != "doing" {
			t.Errorf("%+v", o)
		}
		if _, err := a.SetUpOwnEngine(); err == nil {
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
	if len(asked) != 2 || asked[0] != "windows" || asked[1] != "r.example" {
		t.Error(asked)
	}
}
