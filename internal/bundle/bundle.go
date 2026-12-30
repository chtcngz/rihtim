// Package bundle moves workspaces between machines and tools: a workspace's project exported as a zip,
// its passwords and keys taken out unless asked, and as a folder that runs with docker compose as it
// is. Neither has anything of Rıhtım's in it (plain.go).
package bundle

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	wsfiles "github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

// ManifestName is the zip's description of itself: of an older workspace's, and in zips made before
// they were the project alone.
const ManifestName = "rihtim-bundle.json"

type Manifest struct {
	Project  string    `json:"project"`
	Created  time.Time `json:"created"`
	Version  string    `json:"version"`
	WithEnv  bool      `json:"withEnv"`
	Files    int       `json:"files"`
	Excluded []string  `json:"excluded"`
	// Values taken out, for the importer to ask for, and files that did not go.
	Needs   []Need   `json:"needs,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

// Folders a bundle leaves out: rihtim's own, version control, dependencies and build output.
var skipDirs = map[string]bool{".rihtim": true, ".dev": true, ".git": true, "node_modules": true, ".idea": true,
	".vscode": true, "target": true, "__pycache__": true, ".venv": true, ".gradle": true}

// ZipOptions say how a bundle is made.
type ZipOptions struct {
	// Everything as it is, .env and every password included.
	WithEnv bool
	// What the person said of the report's questions, by ID: taken out or not.
	Choices map[string]bool
	// The report the person saw (its ID): with another one now, nothing is written. "" does not ask.
	Seen string
}

// ErrChanged: the workspace is not as it was when its report was shown.
var ErrChanged = errors.New("the workspace changed since this list was made: look at it again")

// ExportZip writes the project of the workspace at root into a zip at dest, its passwords and keys taken out
// (strip.go) unless WithEnv: .env stays behind, .env.example stands in for it, and the importer asks
// for the values. The report says what was taken out.
func ExportZip(root, dest, version string, opts ZipOptions) (Manifest, Report, error) {
	c, err := config.Load(root)
	if err != nil {
		return Manifest{}, Report{}, err
	}
	dest, _ = filepath.Abs(dest)
	m := Manifest{Project: c.Project, Created: time.Now().UTC(), Version: version, WithEnv: opts.WithEnv}
	s, err := collect(c, root, dest, opts.WithEnv)
	if err != nil {
		return m, Report{}, err
	}
	if opts.Seen != "" && opts.Seen != s.report.ID {
		return m, s.report, ErrChanged
	}
	if !opts.WithEnv {
		if err := s.strip(opts.Choices); err != nil {
			return m, s.report, err
		}
	}
	m.Files, m.Needs, m.Missing = len(s.entries), s.needs, s.missing
	m.Excluded = append(m.Excluded, s.folders...)
	for _, l := range s.report.LeftOut {
		if l.Why == whyEnv {
			m.Excluded = append(m.Excluded, l.File)
		}
	}
	m.Excluded = append(m.Excluded, s.missing...)
	f, err := os.Create(dest)
	if err != nil {
		return m, s.report, err
	}
	zw := zip.NewWriter(f)
	for _, e := range s.entries {
		text, changed := s.texts[e.rel]
		switch {
		case changed:
			err = addBytes(zw, e.rel, []byte(text))
		case e.data != nil:
			err = addBytes(zw, e.rel, e.data)
		default:
			err = addFile(zw, e.path, e.rel, e.fi)
		}
		if err != nil {
			break
		}
	}
	if err == nil && !c.IsCompose() {
		err = addBytes(zw, ManifestName, m.marshal())
	}
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(dest)
	}
	return m, s.report, err
}

func addFile(zw *zip.Writer, path, name string, fi os.FileInfo) error {
	// A link or a OneDrive file goes in as the file it is.
	if target, err := os.Stat(path); err == nil {
		fi = target
	}
	h, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	h.SetMode(fi.Mode().Perm())
	h.Name = name
	h.Method = zip.Deflate
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(w, in)
	return err
}

func addBytes(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// IsZip tells whether a path is a zip file.
func IsZip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4)
	_, err = io.ReadFull(f, head)
	return err == nil && string(head) == "PK\x03\x04"
}

// Extract unpacks a zip into target, which must be empty or missing. A zip of a single folder is
// unpacked without it. deleteVolumes: the workspace's first start deletes the volumes its compose
// project has in Docker (state.Fresh). Returns what is to be filled in, nil when there is
// nothing.
func Extract(zipPath, target string, deleteVolumes bool) (*Manifest, error) {
	if entries, err := os.ReadDir(target); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("%s is not empty", target)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	strip := commonFolder(zr.File)
	var manifest *Manifest
	for _, zf := range zr.File {
		name := strings.TrimPrefix(filepath.ToSlash(zf.Name), strip)
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		dst := filepath.Join(target, filepath.FromSlash(name))
		// No entry may land outside the target.
		if rel, err := filepath.Rel(target, dst); err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("%s: unsafe path %s", zipPath, zf.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		in, err := zf.Open()
		if err != nil {
			return nil, err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			in.Close()
			return nil, err
		}
		_, err = io.Copy(out, in)
		in.Close()
		out.Close()
		if err != nil {
			return nil, err
		}
		if name == ManifestName {
			data, _ := os.ReadFile(dst)
			manifest = parseManifest(data)
		}
	}
	if manifest == nil {
		if manifest, err = needsOf(zr.File); err != nil {
			return nil, err
		}
		if manifest != nil {
			if err := keepNeeds(target, manifest); err != nil {
				return nil, err
			}
		}
	}
	// The caller's first-start policy takes precedence over any state in the archive.
	if _, err := state.NewStore(target).Update(func(st *state.State) { st.Fresh = deleteVolumes }); err != nil {
		return manifest, err
	}
	return manifest, nil
}

func commonFolder(files []*zip.File) string {
	prefix := ""
	for i, f := range files {
		name := filepath.ToSlash(f.Name)
		first, _, nested := strings.Cut(name, "/")
		if !nested {
			return ""
		}
		if i == 0 {
			prefix = first + "/"
		} else if !strings.HasPrefix(name, prefix) {
			return ""
		}
	}
	return prefix
}

// --- plain compose ---------------------------------------------------------------------------------

// ComposeFile is the name of the compose file an older workspace's exported folder runs with.
const ComposeFile = "rihtim-compose.yaml"

// ExportCompose writes the workspace into dest as a docker compose project that needs no Rıhtım
// (RunCommand runs it): the project's own files as they are. An older workspace, whose services are in
// rihtim.yaml, has no compose file of its own: it gets the generated one with every path made relative,
// the gateway's configuration and the switch.
func ExportCompose(c *config.Config, st state.State, dest string) ([]string, error) {
	if entries, err := os.ReadDir(dest); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("%s is not empty", dest)
	}
	if c.IsCompose() {
		return nil, exportProject(c, dest)
	}
	warnings, err := generate.Write(c, st)
	if err != nil {
		return nil, err
	}
	files := generate.FilesOf(c.HomeDir())
	data, err := os.ReadFile(files.Compose)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	// The workspace's own files.
	err = filepath.Walk(c.Root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(c.Root, path)
		if fi.IsDir() {
			if path != c.Root && skipDirs[fi.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !wsfiles.Copyable(path, fi.Mode()) {
			return nil
		}
		return copyFile(path, filepath.Join(dest, rel))
	})
	if err != nil {
		return nil, err
	}
	// rihtim's generated files and whatever else of the workspace the compose file names.
	var used []string
	doc = relativize(doc, c.Root, &used).(map[string]any)
	if err := copyUsed(c.Root, dest, used); err != nil {
		return nil, err
	}
	if home := c.HomeDir(); home != c.Root {
		// The generated files of a linked workspace (or a variant) are in a folder of their own.
		used = nil
		doc = relativize(doc, home, &used).(map[string]any)
		if err := copyUsed(home, dest, used); err != nil {
			return nil, err
		}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	head := fmt.Sprintf("# %s, exported by rihtim from %s: a plain docker compose project.\n# docker compose -f %s up -d\n", c.Project, filepath.Base(c.Root), ComposeFile)
	if err := os.WriteFile(filepath.Join(dest, ComposeFile), append([]byte(head), out...), 0o644); err != nil {
		return nil, err
	}
	return warnings, nil
}

func copyUsed(from, dest string, used []string) error {
	sort.Strings(used)
	for _, rel := range used {
		if err := copyTree(filepath.Join(from, filepath.FromSlash(rel)), filepath.Join(dest, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	return nil
}

// relativize makes the workspace's absolute paths relative (./...), noting each one.
func relativize(v any, root string, used *[]string) any {
	switch t := v.(type) {
	case string:
		if rel, ok := under(t, root); ok {
			*used = append(*used, rel)
			return "./" + rel
		}
		return t
	case map[string]any:
		for k, x := range t {
			t[k] = relativize(x, root, used)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = relativize(x, root, used)
		}
		return t
	}
	return v
}

func under(path, root string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}
	if !strings.EqualFold(filepath.Join(root, rel), filepath.Clean(path)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func copyTree(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return nil
	}
	if !fi.IsDir() {
		return copyFile(src, dst)
	}
	return filepath.Walk(src, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !wsfiles.Copyable(path, fi.Mode()) {
			return nil
		}
		return copyFile(path, filepath.Join(dst, rel))
	})
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
