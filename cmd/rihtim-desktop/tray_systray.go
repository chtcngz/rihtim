//go:build !darwin

package main

import (
	"bytes"
	"image/png"
	"log"
	goruntime "runtime"
	"sync"
	"sync/atomic"

	"fyne.io/systray"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/tray"
)

// systrayIcon is the icon on Windows and Linux. On macOS the systray library takes the application's
// delegate, which is Wails': there is no icon there (tray_darwin.go).
type systrayIcon struct {
	app   *App
	icons map[tray.Level][]byte
	up    atomic.Bool

	mu     sync.Mutex
	view   tray.View
	keep   bool
	given  bool // a view was given
	shown  bool // the view given is on the menu
	level  tray.Level
	iconOn bool   // an icon was set
	lang   string // the language the menu's fixed items are in

	open, docker, stack, start, stop, keepItem, reportItem, quitItem *systray.MenuItem
}

func newTray(a *App) trayIcon {
	if !hasTrayHost() {
		return nil
	}
	base, err := png.Decode(bytes.NewReader(trayPNG))
	if err != nil {
		return nil
	}
	t := &systrayIcon{app: a, icons: map[tray.Level][]byte{}}
	for _, l := range tray.Levels {
		if goruntime.GOOS == "windows" {
			// The tray loads the size of a large icon at the screen's scaling and shrinks it.
			t.icons[l] = tray.ICO(base, l, 16, 20, 24, 32, 40, 48, 64)
		} else if t.icons[l], err = tray.PNG(base, l, 64); err != nil {
			return nil
		}
	}
	go func() {
		// On Windows the icon's hidden window and its message loop must stay on one thread.
		goruntime.LockOSThread()
		defer func() {
			// Its end at the app's quit must not take the app down with it.
			if r := recover(); r != nil {
				log.Printf("tray: %v", r)
			}
		}()
		systray.Run(t.onReady, nil)
	}()
	return t
}

func (t *systrayIcon) onReady() {
	systray.SetIcon(t.icons[tray.Idle])
	systray.SetTitle("Rıhtım")
	systray.SetTooltip("Rıhtım")
	t.lang = i18n.Lang()
	t.open = systray.AddMenuItem(i18n.T("Open Rıhtım"), i18n.T("Show the window"))
	systray.AddSeparator()
	t.stack = systray.AddMenuItem(i18n.T("No workspace is open"), i18n.T("The open workspace"))
	t.stack.Disable()
	t.start = systray.AddMenuItem(i18n.T("Start all"), i18n.T("Start every service that is on; builds images it lacks"))
	t.stop = systray.AddMenuItem(i18n.T("Stop all"), i18n.T("Stop the stack, keeping its data"))
	t.start.Disable()
	t.stop.Disable()
	systray.AddSeparator()
	t.docker = systray.AddMenuItem("Docker", i18n.T("The Docker engine"))
	t.docker.Disable()
	systray.AddSeparator()
	t.keepItem = systray.AddMenuItemCheckbox(i18n.T("Keep running when the window closes"),
		i18n.T("Closing the window hides it; the stack stays watched, auto-prune and backups go on"), t.app.keepInTray())
	t.reportItem = systray.AddMenuItem(i18n.T("Make a problem report"), i18n.T("The log and the state of Docker in one file, without passwords and names, for whoever looks for the fault"))
	t.quitItem = systray.AddMenuItem(i18n.T("Quit Rıhtım"), i18n.T("Close the window and stop watching"))
	systray.SetOnTapped(func() { go t.app.showWindow() })

	t.up.Store(true)
	t.apply()
	go t.clicks()
	t.app.trayReady()
}

// clicks answers the menu. A click while the last one is answered is lost, so each is answered
// on its own.
func (t *systrayIcon) clicks() {
	for {
		select {
		case <-t.open.ClickedCh:
			go t.app.showWindow()
		case <-t.start.ClickedCh:
			t.press(t.start)
			go t.app.trayStart()
		case <-t.stop.ClickedCh:
			t.press(t.stop)
			go t.app.trayStop()
		case <-t.keepItem.ClickedCh:
			go t.app.SetKeepInTray(!t.keepItem.Checked())
		case <-t.reportItem.ClickedCh:
			go t.app.trayReport()
		case <-t.quitItem.ClickedCh:
			go t.app.trayQuit()
			return
		}
	}
}

// press greys out the item clicked until the next view says otherwise: no second start meanwhile.
func (t *systrayIcon) press(item *systray.MenuItem) {
	t.mu.Lock()
	defer t.mu.Unlock()
	item.Disable()
	t.shown = false
}

func (t *systrayIcon) ready() bool { return t.up.Load() }

func (t *systrayIcon) show(v tray.View, keep bool) {
	t.mu.Lock()
	if t.shown && v == t.view && keep == t.keep {
		t.mu.Unlock()
		return
	}
	t.view, t.keep, t.given, t.shown = v, keep, true, false
	t.mu.Unlock()
	t.apply()
}

// apply puts the last view on the icon and its menu, once the icon is there.
func (t *systrayIcon) apply() {
	if !t.up.Load() {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.shown || !t.given {
		return
	}
	v := t.view
	if !t.iconOn || v.Level != t.level {
		systray.SetIcon(t.icons[v.Level])
		t.iconOn, t.level = true, v.Level
	}
	if l := i18n.Lang(); l != t.lang {
		t.lang = l
		t.retitle()
	}
	systray.SetTooltip(v.Tooltip)
	t.docker.SetTitle(v.Docker)
	t.stack.SetTitle(v.Stack)
	enable(t.start, v.CanStart)
	enable(t.stop, v.CanStop)
	if t.keep {
		t.keepItem.Check()
	} else {
		t.keepItem.Uncheck()
	}
	t.shown = true
}

// retitle writes the menu's fixed items again in the language now in use.
func (t *systrayIcon) retitle() {
	for _, it := range []struct {
		item       *systray.MenuItem
		title, tip string
	}{
		{t.open, "Open Rıhtım", "Show the window"},
		{t.start, "Start all", "Start every service that is on; builds images it lacks"},
		{t.stop, "Stop all", "Stop the stack, keeping its data"},
		{t.keepItem, "Keep running when the window closes", "Closing the window hides it; the stack stays watched, auto-prune and backups go on"},
		{t.reportItem, "Make a problem report", "The log and the state of Docker in one file, without passwords and names, for whoever looks for the fault"},
		{t.quitItem, "Quit Rıhtım", "Close the window and stop watching"},
	} {
		it.item.SetTitle(i18n.T(it.title))
		it.item.SetTooltip(i18n.T(it.tip))
	}
	t.stack.SetTooltip(i18n.T("The open workspace"))
	t.docker.SetTooltip(i18n.T("The Docker engine"))
}

func enable(item *systray.MenuItem, on bool) {
	if on {
		item.Enable()
	} else {
		item.Disable()
	}
}

func (t *systrayIcon) quit() {
	if t.up.Load() {
		systray.Quit()
	}
}
