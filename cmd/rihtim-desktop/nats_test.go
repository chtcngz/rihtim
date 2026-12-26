package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/audit"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// What a page says of a change is written down only where it is a word.
func TestNATSDone(t *testing.T) {
	a, _ := engineApp(t, nil)
	a.NATSDone("stream-delete", "ok")
	a.NATSDone("x\ny <b>", strings.Repeat("a", 99))
	list := a.audit.List(10, audit.Filter{})
	if len(list) != 2 {
		t.Fatal(list)
	}
	got := map[string]string{list[0].Action: list[0].Status, list[1].Action: list[1].Status}
	if got["nats.stream-delete"] != "ok" || got["nats.unknown"] != "unknown" {
		t.Fatal(got)
	}
}

// A panel's file is saved where the developer says: whole or not at all, and nowhere without a place.
func TestSaveFromPanel(t *testing.T) {
	a, _ := engineApp(t, nil)
	dir := t.TempDir()
	to, offered := "", ""
	old := saveFileDialog
	defer func() { saveFileDialog = old }()
	saveFileDialog = func(_ context.Context, o runtime.SaveDialogOptions) (string, error) {
		offered = o.DefaultFilename
		return to, nil
	}
	if err := a.saveFromPanel("a.rnats", strings.NewReader("x")); !errors.Is(err, explorer.ErrNotSaved) {
		t.Fatal(err)
	}
	to = filepath.Join(dir, "a.rnats")
	if err := os.WriteFile(to, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.saveFromPanel("a.rnats", io.MultiReader(strings.NewReader("half"), iotest.ErrReader(io.ErrUnexpectedEOF))); err == nil {
		t.Fatal("a file cut short was saved")
	}
	if b, _ := os.ReadFile(to); string(b) != "before" {
		t.Fatalf("%q took its place", b)
	}
	bytes := "\x00\xff\r\n"
	if err := a.saveFromPanel(`../..\c:x.rnats`, strings.NewReader(bytes)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != bytes || strings.ContainsAny(offered, `/\:`) {
		t.Fatalf("%q, offered %q", b, offered)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatal("left behind", left)
	}
	if panelFileName(" .. ") != "file" {
		t.Fatal(panelFileName(" .. "))
	}
}

func TestNATSCredsWithoutASession(t *testing.T) {
	if _, err := new(App).NATSCredsText("s", ":/etc/passwd"); err == nil {
		t.Fatal("a file was read for no panel")
	}
}
