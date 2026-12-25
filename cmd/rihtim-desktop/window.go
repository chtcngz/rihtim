package main

import (
	"context"
	"path"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// emit sends an event to the window. Wails ends the program where the context has none: before the
// window is there, and in tests, an event has nobody to go to.
func emit(ctx context.Context, name string, data ...any) {
	if ctx == nil || ctx.Value("events") == nil {
		return
	}
	eventsEmit(ctx, name, data...)
}

// windowTitle names the window, where there is one (tests have none).
func windowTitle(ctx context.Context, title string) {
	if ctx == nil || ctx.Value("frontend") == nil {
		return
	}
	runtime.WindowSetTitle(ctx, title)
}

// Listened to in tests.
var eventsEmit = runtime.EventsEmit

// quitApp ends the app, and wakeWindow brings its window to the front. Replaced in tests.
var (
	quitApp    = runtime.Quit
	wakeWindow = (*App).showWindow
)

// The file dialogs. Answered in tests.
var (
	openFileDialog = func(ctx context.Context, o runtime.OpenDialogOptions) (string, error) {
		o.Filters = dialogFilters(goruntime.GOOS, o.Filters)
		return runtime.OpenFileDialog(ctx, o)
	}
	saveFileDialog = func(ctx context.Context, o runtime.SaveDialogOptions) (string, error) {
		o.Filters = saveFilters(goruntime.GOOS, o.DefaultFilename, dialogFilters(goruntime.GOOS, o.Filters))
		return runtime.SaveFileDialog(ctx, o)
	}
)

// saveFilters are a save dialog's filters. Windows' dialog shows the proposed name without its
// extension and, without a filter for it, does not say which one the file gets: the proposed name's
// own is asked for.
func saveFilters(goos, name string, filters []runtime.FileFilter) []runtime.FileFilter {
	ext := path.Ext(name)
	if goos != "windows" || len(filters) > 0 || len(ext) < 2 || ext == name || strings.ContainsAny(ext, " ;*?") {
		return filters
	}
	return []runtime.FileFilter{{DisplayName: "*" + ext, Pattern: "*" + ext}, {DisplayName: "*.*", Pattern: "*.*"}}
}

// dialogFilters are the filters as the system's file dialog takes them. macOS knows a file by its
// last extension alone: it has no type for "tar.gz", and Wails ends the app over the one missing;
// for "*" it has one that no file is of. There, "*.tar.gz" is asked for as "*.gz", and a filter for
// all files leaves the dialog without one.
func dialogFilters(goos string, filters []runtime.FileFilter) []runtime.FileFilter {
	if goos != "darwin" {
		return filters
	}
	var out []runtime.FileFilter
	for _, f := range filters {
		var patterns []string
		for _, p := range strings.Split(f.Pattern, ";") {
			ext := path.Ext(strings.TrimSpace(p))
			if ext == "" || ext == "." || ext == ".*" {
				return nil
			}
			if !slices.Contains(patterns, "*"+ext) {
				patterns = append(patterns, "*"+ext)
			}
		}
		out = append(out, runtime.FileFilter{DisplayName: f.DisplayName, Pattern: strings.Join(patterns, ";")})
	}
	return out
}
