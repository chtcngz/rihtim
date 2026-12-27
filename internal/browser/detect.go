package browser

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
)

// App is what is known of a service's page.
type App struct {
	Page      bool   `json:"page"`      // it serves one
	Framework string `json:"framework"` // "" when it is not told
}

// The first one found names the project: Next.js has React too.
var frameworks = [][2]string{{"next", "Next.js"}, {"nuxt", "Nuxt"}, {"@angular/core", "Angular"}, {"@sveltejs/kit", "SvelteKit"}, {"svelte", "Svelte"},
	{"astro", "Astro"}, {"gatsby", "Gatsby"}, {"solid-js", "Solid"}, {"preact", "Preact"}, {"vue", "Vue"}, {"react-dom", "React"}, {"react", "React"}}

const maxPackage = 1 << 20

func fromPackage(data []byte) App {
	var p struct {
		Dependencies    map[string]any `json:"dependencies"`
		DevDependencies map[string]any `json:"devDependencies"`
	}
	if json.Unmarshal(data, &p) != nil {
		return App{}
	}
	for _, f := range frameworks {
		if p.Dependencies[f[0]] != nil || p.DevDependencies[f[0]] != nil {
			return App{true, f[1]}
		}
	}
	return App{}
}

// Source tells a page's project by its package.json.
func Source(dir string) App {
	f, err := os.Open(filepath.Join(dir, "package.json"))
	if err != nil {
		return App{}
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, maxPackage))
	return fromPackage(data)
}

// webRoots are where the usual web servers' images have their files.
var webRoots = []string{"/usr/share/nginx/html", "/usr/share/nginx/html/browser", "/usr/share/caddy", "/srv", "/usr/local/apache2/htdocs", "/var/www/html"}

var ownScript = regexp.MustCompile(`(?i)<script[^>]+src=`)

// Detect tells a container that serves a page: a web server with a page that has scripts, or a Node.js
// program of a known framework. head reads the start of one of its files.
func Detect(workDir string, head func(p string, max int64) ([]byte, error)) App {
	for _, dir := range []string{workDir, "/app"} {
		if dir == "" || dir == "/" {
			continue
		}
		if data, err := head(path.Join(dir, "package.json"), maxPackage); err == nil {
			if app := fromPackage(data); app.Page {
				return app
			}
		}
	}
	for _, dir := range webRoots {
		if data, err := head(path.Join(dir, "index.html"), 256<<10); err == nil && ownScript.Match(data) {
			return App{Page: true}
		}
	}
	return App{}
}
