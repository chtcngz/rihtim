package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDialogFolder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"":                                   "",
		dir:                                  dir,
		filepath.Join(dir, "gone", "deeper"): dir,
		file:                                 dir,
		filepath.Join("gone", "relative"):    "",
	} {
		if got := dialogFolder(in); got != want {
			t.Errorf("dialogFolder(%q) = %q, want %q", in, got, want)
		}
	}
}
