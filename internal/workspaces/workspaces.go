// Package workspaces keeps the list of the developer's workspaces, shared by the CLI and the
// desktop app: one file in the user's config folder (rihtim/workspaces.json).
package workspaces

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/files"
)

type Entry struct {
	Name   string    `json:"name"`
	Root   string    `json:"root"`
	Added  time.Time `json:"added"`
	Opened time.Time `json:"opened,omitempty"`
	// Not there any more (moved, deleted): listed until removed.
	Missing bool `json:"missing,omitempty"`
	// A variant's base project.
	Base string `json:"base,omitempty"`
	// The project's own folder, for a workspace linked to it (config.LinkedDir).
	Dir string `json:"dir,omitempty"`
}

var mu sync.Mutex

// Path of the list.
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "workspaces.json")
}

// The folder new workspaces are made in: an import copies a project there, a bundle is unpacked
// there. The developer picks it (SetHome); Documents\Rihtim by default. RIHTIM_WORKSPACES overrides it.

// DefaultHome is Documents/Rihtim: the user's Documents folder, wherever Windows keeps it.
func DefaultHome() string {
	return filepath.Join(documentsDir(), "Rihtim")
}

type settings struct {
	WorkspacesDir string `json:"workspaces_dir,omitempty"`
}

func settingsPath() string {
	if p := Path(); p != "" {
		return filepath.Join(filepath.Dir(p), "settings.json")
	}
	return ""
}

func readSettings() settings {
	var s settings
	if data, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

// Home is the folder new workspaces are made in.
func Home() string {
	if dir := os.Getenv("RIHTIM_WORKSPACES"); dir != "" {
		return dir
	}
	if dir := readSettings().WorkspacesDir; dir != "" {
		return dir
	}
	return DefaultHome()
}

// SetHome keeps the folder new workspaces are made in; empty: back to the default. The workspaces
// already made stay where they are.
func SetHome(dir string) error {
	mu.Lock()
	defer mu.Unlock()
	s := readSettings()
	s.WorkspacesDir = ""
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return err
		}
		s.WorkspacesDir = abs
	}
	path := settingsPath()
	if path == "" {
		return errors.New("no user config folder")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	return files.Replace(path, append(data, '\n'), 0o644)
}

// Synced tells whether a folder is under a cloud-synced one (OneDrive, Dropbox, iCloud): the sync
// can lock or offload files a container has mounted.
func Synced(dir string) bool {
	l := strings.ToLower(filepath.ToSlash(dir))
	for _, s := range []string{"/onedrive", "/dropbox/", "/icloud", "/google drive/", "/mobile documents/"} {
		if strings.Contains(l+"/", s) {
			return true
		}
	}
	return false
}

// FreeFolder is a folder under parent named after name that does not exist yet: name, name-2...
func FreeFolder(parent, name string) string {
	for i := 1; ; i++ {
		dir := filepath.Join(parent, name)
		if i > 1 {
			dir = fmt.Sprintf("%s-%d", dir, i)
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return dir
		}
	}
}

func load() []Entry {
	var list []Entry
	if data, err := os.ReadFile(Path()); err == nil {
		_ = json.Unmarshal(data, &list)
	}
	return list
}

func save(list []Entry) error {
	path := Path()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(list, "", "  ")
	return files.Replace(path, data, 0o644)
}

// List is every workspace, the last opened first.
func List() []Entry {
	mu.Lock()
	defer mu.Unlock()
	list := load()
	for i := range list {
		list[i].Missing = config.FileIn(list[i].Root) == ""
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i].Opened, list[j].Opened
		if a.IsZero() {
			a = list[i].Added
		}
		if b.IsZero() {
			b = list[j].Added
		}
		return a.After(b)
	})
	return list
}

// Add lists a workspace (again: its name is updated), and marks it opened when opened is set.
func Add(name, root string, opened bool) error {
	mu.Lock()
	defer mu.Unlock()
	root, _ = filepath.Abs(root)
	base := ""
	c, err := config.Load(root)
	if err == nil {
		base = c.BaseProject
	}
	if name == "" {
		name = filepath.Base(root)
		if err == nil {
			name = c.Project
		}
	}
	list := load()
	now := time.Now()
	for i := range list {
		if same(list[i].Root, root) {
			list[i].Name = name
			list[i].Base = base
			list[i].Dir = config.LinkedDir(root)
			if opened {
				list[i].Opened = now
			}
			return save(list)
		}
	}
	e := Entry{Name: name, Root: root, Added: now, Base: base, Dir: config.LinkedDir(root)}
	if opened {
		e.Opened = now
	}
	return save(append(list, e))
}

// Remove takes a workspace off the list; its folder is left as it is.
func Remove(root string) error {
	mu.Lock()
	defer mu.Unlock()
	list := load()
	out := list[:0]
	for _, e := range list {
		if !same(e.Root, root) {
			out = append(out, e)
		}
	}
	return save(out)
}

// Resolve is the folder of a listed workspace by its name, "" if none has it.
func Resolve(name string) string {
	for _, e := range List() {
		if e.Name == name && !e.Missing {
			return e.Root
		}
	}
	return ""
}

// LinkedTo is the workspace linked to the project folder dir, "" if there is none: a listed one, or
// one taken off the list whose folder is still under the workspaces folder.
func LinkedTo(dir string) string {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	seen := map[string]bool{}
	is := func(root string) bool {
		if seen[root] {
			return false
		}
		seen[root] = true
		linked := config.LinkedDir(root)
		return linked != "" && same(linked, dir)
	}
	for _, e := range List() {
		if e.Dir != "" && is(e.Root) {
			return e.Root
		}
	}
	entries, _ := os.ReadDir(Home())
	for _, e := range entries {
		if root := filepath.Join(Home(), e.Name()); is(root) {
			return root
		}
	}
	return ""
}

func same(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
