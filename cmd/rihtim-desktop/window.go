package main

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// emit sends an event to the window. Wails ends the program where the context has none: before the
// window is there, and in tests, an event has nobody to go to.
func emit(ctx context.Context, name string, data ...any) {
	if ctx == nil || ctx.Value("events") == nil {
		return
	}
	runtime.EventsEmit(ctx, name, data...)
}

// quitApp ends the app, and wakeWindow brings its window to the front. Replaced in tests.
var (
	quitApp    = runtime.Quit
	wakeWindow = (*App).showWindow
)

// The file dialogs. Answered in tests.
var (
	openFileDialog = runtime.OpenFileDialog
	saveFileDialog = runtime.SaveFileDialog
)
