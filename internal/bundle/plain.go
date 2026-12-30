package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	wsfiles "github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/state"
)

// What is given to others is the project alone: nothing in it is Rıhtım's, neither its settings
// (rihtim.yaml, .rihtim) nor a description of the bundle. Whoever opens it with Rıhtım gets the
// values to fill in from the words that stand for them in its files. Only an older workspace, whose
// services are written in rihtim.yaml itself, goes with that file: it is the project.

// ownFiles are Rıhtım's files next to a project's.
var ownFiles = []string{config.FileName, config.LegacyName, config.FileName + ".bak", config.LegacyName + ".bak", ManifestName}

// isOwnFile tells whether rel, a path in the project's folder, is a file of Rıhtım's.
func isOwnFile(rel string) bool {
	return slices.ContainsFunc(ownFiles, func(n string) bool { return strings.EqualFold(rel, n) })
}

// exportProject copies a compose project's own files into dest, as they are.
func exportProject(c *config.Config, dest string) error {
	return filepath.Walk(c.Root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(c.Root, p)
		if fi.IsDir() {
			if p != c.Root && (skipDirs[fi.Name()] || p == dest) {
				return filepath.SkipDir
			}
			return nil
		}
		if isOwnFile(filepath.ToSlash(rel)) || !wsfiles.Copyable(p, fi.Mode()) {
			return nil
		}
		return copyFile(p, filepath.Join(dest, rel))
	})
}

// RunCommand is what runs an exported project in its folder, without Rıhtım.
func RunCommand(c *config.Config) string {
	if !c.IsCompose() {
		return "docker compose -f " + ComposeFile + " up -d"
	}
	quote := func(s string) string {
		if strings.ContainsAny(s, " \t&()'") {
			return `"` + s + `"`
		}
		return s
	}
	cmd := "docker compose"
	for _, f := range c.Compose.EnvFiles {
		cmd += " --env-file " + quote(filepath.ToSlash(f))
	}
	files := c.Compose.Files
	if len(files) == 1 && slices.Contains([]string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}, strings.TrimPrefix(files[0], "./")) {
		files = nil // the one docker compose finds by itself
	}
	for _, f := range files {
		cmd += " -f " + quote(filepath.ToSlash(f))
	}
	return cmd + " up -d"
}

// EnvFromExample makes the .env of an unpacked project that has only an .env.example.
func EnvFromExample(root string) error {
	to := filepath.Join(root, config.EnvFile)
	if _, err := os.Stat(to); !os.IsNotExist(err) {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, config.EnvExample))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o600)
}

// --- the values to fill in, read from the files -----------------------------------------------------

// needsPath is where an opened bundle's needs are kept: in Rıhtım's own folder.
func needsPath(root string) string { return filepath.Join(root, state.Dir, "bundle.json") }

func keepNeeds(root string, m *Manifest) error {
	if err := os.MkdirAll(filepath.Dir(needsPath(root)), 0o755); err != nil {
		return err
	}
	return wsfiles.Replace(needsPath(root), m.marshal(), 0o600)
}

// Values of several lines, by their names: how many lines one had is not in the bundle.
var linesName = regexp.MustCompile(`PRIVATE_KEY|_PEM(_|$)|CERTIFICATE`)

// needsOf looks through a zip for the words that stand for values taken out; nil: there are none.
func needsOf(files []*zip.File) (*Manifest, error) {
	strip := commonFolder(files)
	texts := map[string]string{}
	composeFiles, envFiles := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		rel := strings.TrimPrefix(filepath.ToSlash(f.Name), strip)
		if rel == "" || strings.HasSuffix(rel, "/") || !filepath.IsLocal(filepath.FromSlash(rel)) || f.UncompressedSize64 > maxLook || harmless.MatchString(path.Base(rel)) {
			continue
		}
		data, err := readEntry(f)
		if err != nil {
			return nil, err
		}
		if kindOf(rel) == kindYAML {
			if envs, ok := composeEnvFiles(data); ok {
				composeFiles[rel] = true
				for _, e := range envs {
					// Relative to the file, or to the project's folder for an included one.
					envFiles[path.Join(path.Dir(rel), e)], envFiles[path.Clean(e)] = true, true
				}
			}
		}
		if bytes.Contains(data, []byte(fillPrefix)) && bytes.IndexByte(data, 0) < 0 && utf8.Valid(data) {
			texts[rel] = string(data)
		}
	}
	needs := map[string]*Need{}
	rels := make([]string, 0, len(texts))
	for rel := range texts {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		kind := kindOf(rel)
		if composeFiles[rel] {
			kind = kindCompose
		} else if envFiles[rel] && kind == kindText {
			kind = kindEnv
		}
		text := texts[rel]
		for _, at := range fillWords.FindAllStringIndex(text, -1) {
			w := strings.TrimRight(text[at[0]:at[1]], "_")
			if !fillWord.MatchString(w) {
				continue
			}
			n := needs[w]
			if n == nil {
				n = &Need{Name: w, Lines: linesName.MatchString(w)}
				needs[w] = n
			}
			line := text[strings.LastIndexByte(text[:at[0]], '\n')+1 : at[0]]
			if (kind == kindCompose || kind == kindYAML) && blockLine(text[:at[0]], line) {
				n.Lines = true
			}
			if p := (Place{File: rel, Kind: kind}); len(n.Places) == 0 || n.Places[len(n.Places)-1] != p {
				n.Places = append(n.Places, p)
			}
		}
	}
	if len(needs) == 0 {
		return nil, nil
	}
	m := &Manifest{}
	for _, n := range needs {
		m.Needs = append(m.Needs, *n)
	}
	sort.Slice(m.Needs, func(i, j int) bool { return m.Needs[i].Name < m.Needs[j].Name })
	return m, nil
}

func readEntry(f *zip.File) ([]byte, error) {
	in, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	// The size a zip says may not be true.
	return io.ReadAll(io.LimitReader(in, maxLook))
}

// composeEnvFiles are the env files a compose file gives its services; false: it is no compose file.
func composeEnvFiles(data []byte) ([]string, bool) {
	if !bytes.Contains(data, []byte("services")) {
		return nil, false
	}
	var doc struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Services) == 0 {
		return nil, false
	}
	var out []string
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, filepath.ToSlash(s))
		}
	}
	for _, n := range doc.Services {
		var svc struct {
			EnvFile any `yaml:"env_file"`
		}
		if n.Decode(&svc) != nil {
			continue
		}
		add(svc.EnvFile)
		list, _ := svc.EnvFile.([]any)
		for _, x := range list {
			add(x)
			if m, ok := x.(map[string]any); ok {
				add(m["path"])
			}
		}
	}
	return out, true
}

func readNeeds(root string) *Manifest {
	for _, p := range []string{filepath.Join(root, ManifestName), needsPath(root)} {
		if data, err := os.ReadFile(p); err == nil && json.Valid(data) {
			return parseManifest(data)
		}
	}
	return nil
}
