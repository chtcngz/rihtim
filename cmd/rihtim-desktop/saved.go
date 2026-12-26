package main

import (
	"encoding/json"
	"net/http"
)

// savedPrefs are the choices the page is drawn with from its first line: the theme, the text size, the
// language and the changed keys.
type savedPrefs struct {
	Theme      string              `json:"theme"`
	TextSize   int                 `json:"textSize"`
	EditorZoom int                 `json:"editorZoom"`
	Language   string              `json:"language"`
	Keymap     map[string][]string `json:"keymap"`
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
		data, err := json.Marshal(savedPrefs{s.Theme, s.TextSize, s.EditorZoom, s.Language, s.Keymap})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store") // a changed language loads the page again
		_, _ = w.Write([]byte("var RIHTIM_SAVED = " + string(data) + ";\n"))
	})
}
