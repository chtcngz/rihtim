package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/tray"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// The icon in the notification area (Windows' tray, a Linux panel's status area): how the open
// workspace and Docker are, the icon's anchor in their color; Start all, Stop all, the window back.
// While it is there, closing the window hides it: the watcher (a container that died, Docker
// restarting under the stack), auto-prune, the scheduled backups and the crash alerts keep going
// until Quit Rıhtım. Where there is none (macOS, a Linux desktop without a status area) closing the
// window quits, as before.

// trayIcon is the icon; newTray gives nil where there is none.
type trayIcon interface {
	// ready: the icon is in the notification area, so a hidden window can be brought back.
	ready() bool
	show(v tray.View, keep bool)
	quit()
}

// trayFeed is what the tray is made from, as the watcher and the Docker collector last told it.
type trayFeed struct {
	mu         sync.Mutex
	root, name string // the open workspace
	services   []stack.ServiceStatus
	read       bool
	dockerErr  string
	context    string // the Docker context's name, when it is not the local engine
	containers int
	asked      bool // Docker, at least once
}

type trayParts struct {
	icon     atomic.Value // the trayIcon; left unset where there is none
	feed     trayFeed
	quitting atomic.Bool
	hinted   atomic.Bool // the notification about the hidden window was sent in this run
	hidden   atomic.Bool // the window is hidden in the tray
}

func (a *App) startTray() {
	if icon := newTray(a); icon != nil {
		a.tray.icon.Store(icon)
		a.trayRefresh()
	}
}

// notificationIcon is the tray's icon, nil where there is none.
func (a *App) notificationIcon() trayIcon {
	icon, _ := a.tray.icon.Load().(trayIcon)
	return icon
}

// trayReady: the icon is in the notification area; the window's "Keep in tray" can show.
func (a *App) trayReady() {
	if a.ctx != nil {
		emit(a.ctx, "tray:ready")
	}
}

// trayWorkspace: another workspace is open; its services are not read yet.
func (a *App) trayWorkspace(root string) {
	name := workspaceName(root)
	f := &a.tray.feed
	f.mu.Lock()
	if f.root != root {
		f.root, f.name, f.services, f.read = root, name, nil, false
	}
	f.mu.Unlock()
	a.trayRefresh()
}

// trayServices: the workspace's services as the watcher read them.
func (a *App) trayServices(root string, services []stack.ServiceStatus) {
	f := &a.tray.feed
	f.mu.Lock()
	if f.root == root {
		f.services, f.read = services, true
	}
	f.mu.Unlock()
	a.trayRefresh()
}

// trayDocker: the engine as the collector found it.
func (a *App) trayDocker(snap docker.Snapshot) {
	running := 0
	for _, c := range snap.Containers {
		if c.State == "running" {
			running++
		}
	}
	name := ""
	if snap.ContextID != "" && snap.ContextID != docker.ContextLocal {
		name = snap.ContextName
	}
	if strings.Contains(snap.Error, run.AsleepText) { // nothing runs, and that is no fault
		snap.Error = ""
	}
	f := &a.tray.feed
	f.mu.Lock()
	before, first := f.dockerErr, !f.asked
	f.dockerErr, f.context, f.containers, f.asked = snap.Error, name, running, true
	f.mu.Unlock()
	a.learnSnapshot(snap)
	if snap.Error != before || first {
		logEngine(snap)
	}
	a.trayRefresh()
}

func (a *App) trayRefresh() {
	icon := a.notificationIcon()
	if icon == nil {
		return
	}
	busy, starting := a.stackTask()
	f := &a.tray.feed
	f.mu.Lock()
	in := tray.Input{
		DockerError: f.dockerErr, Context: f.context, Containers: f.containers,
		Workspace: f.name, Services: f.services, Read: f.read, Busy: busy, Starting: starting,
	}
	f.mu.Unlock()
	icon.show(tray.Make(in), a.keepInTray())
}

// stackTask is the title of a task of the whole stack that runs: its start, its stop. starting:
// Down would end what is being started rather than be refused.
func (a *App) stackTask() (title string, starting bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.tasks {
		if !t.Running {
			continue
		}
		if t.Service == "*" {
			title = t.Title
			if !a.yields(t) {
				return title, false
			}
		}
		starting = starting || a.yields(t)
	}
	return title, starting
}

func workspaceName(root string) string {
	if root == "" {
		return ""
	}
	for _, e := range workspaces.List() {
		if filepath.Clean(e.Root) == filepath.Clean(root) && e.Name != "" {
			return e.Name
		}
	}
	return filepath.Base(root)
}

// --- the window ----------------------------------------------------------------------------------

// stopSignals: Wails turns SIGTERM and Ctrl+C (a logout, a kill) into a close of the window, which
// the tray would only hide; they arrive here as well, and the close quits.
var stopSignals = make(chan os.Signal, 1)

func init() {
	signal.Notify(stopSignals, os.Interrupt, syscall.SIGTERM)
}

// quitRequested: Quit Rıhtım was chosen, or the process was told to stop.
func (a *App) quitRequested() bool {
	if a.tray.quitting.Load() {
		return true
	}
	select {
	case <-stopSignals:
		a.tray.quitting.Store(true)
		return true
	default:
		return false
	}
}

// beforeClose: with the icon there and "Keep running when the window closes" on, closing the window
// hides it; Quit Rıhtım (the tray's menu) quits, and so does a signal to stop.
func (a *App) beforeClose(ctx context.Context) (prevent bool) {
	if icon := a.notificationIcon(); a.quitRequested() || icon == nil || !icon.ready() || !a.keepInTray() {
		return a.keepOpen()
	}
	a.tray.hidden.Store(true)
	runtime.WindowHide(ctx)
	a.collector.SetIdle(true)
	emit(ctx, "window:hidden")
	go a.trayHint()
	return true
}

// trayHint tells, the first time the window goes, where Rıhtım went.
func (a *App) trayHint() {
	if a.tray.hinted.Swap(true) {
		return
	}
	a.mu.Lock()
	seen := a.settings.TrayHinted
	a.settings.TrayHinted = true
	a.mu.Unlock()
	if seen {
		return
	}
	a.saveSettings()
	a.notify("tray-hint", i18n.T("Rıhtım is still running"),
		i18n.T("It keeps watching the stack from the tray. Click its icon for the window; Quit Rıhtım is in its menu."))
}

// showWindow brings the window back: shown, not minimised, in front.
func (a *App) showWindow() {
	runtime.WindowShow(a.ctx)
	runtime.WindowUnminimise(a.ctx)
	a.tray.hidden.Store(false)
	a.collector.SetIdle(false)
	emit(a.ctx, "window:shown")
}

// windowOutOfSight: the window is hidden in the tray or minimised, so a toast in it is not seen.
func (a *App) windowOutOfSight() bool {
	return a.tray.hidden.Load() || runtime.WindowIsMinimised(a.ctx)
}

func (a *App) keepInTray() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings.KeepInTray
}

// SetKeepInTray turns "Keep running when the window closes" on or off (Configuration, the tray's menu).
func (a *App) SetKeepInTray(on bool) {
	a.mu.Lock()
	a.settings.KeepInTray = on
	a.mu.Unlock()
	a.saveSettings()
	emit(a.ctx, "tray:keep", on)
	a.trayRefresh()
}

// --- the menu's actions ----------------------------------------------------------------------------

// trayStart starts the stack, as Start all does: when ports it publishes are held by other
// containers, the window comes and asks what to do. A gateway that only moves to another port is told.
func (a *App) trayStart() {
	clashes, err := a.CheckStart()
	moved := len(clashes) == 1 && clashes[0].Moves()
	if err == nil && (len(clashes) == 0 || moved) {
		if moved {
			a.notify("tray-start", i18n.F("Port %d is in use", clashes[0].Port), i18n.F("The gateway starts on port %d instead.", clashes[0].Instead))
		}
		if _, err := a.Up(); err != nil {
			a.notify("tray-start", i18n.T("Cannot start the stack"), firstLine(i18n.Error(err.Error())))
		}
		a.trayRefresh()
		return
	}
	a.showWindow()
	emit(a.ctx, "tray:start")
}

func (a *App) trayStop() {
	if _, err := a.Down(); err != nil {
		a.notify("tray-stop", i18n.T("Cannot stop the stack"), firstLine(i18n.Error(err.Error())))
	}
	a.trayRefresh()
}

func (a *App) trayQuit() {
	a.tray.quitting.Store(true)
	quitApp(a.ctx)
}
