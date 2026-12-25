package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkedDir(t *testing.T) {
	t.Setenv("LINK_AT", "/srv")
	abs := filepath.ToSlash(t.TempDir())
	cases := map[string]string{
		"project: p\ncompose:\n  dir: " + abs + "\n  files: [a.yml]\n":    filepath.FromSlash(abs),
		"project: p\ncompose:\n  files: [a.yml]\n":                        "",
		"project: p\nrepos:\n  r: {dir: /elsewhere}\nservices: {}\n":      "",
		"base: ../other\nproject: p\n":                                    "",
		"project: p\ncompose:\n  dir: \"${LINK_AT}/a$$b\"\n  files: []\n": filepath.FromSlash("/srv/a$b"),
		"project: [\ncompose: dir:":                                       "",
	}
	for text, want := range cases {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, FileName), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := LinkedDir(root); got != want {
			t.Errorf("%q: linked to %q, want %q", text, got, want)
		}
		if want == "" {
			want = root
		}
		if got := ProjectDir(root); got != want {
			t.Errorf("%q: project in %q, want %q", text, got, want)
		}
	}
	if LinkedDir(t.TempDir()) != "" {
		t.Error("a folder without rihtim.yaml is linked to nothing")
	}
}

// The project's folder gone (moved, a drive not mounted) is told as that, with what to do.
func TestLinkedProjectGone(t *testing.T) {
	root := t.TempDir()
	gone := filepath.Join(t.TempDir(), "moved")
	text := "project: p\ncompose:\n  dir: " + filepath.ToSlash(gone) + "\n  files: [compose.yaml]\n"
	if err := os.WriteFile(filepath.Join(root, FileName), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "is not there") || !strings.Contains(err.Error(), gone) {
		t.Errorf("got %v", err)
	}
	if _, err := Parse([]byte("project: p\ncompose:\n  dir: here\n"), root, nil); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("a relative folder: %v", err)
	}
}

func TestUnlinked(t *testing.T) {
	out, err := Unlinked([]byte("project: p\ncompose:\n  # there\n  dir: /srv/p\n  files:\n    - a.yml\ngateway:\n  port: 81\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out); strings.Contains(s, "dir:") || !strings.Contains(s, "a.yml") || !strings.Contains(s, "port: 81") {
		t.Errorf("unlinked:\n%s", s)
	}
}
