package main

import (
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/stack"
)

func TestRejectStaleWorkspaceSave(t *testing.T) {
	a := &App{stack: &stack.Stack{Root: t.TempDir()}}
	for _, old := range []string{"", t.TempDir()} {
		for _, err := range []error{
			a.SaveServiceYAML("api", "compose", "old", old),
			a.SaveFile("compose.yaml", "old", old),
			a.SaveConfig("old", "", old),
			a.SaveEnvFile(".env", "old", old),
			a.SaveLocalRun("api", stack.LocalRunInput{}, old),
		} {
			if err == nil || !strings.Contains(err.Error(), "workspace changed") {
				t.Fatalf("save from %q: %v", old, err)
			}
		}
	}
}
