// Package importer makes a workspace of an existing docker compose project: its compose files
// (anchors, includes and extends resolved), env files, mounted files and its Traefik become a
// rihtim.yaml. Nothing of the project is changed; the workspace is written next to its compose file
// (in place) or into another folder, with the files it needs copied there.
package importer

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// The names docker compose looks for, in its order.
var mainNames = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// Folders never searched for compose files.
var skipDirs = map[string]bool{".git": true, ".rihtim": true, ".dev": true, "node_modules": true, ".idea": true,
	".vscode": true, "target": true, "vendor": true, ".venv": true, "__pycache__": true, ".gradle": true}

// Candidate is a compose file found in the project.
type Candidate struct {
	// Relative to the project directory, with forward slashes.
	Path     string   `json:"path"`
	Services []string `json:"services"`
	Main     bool     `json:"main"`
	// Proposed for the import: every one; the main file's services are on, the others' off.
	Selected bool   `json:"selected"`
	Error    string `json:"error,omitempty"`
}

// Detection is what a folder holds.
type Detection struct {
	ProjectDir string      `json:"projectDir"`
	Name       string      `json:"name"`
	Candidates []Candidate `json:"candidates"`
	// Already a workspace: it has rihtim.yaml (or devenv.yaml).
	Workspace bool `json:"workspace"`
}

// Detect finds the compose files of a project folder (or of the folder of a compose file given).
func Detect(source string) (*Detection, error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(source)
	if err != nil {
		return nil, err
	}
	dir, mainFile := source, ""
	if !info.IsDir() {
		dir, mainFile = filepath.Dir(source), filepath.Base(source)
	}
	d := &Detection{ProjectDir: dir, Name: ProjectName(filepath.Base(dir))}
	for _, n := range []string{"rihtim.yaml", "devenv.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			d.Workspace = true
		}
	}
	if mainFile == "" {
		for _, n := range mainNames {
			if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
				mainFile = n
				break
			}
		}
	}
	err = filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if e.IsDir() {
			if path != dir && (skipDirs[e.Name()] || strings.Count(filepath.ToSlash(rel), "/") >= 2) {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".yml" && ext != ".yaml" || e.Name() == "rihtim.yaml" || e.Name() == "devenv.yaml" {
			return nil
		}
		services, name, ok := peekCompose(path)
		if !ok {
			return nil
		}
		c := Candidate{Path: filepath.ToSlash(rel), Services: services, Selected: true}
		if filepath.ToSlash(rel) == filepath.ToSlash(mainFile) {
			c.Main = true
			if name != "" {
				d.Name = ProjectName(name)
			}
		}
		d.Candidates = append(d.Candidates, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(d.Candidates, func(i, j int) bool {
		a, b := d.Candidates[i], d.Candidates[j]
		if a.Main != b.Main {
			return a.Main
		}
		return a.Path < b.Path
	})
	if len(d.Candidates) == 0 && !d.Workspace {
		return d, fmt.Errorf("no docker compose file in %s (a YAML file with services:)", dir)
	}
	// Without a file of compose's own names, the first one found leads.
	if len(d.Candidates) > 0 && !d.Candidates[0].Main {
		d.Candidates[0].Main = true
	}
	return d, nil
}

// peekCompose tells whether a YAML file is a compose file: a services mapping of mappings.
func peekCompose(path string) (services []string, name string, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 4<<20 {
		return nil, "", false
	}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, "", false
	}
	top := doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		switch top.Content[i].Value {
		case "name":
			name = top.Content[i+1].Value
		case "services":
			svcs := top.Content[i+1]
			if svcs.Kind != yaml.MappingNode {
				return nil, "", false
			}
			ok = true
			for j := 0; j+1 < len(svcs.Content); j += 2 {
				services = append(services, svcs.Content[j].Value)
			}
		}
	}
	return services, name, ok
}

var nonName = regexp.MustCompile(`[^a-z0-9_-]+`)

// ProjectName makes a name fit for a compose project: lower case letters, digits, - and _.
func ProjectName(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("ı", "i", "ş", "s", "ğ", "g", "ü", "u", "ö", "o", "ç", "c").Replace(s)
	s = strings.Trim(nonName.ReplaceAllString(s, "-"), "-_")
	if s == "" {
		return "workspace"
	}
	return s
}
