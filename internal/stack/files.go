package stack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
)

// The files a service reads from the workspace: its env files and what is bind-mounted into its
// container (imports/jasper/jasper.sh, imports/initdb/...). Text ones are edited from the app, in
// place: a file bind mount keeps pointing at the same file.

// Text files up to this size are edited in the app.
const MaxTextSize = 1 << 20

// A folder lists this many files at most.
const maxListed = 300

type File struct {
	Path string `json:"path"` // absolute
	Rel  string `json:"rel"`  // to the workspace, with slashes; the absolute path outside it
	// In its mount: the file's name, or its path under the mounted folder.
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Edited as text in the app.
	Text    bool `json:"text"`
	Missing bool `json:"missing"`
	// Written by rihtim (the gateway's merged configuration): shown, not edited.
	Generated bool `json:"generated"`
	// Out of the workspace (a path of rihtim.yaml that leads elsewhere, the original project's):
	// shown, never written.
	Outside bool `json:"outside"`
}

type Mount struct {
	// As in rihtim.yaml: ./imports/jasper/jasper.sh, or the env file's path.
	Source string `json:"source"`
	// Its path in the workspace, with slashes; the absolute path outside it.
	Rel string `json:"rel"`
	// In the container; empty for an env file and for the gateway's own files.
	Target   string `json:"target"`
	Kind     string `json:"kind"` // compose (the service's compose file), env, file, dir, static (the gateway's static configuration), generated, extends
	ReadOnly bool   `json:"readOnly"`
	// extends: the base service of the compose file.
	Base    string `json:"base,omitempty"`
	Missing bool   `json:"missing"`
	Files   []File `json:"files"`
	// Files of a big folder not listed.
	More int `json:"more"`
}

type ServiceFiles struct {
	Service string  `json:"service"`
	Mounts  []Mount `json:"mounts"`
	// Named volumes: data docker keeps, not files of the workspace (name: target).
	Volumes []string `json:"volumes"`
}

// Files are the workspace files of a service, or of the gateway.
func (s *Stack) Files(name string) (ServiceFiles, error) {
	c, _, err := s.Load()
	if err != nil {
		return ServiceFiles{}, err
	}
	return filesOf(c, name)
}

func filesOf(c *config.Config, name string) (ServiceFiles, error) {
	return filesIn(c, name, true)
}

// filesIn: walk false leaves a mounted folder's files unlisted (its kind and source are enough to
// tell whose a file is).
func filesIn(c *config.Config, name string, walk bool) (ServiceFiles, error) {
	out := ServiceFiles{Service: name}
	var volumes any
	gateway := name == c.GatewayName() && c.Gateway.Kind != config.NoGateway
	switch {
	case gateway:
		if f := c.ServiceFiles[name]; f != "" {
			out.Mounts = append(out.Mounts, mountOf(c, f, "", "compose", false, walk))
		}
		if c.Gateway.StaticFile != "" {
			out.Mounts = append(out.Mounts, mountOf(c, c.Gateway.StaticFile, "", "static", false, walk))
		}
		volumes = c.Gateway.Compose["volumes"]
	case name == c.SwitchName():
		return out, nil
	default:
		svc := c.Service(name)
		if svc == nil {
			return out, fmt.Errorf("unknown service %q", name)
		}
		out.Service = svc.Name
		if svc.File != "" {
			// The compose file it is written in.
			out.Mounts = append(out.Mounts, mountOf(c, svc.File, "", "compose", false, walk))
		}
		if svc.Extends != nil && !samePath(c.Abs(svc.Extends.File), c.Abs(svc.File)) {
			m := mountOf(c, svc.Extends.File, "", "extends", false, walk)
			m.Base = svc.Extends.Service
			out.Mounts = append(out.Mounts, m)
		}
		for _, f := range svc.EnvFiles {
			out.Mounts = append(out.Mounts, mountOf(c, f, "", "env", false, walk))
		}
		volumes = svc.Compose["volumes"]
	}
	list, _ := volumes.([]any)
	for _, v := range list {
		src, dst, ro := volumeParts(v)
		if src == "" {
			continue
		}
		if !generate.IsBindSource(src) {
			out.Volumes = append(out.Volumes, src+": "+dst)
			continue
		}
		if gateway && (dst == "/var/run/docker.sock" || strings.HasSuffix(src, "docker.sock")) {
			continue
		}
		dup := false
		for _, m := range out.Mounts {
			dup = dup || samePath(c.Abs(m.Source), c.Abs(src))
		}
		if dup {
			for i := range out.Mounts {
				if samePath(c.Abs(out.Mounts[i].Source), c.Abs(src)) {
					out.Mounts[i].Target = dst
				}
			}
			continue
		}
		out.Mounts = append(out.Mounts, mountOf(c, src, dst, "", ro, walk))
	}
	if gateway {
		files := generate.FilesOf(c.HomeDir())
		gen := files.Traefik
		if c.Gateway.Kind == config.Caddy {
			gen = files.Caddyfile
		}
		if c.Gateway.Kind != config.NoGateway {
			m := mountOf(c, gen, "", "generated", true, walk)
			m.Source = "./" + relOf(c.Root, gen)
			for i := range m.Files {
				m.Files[i].Generated = true
			}
			out.Mounts = append(out.Mounts, m)
		}
	}
	return out, nil
}

func volumeParts(v any) (src, dst string, ro bool) {
	switch t := v.(type) {
	case string:
		var mode string
		src, dst, mode = generate.SplitVolume(t)
		ro = strings.Contains(mode, "ro")
	case map[string]any:
		if t["type"] != nil && t["type"] != "bind" && t["type"] != "volume" {
			return "", "", false
		}
		src, _ = t["source"].(string)
		dst, _ = t["target"].(string)
		ro, _ = t["read_only"].(bool)
	}
	return src, dst, ro
}

func mountOf(c *config.Config, src, dst, kind string, ro, walk bool) Mount {
	abs := c.Abs(src)
	if filepath.IsAbs(src) && within(c.Root, abs) {
		// A compose workspace's model has absolute paths: shown as the workspace's.
		src = "./" + relOf(c.Root, abs)
	}
	m := Mount{Source: src, Rel: relOf(c.Root, abs), Target: dst, Kind: kind, ReadOnly: ro}
	info, err := os.Stat(abs)
	if err != nil {
		m.Missing = true
		if m.Kind == "" {
			m.Kind = "file"
		}
		m.Files = []File{{Path: abs, Rel: relOf(c.Root, abs), Name: filepath.Base(abs), Missing: true, Outside: !within(c.Root, abs)}}
		return m
	}
	if !info.IsDir() {
		if m.Kind == "" {
			m.Kind = "file"
		}
		m.Files = []File{fileOf(c.Root, abs, info)}
		return m
	}
	m.Kind = "dir"
	if !walk {
		return m
	}
	_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != abs && skippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(m.Files) >= maxListed {
			m.More++
			if m.More > 10000 {
				return filepath.SkipAll
			}
			return nil
		}
		if info, err := d.Info(); err == nil {
			f := fileOf(c.Root, p, info)
			if rel, err := filepath.Rel(abs, p); err == nil {
				f.Name = filepath.ToSlash(rel)
			}
			m.Files = append(m.Files, f)
		}
		return nil
	})
	sort.SliceStable(m.Files, func(i, j int) bool { return m.Files[i].Rel < m.Files[j].Rel })
	return m
}

func fileOf(root, path string, info fs.FileInfo) File {
	return File{Path: path, Rel: relOf(root, path), Name: filepath.Base(path), Size: info.Size(), Text: isText(path, info.Size()), Outside: !within(root, path)}
}

func relOf(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return path
}

var binaryExt = map[string]bool{
	".zip": true, ".jar": true, ".war": true, ".gz": true, ".tgz": true, ".tar": true, ".7z": true, ".rar": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true, ".pdf": true,
	".mbtiles": true, ".pbf": true, ".tif": true, ".tiff": true, ".db": true, ".sqlite": true, ".bin": true,
	".exe": true, ".dll": true, ".so": true, ".class": true, ".jks": true, ".p12": true, ".pfx": true, ".keystore": true,
	".dump": true, ".backup": true,
}

// isText: small, no NUL byte, UTF-8 at its start.
func isText(path string, size int64) bool {
	if size > MaxTextSize || binaryExt[strings.ToLower(filepath.Ext(path))] {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 8192)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	// A cut multi-byte rune at the end of the head is fine.
	for len(head) > 0 && !utf8.Valid(head) && len(head) > n-4 {
		head = head[:len(head)-1]
	}
	return utf8.Valid(head)
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// within: path is dir or under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// errOutside: the app writes only in the workspace; a file elsewhere (the original project) is left as it is.
func errOutside(path string) error {
	return fmt.Errorf("%s is out of the workspace: Rıhtım does not change it", path)
}

// writable finds the mount of a file to be written: in the workspace only.
func (s *Stack) writable(path string) (*config.Config, Mount, error) {
	c, m, err := s.owner(path)
	if err != nil {
		return nil, m, err
	}
	if !within(c.Root, filepath.Clean(path)) {
		return nil, m, errOutside(path)
	}
	return c, m, nil
}

// owner finds the mount a file of the app's choosing belongs to: only those are read and written.
func (s *Stack) owner(path string) (*config.Config, Mount, error) {
	c, _, err := s.Load()
	if err != nil {
		return nil, Mount{}, err
	}
	path = filepath.Clean(path)
	names := []string{c.GatewayName()}
	for _, svc := range c.Services {
		names = append(names, svc.Name)
	}
	for _, name := range names {
		files, err := filesIn(c, name, false)
		if err != nil {
			continue
		}
		for _, m := range files.Mounts {
			abs := c.Abs(m.Source)
			if samePath(abs, path) || (m.Kind == "dir" && within(abs, path)) {
				return c, m, nil
			}
		}
	}
	return nil, Mount{}, fmt.Errorf("%s is not a file of a service", path)
}

// ReadFile reads a service's text file.
func (s *Stack) ReadFile(path string) (string, error) {
	if _, _, err := s.owner(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !isText(path, info.Size()) {
		return "", errors.New("not a text file the app edits (binary, or over 1 MB)")
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

// WriteFile saves a service's text file in place, once it reads as its kind (env, YAML, JSON).
func (s *Stack) WriteFile(path, content string) error {
	c, m, err := s.writable(path)
	if err != nil {
		return err
	}
	if m.Kind == "generated" {
		return errors.New("rihtim writes this file: change rihtim.yaml or the project's own file instead")
	}
	if err := CheckText(path, content, m.Kind == "env"); err != nil {
		return err
	}
	if c.IsCompose() && isComposeInput(c, path) {
		// A compose file of the project: kept once docker compose reads the project with it.
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return replaceChecked(c.Root, path, old, []byte(content), false)
	}
	err = writeInPlace(path, []byte(content))
	// Only a file docker compose reads (an env file) makes the next load ask it again.
	config.ForgetModelOf(path)
	return err
}

func isComposeInput(c *config.Config, path string) bool {
	for _, f := range c.ComposeInputs {
		if samePath(f, path) {
			return true
		}
	}
	return false
}

// ReplaceFile copies another file over a service's file (a new export.zip), in place.
func (s *Stack) ReplaceFile(path, from string) error {
	_, m, err := s.writable(path)
	if err != nil {
		return err
	}
	if m.Kind == "generated" {
		return errors.New("rihtim writes this file")
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	err = writeInPlace(path, data)
	config.ForgetModelOf(path)
	return err
}

// CheckText tells whether content reads as what its file is: an env file, YAML or JSON.
func CheckText(path, content string, env bool) error {
	base := strings.ToLower(filepath.Base(path))
	switch ext := strings.ToLower(filepath.Ext(path)); {
	case env || strings.HasPrefix(base, ".env") || ext == ".env":
		if _, err := config.ParseDotenv(strings.NewReader(content)); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	case ext == ".yml" || ext == ".yaml":
		var v any
		if err := yaml.Unmarshal([]byte(content), &v); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	case ext == ".json":
		if !json.Valid([]byte(content)) {
			var v any
			err := json.Unmarshal([]byte(content), &v)
			var se *json.SyntaxError
			if errors.As(err, &se) {
				at := min(max(int(se.Offset)-1, 0), len(content))
				return fmt.Errorf("%s: line %d: %w", filepath.Base(path), 1+strings.Count(content[:at], "\n"), err)
			}
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	}
	return nil
}

// writeInPlace truncates and writes the file itself, not a new one renamed over it: a container's
// bind mount of the file sees the change.
func writeInPlace(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// A file to make for a service.
type NewFile struct {
	// dir: in a folder mounted into its container (there at once); mount: a file of the workspace
	// mounted at target (rihtim.yaml gets the volume); env: an env file (rihtim.yaml gets it).
	Kind string `json:"kind"`
	// dir: the mounted folder, as its source reads (./imports/initdb).
	Dir string `json:"dir"`
	// dir: the name under the folder (folders in it are made); mount, env: the path in the workspace.
	Path     string `json:"path"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

// CreateFile makes an empty file for a service; it gives the file's absolute path.
func (s *Stack) CreateFile(name string, nf NewFile) (string, error) {
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	files, err := filesIn(c, name, false)
	if err != nil {
		return "", err
	}
	rel := filepath.ToSlash(strings.TrimSpace(nf.Path))
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || strings.HasSuffix(rel, "/") || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", errors.New("give the file's name, a path under the folder")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "" {
			return "", fmt.Errorf("%s: a path with no .. and no empty part", rel)
		}
	}
	var abs, base string
	switch nf.Kind {
	case "dir":
		for _, m := range files.Mounts {
			if m.Kind == "dir" && m.Source == nf.Dir {
				base = c.Abs(m.Source)
			}
		}
		if base == "" {
			return "", fmt.Errorf("%s is not a folder mounted into %s", nf.Dir, name)
		}
		abs = filepath.Join(base, filepath.FromSlash(rel))
	case "mount", "env":
		base = c.Root
		abs = filepath.Join(c.Root, filepath.FromSlash(rel))
		if nf.Kind == "mount" && !strings.HasPrefix(nf.Target, "/") {
			return "", fmt.Errorf("the path in the container is absolute: /%s", strings.TrimPrefix(nf.Target, "/"))
		}
		if nf.Kind == "env" && isGenerated(c, name) {
			return "", errors.New("only a service reads env files")
		}
	default:
		return "", fmt.Errorf("unknown kind %q", nf.Kind)
	}
	if !within(base, abs) {
		return "", fmt.Errorf("%s is out of %s", rel, base)
	}
	if !within(c.Root, abs) {
		return "", errOutside(abs)
	}
	if _, err := os.Stat(abs); err == nil {
		return "", fmt.Errorf("%s is there already", relOf(c.Root, abs))
	}
	if nf.Kind != "dir" {
		for _, m := range files.Mounts {
			if nf.Kind == "mount" && m.Target == nf.Target {
				return "", fmt.Errorf("%s is mounted at %s already", m.Source, m.Target)
			}
		}
		if c.IsCompose() {
			return abs, createInCompose(c, name, nf, abs)
		}
		secs, err := sections(c, name)
		if err != nil {
			return "", err
		}
		path := strings.Split(secs[len(secs)-1].Path, ".")
		data, err := os.ReadFile(c.File)
		if err != nil {
			return "", err
		}
		list, item := []string{"compose", "volumes"}, "./"+rel+":"+nf.Target
		if nf.ReadOnly {
			item += ":ro"
		}
		if nf.Kind == "env" {
			list, item = []string{"env_files"}, "./"+rel
		}
		out, err := config.AppendItem(data, path, list, item)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(abs, nil, 0o644); err != nil {
			return "", err
		}
		if _, err := config.Parse(out, c.Root, c.Vars); err != nil {
			os.Remove(abs)
			return "", err
		}
		if err := os.WriteFile(c.File, out, 0o644); err != nil {
			os.Remove(abs)
			return "", err
		}
		return abs, nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	return abs, f.Close()
}

// createInCompose makes a new file of a compose workspace's service and names it in the compose
// file the service is written in: a mount (volumes) or an env file (env_file), its path as that
// file reads paths. The compose file is kept once docker compose reads the project with it.
func createInCompose(c *config.Config, name string, nf NewFile, abs string) error {
	file := c.ServiceFiles[name]
	if file == "" {
		return fmt.Errorf("%s: its compose file is not known; add the file there by hand", name)
	}
	if !within(c.Root, file) {
		return errOutside(file)
	}
	base := c.ComposeDirs[file]
	if base == "" {
		base = c.Root
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return err
	}
	ref := filepath.ToSlash(rel)
	if !strings.HasPrefix(ref, "../") {
		ref = "./" + ref
	}
	key, item := "volumes", ref+":"+nf.Target
	if nf.ReadOnly {
		item += ":ro"
	}
	if nf.Kind == "env" {
		key, item = "env_file", ref
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	out, err := config.AppendServiceItem(data, name, key, item)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(abs, nil, 0o644); err != nil {
		return err
	}
	if err := replaceChecked(c.Root, file, data, out, false); err != nil {
		os.Remove(abs)
		return err
	}
	return nil
}
