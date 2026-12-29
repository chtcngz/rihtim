package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// settingsHome points the settings file into the test's own folder, on every system.
func settingsHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"XDG_CONFIG_HOME", "AppData", "HOME"} {
		t.Setenv(k, dir)
	}
}

func servedPrefs(t *testing.T, a *App) savedPrefs {
	t.Helper()
	w := httptest.NewRecorder()
	a.savedHandler(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/saved-settings.js", nil))
	if ct := w.Header().Get("Content-Type"); w.Code != http.StatusOK || !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("%d %s", w.Code, ct)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(w.Body.String(), "var RIHTIM_SAVED = "), ";\n")
	var p savedPrefs
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("%v in %s", err, body)
	}
	return p
}

// What is chosen in the window is in the settings file, and the next start's page gets it.
func TestPrefsKeptInSettingsFile(t *testing.T) {
	settingsHome(t)
	a := &App{settings: loadSettings()}
	keys := map[string][]string{"nav.services": {"Ctrl+Shift+K"}, "view.terminal": {}}
	a.SetTextSize(15, -2, 3)
	a.SetKeymap(keys)
	a.SetPalette("yosun")
	a.mu.Lock()
	a.settings.Theme, a.settings.Language = "light", "tr"
	a.mu.Unlock()
	a.saveSettings()

	next := &App{settings: loadSettings()}
	want := savedPrefs{Theme: "light", Palette: "yosun", TextSize: 15, EditorZoom: -2, LogZoom: 3, Language: "tr", Keymap: keys}
	if got := servedPrefs(t, next); !reflect.DeepEqual(got, want) {
		t.Errorf("the next start gets %+v, want %+v", got, want)
	}
	next.SetKeymap(map[string][]string{})
	if got := servedPrefs(t, &App{settings: loadSettings()}); len(got.Keymap) != 0 {
		t.Errorf("the keys taken back are still there: %v", got.Keymap)
	}
}

func TestSavedHandlerPassesTheRest(t *testing.T) {
	w := httptest.NewRecorder()
	(&App{}).savedHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })).
		ServeHTTP(w, httptest.NewRequest("GET", "/app.js", nil))
	if w.Code != http.StatusTeapot {
		t.Errorf("app.js was answered with %d", w.Code)
	}
}

// Changes at the same moment: none is lost from the file to an older copy written last.
func TestSettingsSavedAtOnce(t *testing.T) {
	settingsHome(t)
	for i := 1; i <= 20; i++ {
		a := &App{settings: loadSettings()}
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); a.SetTextSize(12+i%5, i, i%3) }()
		go func() {
			defer wg.Done()
			a.SetKeymap(map[string][]string{"nav.services": {"F" + strings.Repeat("1", i)}})
		}()
		go func() { defer wg.Done(); a.SetNotifications(i%2 == 0) }()
		wg.Wait()
		if got := loadSettings(); !reflect.DeepEqual(got, a.settings) {
			t.Fatalf("round %d: the file has %+v, want %+v", i, got, a.settings)
		}
	}
}

// The window's color behind each dark theme is that theme's own: another one would flash at the start.
func TestPalettes(t *testing.T) {
	settingsHome(t)
	css, err := os.ReadFile(filepath.Join("frontend", "palettes.css"))
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`data-palette="([\w-]+)"\] \{\n  --bg: (#[0-9a-f]{6});`).FindAllStringSubmatch(string(css), -1)
	if len(found) != len(palettes)-1 {
		t.Errorf("%d themes in palettes.css, %d in palettes", len(found), len(palettes)-1)
	}
	for _, m := range found {
		if c := darkWindow(m[1]); fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) != m[2] {
			t.Errorf("%s: the window has %v, the page %s", m[1], *c, m[2])
		}
	}
	a := &App{settings: loadSettings()}
	a.SetPalette("yosun")
	a.SetPalette("no such theme")
	if got := a.settings.Palette; got != "" {
		t.Errorf("an unknown theme was kept: %q", got)
	}
	if *darkWindow("no such theme") != palettes[""] {
		t.Error("an unknown theme has another window color than the first")
	}
}
