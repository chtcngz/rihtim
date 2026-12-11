// Package importer makes a workspace of an existing docker compose project. The project stays what
// it is: docker compose reads its files, and rihtim.yaml only names them (and says what compose has
// no word for). The workspace is the project's own folder (in place) or a copy of it.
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

	"github.com/chtcngz/rihtim/internal/config"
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
	// Read through the main file: it includes it, or a service of it extends one of its.
	Included bool `json:"included"`
	// Proposed for the import: the main file (the rest comes through it); for an older workspace,
	// also the files with its services that the main file does not read.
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
	// The workspace's rihtim.yaml defines the services itself (an older import): what an import in
	// place keeps of it.
	Previous *Previous `json:"previous,omitempty"`
}

// Previous is what an older workspace's rihtim.yaml (one that defines the services itself, the
// compose files translated) holds that the project's compose files do not: an import in place
// keeps it.
type Previous struct {
	Project string `json:"project"`
	// Its services.
	Services []string `json:"services"`
	// Services kept out of the stack.
	Off []string `json:"off"`
	// Services built from a checkout at a ref.
	Builds map[string]config.BuildSettings `json:"builds"`
}

// Migratable tells, cheaply, whether the workspace c (loaded from root) is an older one that an import
// in place makes a compose workspace of: its rihtim.yaml defines the services itself, and the folder
// has a compose file.
func Migratable(c *config.Config) bool {
	if c == nil || c.IsCompose() || c.Base != "" {
		return false
	}
	for _, n := range mainNames {
		if _, err := os.Stat(filepath.Join(c.Root, n)); err == nil {
			return true
		}
	}
	return false
}

// previousOf reads an older workspace's rihtim.yaml; nil when the folder has none, or a compose
// workspace's, or a variant's.
func previousOf(dir string) *Previous {
	file := config.FileIn(dir)
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	if _, isVariant, err := config.ReadVariant(data); err != nil || isVariant {
		return nil
	}
	var top map[string]any
	if yaml.Unmarshal(data, &top) != nil || top["compose"] != nil || top["services"] == nil {
		return nil
	}
	c, err := config.Load(dir)
	if err != nil || c.IsCompose() {
		return nil
	}
	p := &Previous{Project: c.Project, Builds: map[string]config.BuildSettings{}}
	for _, s := range c.Services {
		p.Services = append(p.Services, s.Name)
		if !s.IsEnabled() {
			p.Off = append(p.Off, s.Name)
		}
		if b := s.Build; b != nil && b.Repo != "" {
			r := c.Repos[b.Repo]
			ref := b.Ref
			if ref == "" {
				ref = r.Ref
			}
			p.Builds[s.Name] = config.BuildSettings{Repo: filepath.ToSlash(r.Dir), Context: b.Context, Ref: ref}
		}
	}
	sort.Strings(p.Off)
	return p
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
	if d.Workspace {
		d.Previous = previousOf(dir)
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
		c := Candidate{Path: filepath.ToSlash(rel), Services: services}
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
	if len(d.Candidates) > 0 {
		d.Candidates[0].Selected = true
		read := map[string]bool{}
		for _, f := range config.ComposeFilesRead(dir, []string{filepath.Join(dir, filepath.FromSlash(d.Candidates[0].Path))}) {
			if rel, err := filepath.Rel(dir, f); err == nil {
				read[filepath.ToSlash(rel)] = true
			}
		}
		for i := range d.Candidates[1:] {
			d.Candidates[i+1].Included = read[d.Candidates[i+1].Path]
		}
		if d.Previous != nil {
			d.selectPrevious()
		}
	}
	return d, nil
}

// selectPrevious proposes, next to the main file, the files that have the older workspace's services
// the main file does not read.
func (d *Detection) selectPrevious() {
	covered := map[string]bool{}
	for _, c := range d.Candidates {
		if c.Selected || c.Included {
			for _, n := range c.Services {
				covered[n] = true
			}
		}
	}
	for i, c := range d.Candidates {
		if c.Selected || c.Included {
			continue
		}
		for _, n := range c.Services {
			if !covered[n] && containsName(d.Previous.Services, n) {
				d.Candidates[i].Selected = true
				for _, m := range c.Services {
					covered[m] = true
				}
				break
			}
		}
	}
}

func containsName(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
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
