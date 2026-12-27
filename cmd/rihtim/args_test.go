package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// said runs the command in an empty folder and returns what it prints.
func said(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("RIHTIM_HOME", "")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = stdout }()
	err = run(args)
	w.Close()
	out, _ := io.ReadAll(r)
	return string(out), err
}

func TestVersion(t *testing.T) {
	word, err := said(t, "version")
	if err != nil || !strings.Contains(word, version) {
		t.Fatalf("version: %q, %v", word, err)
	}
	for _, flag := range []string{"--version", "-version"} {
		if out, err := said(t, flag); err != nil || out != word {
			t.Errorf("%s: %q, %v", flag, out, err)
		}
	}
}

// A mistyped command is told as such where there is no workspace too.
func TestUnknownCommand(t *testing.T) {
	if _, err := said(t, "strat"); err == nil || !strings.Contains(err.Error(), `unknown command "strat"`) {
		t.Errorf("strat: %v", err)
	}
	if _, err := said(t, "start"); err == nil || strings.Contains(err.Error(), "unknown command") {
		t.Errorf("start: %v", err)
	}
}

// Every command run knows is in workspaceCommands, or it would be refused before it is reached.
func TestWorkspaceCommands(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(string(src), "\n	root, err := workspace(*dir)\n")
	body, _, _ = strings.Cut(body, "\nfunc workspace(")
	known := map[string]bool{}
	for _, c := range workspaceCommands {
		known[c] = true
	}
	found := 0
	for _, line := range strings.Split(body, "\n") {
		names, ok := strings.CutPrefix(line, "	case ")
		if !ok {
			continue
		}
		for _, name := range strings.Split(strings.TrimSuffix(names, ":"), ",") {
			found++
			if name = strings.Trim(strings.TrimSpace(name), `"`); !known[name] {
				t.Errorf("%s is not in workspaceCommands", name)
			}
		}
	}
	if found < 20 {
		t.Errorf("only %d commands read from main.go", found)
	}
}
