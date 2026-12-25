package main

import (
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// macOS has no type for "tar.gz": the app ended when a dialog asked for it.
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

func TestSaveFilters(t *testing.T) {
	given := []runtime.FileFilter{{DisplayName: "Zip", Pattern: "*.zip"}}
	for _, c := range []struct {
		goos, name string
		filters    []runtime.FileFilter
		want       string // the first pattern
	}{
		{"windows", "ORDERS.rnats", nil, "*.rnats"},
		{"windows", "images.tar.gz", nil, "*.gz"},
		{"windows", "p.zip", given, "*.zip"},
		{"windows", ".env", nil, ""},
		{"windows", "Dockerfile", nil, ""},
		{"linux", "ORDERS.rnats", nil, ""},
		{"darwin", "ORDERS.rnats", nil, ""},
	} {
		got := saveFilters(c.goos, c.name, c.filters)
		first := ""
		if len(got) > 0 {
			first = got[0].Pattern
		}
		if first != c.want {
			t.Errorf("%s %s: %v, want %q first", c.goos, c.name, got, c.want)
		}
		if len(c.filters) == 0 && c.want != "" && got[len(got)-1].Pattern != "*.*" {
			t.Errorf("%s: any other name cannot be chosen: %v", c.name, got)
		}
	}
}
