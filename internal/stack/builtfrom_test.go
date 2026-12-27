package stack

import (
	"path/filepath"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

func TestBuiltFrom(t *testing.T) {
	root := t.TempDir()
	c := &config.Config{Root: root}
	for want, b := range map[string]*config.Build{
		"":                                nil,
		filepath.Join(root, "api"):        {Context: "api"},
		root:                              {},
		"https://github.com/acme/web.git": {Context: "https://github.com/acme/web.git"},
	} {
		if got := builtFrom(c, &config.Service{Build: b}); got != want {
			t.Errorf("%+v: %q, want %q", b, got, want)
		}
	}
	if got := builtFrom(c, &config.Service{Build: &config.Build{Repo: "acme", Context: "api"}}); got != "" {
		t.Errorf("built from a repository's ref: %q", got)
	}
}
