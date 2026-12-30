package main

import (
	"encoding/json"
	"net/http"

	"github.com/wailsapp/wails/v2/pkg/options"

	"github.com/chtcngz/rihtim/internal/pet"
)

// palettes are the dark themes that can be chosen (frontend/palettes.css), "" being style.css's own, with
// the color of the window behind the page: seen before the page is painted.
var palettes = map[string]options.RGBA{
	"":           {R: 17, G: 22, B: 29, A: 255},
	"iskele":     {R: 23, G: 20, B: 18, A: 255},
	"yosun":      {R: 19, G: 24, B: 21, A: 255},
	"aksam-sisi": {R: 22, G: 19, B: 28, A: 255},
	"derin-su":   {R: 17, G: 24, B: 28, A: 255},
	"dalgakiran": {R: 22, G: 22, B: 23, A: 255},
}

// darkWindow is the window's color in the dark theme; an unknown name has the first one's.
func darkWindow(palette string) *options.RGBA {
	c, known := palettes[palette]
	if !known {
		c = palettes[""]
	}
	return &c
}

// savedPrefs are the choices the page is drawn with from its first line: the theme, the text size, the
// language, the changed keys and the mascot's (pet.js).
type savedPrefs struct {
	Theme      string              `json:"theme"`
	Palette    string              `json:"palette"`
	TextSize   int                 `json:"textSize"`
	EditorZoom int                 `json:"editorZoom"`
	LogZoom    int                 `json:"logZoom"`
	Language   string              `json:"language"`
	Keymap     map[string][]string `json:"keymap"`
	Pet        *pet.Config         `json:"pet,omitempty"`
}

// savedHandler serves /saved-settings.js, the first script of index.html: the settings file's choices as
// RIHTIM_SAVED. A script and not a call to the app: a call's answer comes after the page is painted. They
// are in Rıhtım's own file and not in the browser's storage: on Windows that is in a folder named after
// the .exe, so a renamed .exe started without them.
func (a *App) savedHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/saved-settings.js" {
			next.ServeHTTP(w, r)
			return
		}
		a.mu.Lock()
		s := a.settings
		a.mu.Unlock()
		data, err := json.Marshal(savedPrefs{s.Theme, s.Palette, s.TextSize, s.EditorZoom, s.LogZoom, s.Language, s.Keymap, s.Pet})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store") // a changed language loads the page again
		_, _ = w.Write([]byte("var RIHTIM_SAVED = " + string(data) + ";\n"))
	})
}
