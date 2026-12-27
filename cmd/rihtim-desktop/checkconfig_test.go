package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// Settings of a service the project does not have load, and do nothing: Check says so.
func TestCheckConfigTellsWhatIsLeftAside(t *testing.T) {
	root := t.TempDir()
	good := "project: dev\ncompose:\n  files: [compose.yml]\nservices:\n  web:\n    group: core\n"
	for name, text := range map[string]string{
		"compose.yml": "services:\n  web:\n    image: nginx\n",
		"rihtim.yaml": good,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{ctx: t.Context(), stack: &stack.Stack{Root: root, Store: state.NewStore(root)}}
	if aside, err := a.CheckConfig(good, ""); err != nil || len(aside) != 0 {
		t.Fatalf("a good file: %q, %v", aside, err)
	}
	aside, err := a.CheckConfig(good+"  wbe:\n    group: core\n", "")
	if err != nil || len(aside) != 1 || !strings.Contains(aside[0], "wbe") {
		t.Errorf("a service there is not: %q, %v", aside, err)
	}
	if _, err := a.CheckConfig("services: [", ""); err == nil {
		t.Error("broken YAML is valid")
	}
}
