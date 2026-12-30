// Package pet is the mascot that walks on Rıhtım's window: its settings (config.go) and the drawings built into
// the program. What it does is in the window's page (cmd/rihtim-desktop/frontend/pet*.js).
//
// A new mascot is a folder in assets, laid out as the others, and its lines in assets/mascots.json; no code.
package pet

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"sync"
)

//go:embed assets
var assets embed.FS

// StandJS finds what of a page the mascot can stand on. Rıhtım's window has it as pet/stand.js, a tool's page in a
// panel from the proxy (internal/explorer).
//
//go:embed stand.js
var StandJS []byte

// Mascot is one entry of assets/mascots.json, its paths being within this package.
type Mascot struct {
	ID          string `json:"id"`
	Name        string `json:"display_name"`
	Subtitle    string `json:"subtitle"`
	Description string `json:"description"`
	// The two texts in English; without them the ones above are shown.
	En struct {
		Subtitle    string `json:"subtitle"`
		Description string `json:"description"`
	} `json:"en"`
	Manifest  string `json:"sprites_manifest"`
	Atlas     string `json:"atlas"`
	Thumbnail string `json:"thumbnail"`
	// Sprites is the manifest itself: the frames, which part of each the feet are on, where its tail (drawn apart,
	// so that it can swing) begins, and the animations.
	Sprites json.RawMessage `json:"sprites,omitempty"`
}

type registry struct {
	Default  string   `json:"default_mascot"`
	Mascots  []Mascot `json:"mascots"`
	Settings *Config  `json:"settings,omitempty"` // the defaults, for the page
}

var load = sync.OnceValues(func() (registry, error) {
	var r registry
	data, err := assets.ReadFile("assets/mascots.json")
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("mascots.json: %w", err)
	}
	for i := range r.Mascots {
		m := &r.Mascots[i]
		if m.Sprites, err = assets.ReadFile(m.Manifest); err != nil {
			return r, err
		}
	}
	return r, nil
})

// Mascots are the ones built in, in the order they are offered.
func Mascots() []Mascot {
	r, _ := load() // the files are in the program: TestMascots reads them
	return r.Mascots
}

// Handler serves the mascots to the page: /pet/mascots.js, the registry with every manifest and the default
// settings as RIHTIM_PETS, /pet/stand.js, and the pictures under /pet/assets/. Anything else is next's.
func Handler(next http.Handler) http.Handler {
	sub, _ := fs.Sub(assets, "assets")
	files := http.StripPrefix("/pet/assets/", http.FileServerFS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/pet/mascots.js":
			reg, err := load()
			var data []byte
			if err == nil {
				d := Default()
				reg.Settings = &d
				data, err = json.Marshal(reg)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write([]byte("var RIHTIM_PETS = " + string(data) + ";\n"))
		case r.URL.Path == "/pet/stand.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(StandJS)
		case strings.HasPrefix(r.URL.Path, "/pet/assets/"):
			files.ServeHTTP(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}
