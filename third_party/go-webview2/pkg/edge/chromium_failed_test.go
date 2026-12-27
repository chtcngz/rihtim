//go:build windows

package edge

import (
	"bytes"
	"io"
	"log"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/internal/w32"
	"golang.org/x/sys/windows"
)

const eInvalidArg = 0x80070057 // "The parameter is incorrect."

// refusing is an open window whose WebView2 refuses every call.
func refusing() *Chromium {
	e := NewChromium()
	two := NewComProc(func(this, a uintptr) uintptr { return eInvalidArg })
	e.controller = &ICoreWebView2Controller{vtbl: &_ICoreWebView2ControllerVtbl{
		MoveFocus:     two,
		PutBounds:     two,
		PutZoomFactor: two,
	}}
	e.webview = &ICoreWebView2{vtbl: &iCoreWebView2Vtbl{
		ExecuteScript:      NewComProc(func(this, script, done uintptr) uintptr { return eInvalidArg }),
		OpenDevToolsWindow: NewComProc(func(this uintptr) uintptr { return eInvalidArg }),
	}}
	return e
}

// The window gets the focus back while a file dialog of the page closes, and WebView2 refuses it:
// the program ended there. (With go-webview2's own code this test does not fail, its process exits.)
func TestARefusedCallDoesNotEndTheProgram(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)

	calls := map[string]func(*Chromium){
		"Focus":              func(e *Chromium) { e.Focus() },
		"SetSize":            func(e *Chromium) { e.SetSize(w32.Rect{Right: 100, Bottom: 100}) },
		"PutZoomFactor":      func(e *Chromium) { e.PutZoomFactor(1) },
		"Eval":               func(e *Chromium) { e.Eval("1") },
		"OpenDevToolsWindow": func(e *Chromium) { e.OpenDevToolsWindow() },
		"Resize":             func(e *Chromium) { e.hwnd = 1; e.Resize() }, // no such window
	}
	for name, call := range calls {
		out.Reset()
		e := refusing()
		call(e)
		if e.focusTimer != 0 {
			e.focusTries = focusRetriesMax
			e.focusAgain() // the last try: the timer is gone
		}
		if !strings.Contains(out.String(), "[WebView2] "+name+": ") {
			t.Errorf("%s: logged %q", name, out.String())
		}
	}
}

func TestFocusBeforeTheWebView(t *testing.T) {
	NewChromium().Focus()
}

func TestHresult(t *testing.T) {
	if got := hresult(syscall.Errno(eInvalidArg)); got != eInvalidArg {
		t.Errorf("got %08x", got)
	}
	if got := hresult(os.ErrNotExist); got != 0 {
		t.Errorf("got %08x", got)
	}
}

// A refused focus is given to the page as soon as WebView2 takes it, and not asked for after that.
func TestARefusedFocusIsTriedAgain(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	calls := 0
	e := refusing()
	e.hwnd, _, _ = w32.User32GetFocus.Call() // none here: the same as "the window has it"
	e.controller.vtbl.MoveFocus = NewComProc(func(this, reason uintptr) uintptr {
		if calls++; calls < 4 {
			return eInvalidArg
		}
		return 0
	})
	e.Focus()
	pump(600 * time.Millisecond)
	if calls != 4 || e.focusTimer != 0 || len(focusTimers) != 0 {
		t.Errorf("%d calls, want 4; timer %d", calls, e.focusTimer)
	}

	// Another window has the focus by then: it is left there.
	calls = 0
	e.hwnd = 1
	e.Focus()
	pump(400 * time.Millisecond)
	if calls != 1 || e.focusTimer != 0 {
		t.Errorf("%d calls, want 1; timer %d", calls, e.focusTimer)
	}
}

// pump runs the thread's message loop, as the window does.
func pump(d time.Duration) {
	peek := windows.NewLazySystemDLL("user32.dll").NewProc("PeekMessageW")
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var msg w32.Msg
		for {
			if got, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); got == 0 {
				break
			}
			w32.User32DispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

// The page is loaded again when its process ends, and not without end when it ends each time.
func TestThePageComesBackWhenItsProcessEnds(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	reloads, told := 0, 0
	kind := COREWEBVIEW2_PROCESS_FAILED_KIND(COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED)
	args := &ICoreWebView2ProcessFailedEventArgs{vtbl: &_ICoreWebView2ProcessFailedEventArgsVtbl{
		GetProcessFailedKind: NewComProc(func(this uintptr, out *COREWEBVIEW2_PROCESS_FAILED_KIND) uintptr { *out = kind; return 0 }),
	}}
	e := refusing()
	e.webview.vtbl.Reload = NewComProc(func(this uintptr) uintptr { reloads++; return 0 })
	e.ProcessFailedCallback = func(*ICoreWebView2, *ICoreWebView2ProcessFailedEventArgs) { told++ }
	for i := 0; i < 5; i++ {
		e.ProcessFailed(e.webview, args)
	}
	if told != 5 || reloads != revivesMax {
		t.Errorf("told %d times, loaded again %d times, want 5 and %d", told, reloads, revivesMax)
	}
	e.reviveAt(time.Now().Add(2 * revivesSpan))
	if reloads != revivesMax+1 {
		t.Errorf("a later end is not made good: %d", reloads)
	}
	for _, kind = range []COREWEBVIEW2_PROCESS_FAILED_KIND{COREWEBVIEW2_PROCESS_FAILED_KIND_GPU_PROCESS_EXITED, COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED} {
		e.revives = nil
		e.ProcessFailed(e.webview, args)
	}
	if reloads != revivesMax+1 {
		t.Error("loaded again for a process that is not the page's")
	}
	e.ShuttingDown()
	e.reviveAt(time.Now())
	if reloads != revivesMax+1 {
		t.Error("loaded again while the window closes")
	}
}
