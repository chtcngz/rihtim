// Package bundle moves workspaces between machines and tools: a workspace exported as a zip
// (rihtim.yaml with every file it uses, .env left out unless asked) that another developer imports
// as it is, and a workspace exported as a plain docker compose project that runs without rihtim.
package bundle

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	wsfiles "github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/state"
)

// ManifestName is the zip's description of itself.
const ManifestName = "rihtim-bundle.json"

type Manifest struct {
	Project  string    `json:"project"`
	Created  time.Time `json:"created"`
	Version  string    `json:"version"`
	WithEnv  bool      `json:"withEnv"`
	Files    int       `json:"files"`
	Excluded []string  `json:"excluded"`
}

// Folders a bundle leaves out: rihtim's own, version control, dependencies and build output.
var skipDirs = map[string]bool{".rihtim": true, ".dev": true, ".git": true, "node_modules": true, ".idea": true,
	".vscode": true, "target": true, "__pycache__": true, ".venv": true, ".gradle": true}

var secretKey = regexp.MustCompile(`(?i)(pass|secret|token|key|credential)`)

// ExportZip writes the workspace at root into a zip at dest. .env is left out unless withEnv; a
// .env.example is put in its place when the workspace has none, with values of keys that look
// secret emptied.
func ExportZip(root, dest, version string, withEnv bool) (Manifest, error) {
	c, err := config.Load(root)
	if err != nil {
		return Manifest{}, err
	}
	dest, _ = filepath.Abs(dest)
	m := Manifest{Project: c.Project, Created: time.Now().UTC(), Version: version, WithEnv: withEnv}
	f, err := os.Create(dest)
	if err != nil {
		return m, err
	}
	zw := zip.NewWriter(f)
	fail := func(err error) (Manifest, error) {
		zw.Close()
		f.Close()
		os.Remove(dest)
		return m, err
	}
	hasExample := false
	if linked := config.LinkedDir(root); linked != "" {
		// The project's files are in its own folder; rihtim.yaml goes in as a workspace that has
		// them next to it.
		data, err := os.ReadFile(c.File)
		if err == nil {
			data, err = config.Unlinked(data)
		}
		if err == nil {
			err = addBytes(zw, config.FileName, data)
		}
		if err != nil {
			return fail(err)
		}
		m.Files++
		root = linked
	}
	err = filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if fi.IsDir() {
			if path != root && skipDirs[fi.Name()] {
				m.Excluded = append(m.Excluded, rel+"/")
				return filepath.SkipDir
			}
			return nil
		}
		if root != c.HomeDir() && !c.IsVariant() && rel == config.FileName {
			return nil // another workspace's, written above
		}
		if strings.EqualFold(path, dest) || !wsfiles.Copyable(path, fi.Mode()) {
			return nil
		}
		if rel == config.EnvFile && !withEnv {
			m.Excluded = append(m.Excluded, rel)
			return nil
		}
		if rel == config.EnvExample {
			hasExample = true
		}
		m.Files++
		return addFile(zw, path, rel, fi)
	})
	if err != nil {
		return fail(err)
	}
	if !hasExample {
		if example, ok := exampleOf(filepath.Join(root, config.EnvFile)); ok {
			if err := addBytes(zw, config.EnvExample, example); err != nil {
				return fail(err)
			}
			m.Files++
		}
	}
	data, _ := json.MarshalIndent(m, "", "  ")
	if err := addBytes(zw, ManifestName, data); err != nil {
		return fail(err)
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return m, err
	}
	return m, f.Close()
}

// exampleOf is .env with the values of keys that look secret emptied.
func exampleOf(envPath string) ([]byte, bool) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return nil, false
	}
	var out strings.Builder
	out.WriteString("# The workspace's .env, its secret-looking values emptied: copy to .env and fill them in.\n")
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if k, _, ok := strings.Cut(t, "="); ok && !strings.HasPrefix(t, "#") && secretKey.MatchString(k) {
			line = strings.TrimSpace(k) + "="
		}
		out.WriteString(line + "\n")
	}
	return []byte(strings.TrimRight(out.String(), "\n") + "\n"), true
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
// project has in Docker (state.Fresh). Returns the manifest when it is a rihtim bundle.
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
			manifest = &Manifest{}
			_ = json.Unmarshal(data, manifest)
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

// ComposeFile is the name of the compose file an exported folder runs with.
const ComposeFile = "rihtim-compose.yaml"

// ExportCompose writes the workspace into dest as a docker compose project that needs no rihtim:
// the workspace's files, the generated compose file with every path made relative, the gateway's
// configuration and the switch. docker compose -f rihtim-compose.yaml up -d runs it.
func ExportCompose(c *config.Config, st state.State, dest string) ([]string, error) {
	if entries, err := os.ReadDir(dest); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("%s is not empty", dest)
	}
	warnings, err := generate.Write(c, st)
	if err != nil {
		return nil, err
	}
	files := generate.FilesOf(c.HomeDir())
	var data []byte
	if c.IsCompose() {
		// The project's files with rihtim's override merged over them, as compose runs them.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		data, err = c.Merged(ctx, files.Override)
	} else {
		data, err = os.ReadFile(files.Compose)
	}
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
