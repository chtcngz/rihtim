package browser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDetect(t *testing.T) {
	for name, tc := range map[string]struct {
		workDir string
		files   map[string]string
		want    App
	}{
		"built, in nginx":      {"/", map[string]string{"/usr/share/nginx/html/index.html": `<script type="module" src="/a.js">`}, App{Page: true}},
		"nginx's own page":     {"/", map[string]string{"/usr/share/nginx/html/index.html": `<h1>Welcome to nginx!</h1>`}, App{}},
		"Next.js":              {"/srv/web", map[string]string{"/srv/web/package.json": `{"dependencies":{"react":"19","next":"16"}}`}, App{true, "Next.js"}},
		"a Node.js API":        {"/app", map[string]string{"/app/package.json": `{"dependencies":{"express":"5"}}`}, App{}},
		"not a real package":   {"/app", map[string]string{"/app/package.json": `x`}, App{}},
		"a program of its own": {"", nil, App{}},
	} {
		got := Detect(tc.workDir, func(p string, _ int64) ([]byte, error) {
			if f, ok := tc.files[p]; ok {
				return []byte(f), nil
			}
			return nil, errors.New("none")
		})
		if got != tc.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestSource(t *testing.T) {
	dir := t.TempDir()
	if got := Source(dir); got.Page {
		t.Error(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"devDependencies":{"vue":"^3"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Source(dir); got != (App{true, "Vue"}) {
		t.Error(got)
	}
}
