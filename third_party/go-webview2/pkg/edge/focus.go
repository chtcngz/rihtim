//go:build windows

package edge

import (
	"github.com/wailsapp/go-webview2/internal/w32"
	"golang.org/x/sys/windows"
)

const (
	focusRetryMs    = 100
	focusRetriesMax = 30
)

// The windows whose focus is tried again, by their timer. Of the window's thread alone, as the
// timer's calls are.
var focusTimers = map[uintptr]*Chromium{}

// One for all: Windows callbacks are never freed.
var focusTimerProc = windows.NewCallback(func(_, _, timer, _ uintptr) uintptr {
	if e := focusTimers[timer]; e != nil {
		e.focusAgain()
	}
	return 0
})

// focusLater tries the focus again shortly, on the window's own thread.
func (e *Chromium) focusLater() {
	e.focusTries = 0
	if e.focusTimer != 0 {
		return
	}
	e.focusTimer, _, _ = w32.User32SetTimer.Call(0, 0, focusRetryMs, focusTimerProc)
	if e.focusTimer != 0 {
		focusTimers[e.focusTimer] = e
	}
}

// focusAgain is one more try. It ends when the page has the focus, when the window no longer has it
// (it went to another one, which keeps it), or after a few seconds: a window that is enabled or
// restored later gets the focus anew.
func (e *Chromium) focusAgain() {
	e.focusTries++
	focused, _, _ := w32.User32GetFocus.Call()
	if focused == e.hwnd && e.focusTries < focusRetriesMax && !e.shuttingDown &&
		e.controller.MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC) != nil {
		return
	}
	w32.User32KillTimer.Call(0, e.focusTimer)
	delete(focusTimers, e.focusTimer)
	e.focusTimer = 0
}
