package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The files are had from their makers, 600 MB of them: that is what the release does. Here, that
// nothing is left where one cannot be had.
func TestBuildLeavesNothingHalf(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := filepath.Join(t.TempDir(), "dist")
	_, err := build(ctx, dir, t.TempDir(), func(context.Context, string, string) error {
		t.Error("Alpine was asked without the files")
		return errors.New("no")
	})
	if err == nil {
		t.Error("made of nothing")
	}
	if list, _ := os.ReadDir(dir); len(list) != 0 {
		t.Error(list)
	}
}
