//go:build !windows

package ownengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// drive is Windows' disk and the engine's on it.
type drive struct {
	mu   sync.Mutex
	free int64
	ro   bool
	left []int64 // what the engine was told is free
}

func (d *drive) Room() (int64, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.free, 5 << 30, nil
}
func (d *drive) set(free int64, ro bool) { d.mu.Lock(); defer d.mu.Unlock(); d.free, d.ro = free, ro }
func (d *drive) Leave(free, _ int64, _ bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.left = append(d.left, free)
	return nil
}
func (d *drive) ReadOnly() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.ro }
func (d *drive) Used() int64    { return 3 << 30 }
func (d *drive) told(free int64) func() bool {
	return func() bool { d.mu.Lock(); defer d.mu.Unlock(); return slices.Contains(d.left, free) }
}

func TestHelperTellsOfTheRoom(t *testing.T) {
	d, disk := newDistro(t, good), &drive{free: 50 << 30}
	d.srv.Disk = disk
	h := helperWith(t, d, func(h *Helper) { h.Room, h.RoomEvery = disk.Room, time.Millisecond })
	eventually(t, "it runs", h.is(agent.Running))
	eventually(t, "the engine knows", disk.told(50<<30))
	disk.set(50<<30-1000, false)
	disk.set(agent.KeepFree+100<<20, false)
	eventually(t, "it is full", func() bool { return h.Status().Full })
	eventually(t, "the engine knows that too", disk.told(agent.KeepFree+100<<20))
	if disk.told(50<<30 - 1000)() {
		t.Error("told of every byte")
	}
	disk.set(agent.KeepFree+500<<20, false)
	time.Sleep(20 * time.Millisecond)
	if !h.Status().Full {
		t.Error("it goes to and fro")
	}
	disk.set(10<<30, false)
	eventually(t, "there is room", func() bool { return !h.Status().Full })
	if h.Status().State != agent.Running {
		t.Errorf("%+v", h.Status())
	}
	if got := kinds(h); got != "started full:disk" {
		t.Error(got)
	}
}

// Docker that could not even start for want of room is started once there is some.
func TestHelperStartsOnceThereIsRoom(t *testing.T) {
	d, disk := newDistro(t, `[ -e room ] || { echo it has no words for it; exit 1; }; `+good), &drive{free: 100}
	d.srv.Disk = disk
	h := helperWith(t, d, func(h *Helper) { h.Room, h.RoomEvery = disk.Room, time.Millisecond })
	eventually(t, "it is said why", func() bool {
		st := h.Status()
		return st.State == agent.Failed && st.Problem != nil && st.Problem.Code == DiskFull
	})
	if err := os.WriteFile(filepath.Join(d.dir, "room"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	disk.set(50<<30, false)
	eventually(t, "it runs", h.is(agent.Running))
}

// A disk that became read-only: said while Windows' is full, and put right once there is room.
func TestHelperGivesTheDiskBack(t *testing.T) {
	d, disk := newDistro(t, good), &drive{free: 50 << 30}
	d.srv.Disk = disk
	anew := make(chan bool, 9)
	h := helperWith(t, d, func(h *Helper) {
		h.Room, h.RoomEvery = disk.Room, time.Millisecond
		h.Anew = func(context.Context) error { disk.set(50<<30, false); anew <- true; return nil }
	})
	eventually(t, "it runs", h.is(agent.Running))
	disk.set(0, true)
	eventually(t, "it is said", h.is(agent.Failed))
	if p := h.Status().Problem; p == nil || p.Code != DiskFull {
		t.Errorf("%+v", p)
	}
	time.Sleep(20 * time.Millisecond)
	if len(anew) != 0 {
		t.Error("WSL was ended though the disk is still full")
	}
	disk.set(50<<30, true)
	eventually(t, "it runs again", h.is(agent.Running))
	if len(anew) != 1 || d.ended != 1 {
		t.Error("WSL was ended", len(anew), "times, the distribution", d.ended)
	}
}

func TestHelperDoesNotEndTheWSLOfOthers(t *testing.T) {
	d := newDistro(t, good)
	d.refuse = errors.New("The distribution failed to start. Error code: 6, failure step: 2")
	h := helperWith(t, d, func(h *Helper) { h.Anew = func(context.Context) error { return errors.New("it is in use: Ubuntu") } })
	eventually(t, "it is given up", h.is(agent.Failed))
	if p := h.Status().Problem; p.Code != WSLHeld || !strings.Contains(p.Text, "Ubuntu") {
		t.Errorf("%+v", p)
	}
	if got := kinds(h); got != "failed:wsl-held" {
		t.Error(got)
	}
}

func TestRunning(t *testing.T) {
	if got := running("rihtim-engine\r\nUbuntu-24.04\r\n\r\n"); !slices.Equal(got, []string{"Ubuntu-24.04"}) {
		t.Error(got)
	}
	if got := running("There are no running distributions.\r\n"); got != nil {
		t.Error(got)
	}
}

func TestWentWell(t *testing.T) {
	if !wentWell("OK: 10 MiB\nrihtim-agent: it went well\n") || wentWell("ERROR: unable to select packages") {
		t.Error("the command's own word does not count")
	}
}
