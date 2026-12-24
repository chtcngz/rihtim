package main

import (
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// macOS has no type for "tar.gz" or "*", and the app ended when a dialog asked for one.
func TestDialogFilters(t *testing.T) {
	for _, c := range []struct{ goos, in, want string }{
		{"darwin", "*.tar.gz;*.tgz", "*.gz;*.tgz"},
		{"darwin", archiveFilters()[0].Pattern, "*.tar;*.gz;*.tgz;*.zst;*.tzst"},
		{"darwin", "*.yml; *.yaml;*.zip", "*.yml;*.yaml;*.zip"},
		{"windows", "*.tar.gz;*.tgz", "*.tar.gz;*.tgz"},
		{"linux", "*", "*"},
	} {
		got := dialogFilters(c.goos, []runtime.FileFilter{{DisplayName: "x", Pattern: c.in}})
		if len(got) != 1 || got[0].Pattern != c.want || got[0].DisplayName != "x" {
			t.Errorf("%s, %s: %+v, want %s", c.goos, c.in, got, c.want)
		}
	}
	keys := []runtime.FileFilter{{Pattern: "*.crt;*.key"}, {DisplayName: "All files", Pattern: "*"}}
	if got := dialogFilters("darwin", keys); len(got) != 0 {
		t.Errorf("all files on macOS: %+v, want no filter", got)
	}
}
