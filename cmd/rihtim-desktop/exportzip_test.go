package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/stack"
)

// The window shows what is taken out, writes only that, and the importer is told what to ask for.
func TestExportZipShownFirst(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"rihtim.yaml": "project: demo\nservices:\n  api:\n    image: alpine\n    env_files: [demo.env]\n",
		"demo.env":    "API_KEY=made-up-1\n",
		"server.key":  "made-up-2",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := stack.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{stack: s}
	asked, to := 0, filepath.Join(t.TempDir(), "demo")
	old := saveFileDialog
	defer func() { saveFileDialog = old }()
	saveFileDialog = func(context.Context, runtime.SaveDialogOptions) (string, error) { asked++; return to, nil }

	if _, err := a.ExportZip("", nil); err == nil || asked != 0 {
		t.Errorf("written without a list being shown: %v", err)
	}
	report, err := a.PreviewZip()
	if err != nil || len(report.Taken) != 1 || len(report.LeftOut) != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if path, err := a.ExportZip("another list", nil); err == nil || path != "" {
		t.Errorf("written for another list: %q %v", path, err)
	}
	path, err := a.ExportZip(report.ID, nil)
	if err != nil || path != to+".zip" {
		t.Fatalf("%q %v", path, err)
	}
	src, err := a.InspectImport(path)
	if err != nil || len(src.Needs) != 1 || src.Needs[0].Name != "FILL_IN_API_KEY" || len(src.Missing) != 1 || src.Missing[0] != "server.key" {
		t.Errorf("%+v %v", src, err)
	}

	// Configuration tells what a workspace still waits for.
	if err := os.WriteFile(filepath.Join(root, "rihtim-bundle.json"), []byte(`{"needs": [{"name": "FILL_IN_API_KEY", "places": [{"file": "demo.env", "kind": "env"}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := a.ReadConfig(); err != nil || len(c.Unfilled) != 0 {
		t.Errorf("%+v %v", c.Unfilled, err)
	}
	if err := os.WriteFile(filepath.Join(root, "demo.env"), []byte("API_KEY=FILL_IN_API_KEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := a.ReadConfig(); err != nil || len(c.Unfilled) != 1 || !strings.Contains(c.Unfilled[0].Places[0].File, "demo.env") {
		t.Errorf("%+v %v", c.Unfilled, err)
	}
}
