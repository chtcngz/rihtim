package workspaces

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
)

// Deletion is what deleting a workspace takes away (PlanDelete), shown before it is done.
type Deletion struct {
	Root    string `json:"root"`
	Name    string `json:"name"`
	Project string `json:"project"`
	// The whole folder goes: Rıhtım made it (under the workspaces folder) or only Rıhtım's own
	// files are in it (a variant). Else only Files, Rıhtım's own, go and the project stays.
	WholeFolder bool     `json:"wholeFolder"`
	Files       []string `json:"files"`
	// Another listed workspace runs the same compose project: its containers and volumes are
	// theirs too, and are kept.
	SharedWith string `json:"sharedWith,omitempty"`
	// Variants made from this workspace: they read its files, so they are deleted first.
	Variants []string `json:"variants,omitempty"`
	// The project's own folder, for a workspace linked to it: nothing in it is deleted.
	Dir string `json:"dir,omitempty"`
}

// own are the files and folders Rıhtım writes in a workspace.
var own = []string{"rihtim.yaml", "devenv.yaml", ".rihtim"}

// PlanDelete works out what deleting the workspace in root takes away, deleting nothing.
func PlanDelete(root string) (Deletion, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return Deletion{}, err
	}
	d := Deletion{Root: abs, Dir: config.LinkedDir(abs)}
	var entry *Entry
	all := List()
	for i := range all {
		if same(all[i].Root, abs) {
			entry = &all[i]
		}
	}
	if entry != nil {
		d.Name = entry.Name
	}
	if c, err := config.Load(abs); err == nil {
		d.Project = c.Project
	} else if entry != nil {
		d.Project = entry.Name
	}
	if d.Name == "" {
		d.Name = d.Project
	}
	if d.Name == "" {
		d.Name = filepath.Base(abs)
	}
	for _, e := range all {
		if same(e.Root, abs) {
			continue
		}
		if d.Project != "" && e.Base == d.Project {
			d.Variants = append(d.Variants, e.Root)
		}
		if d.Project != "" && d.SharedWith == "" && e.Name == d.Project && !e.Missing {
			d.SharedWith = e.Root
		}
	}

	entries, err := os.ReadDir(abs)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return d, err
	}
	onlyOwn := true
	for _, e := range entries {
		if !isOwn(e.Name()) {
			onlyOwn = false
		}
	}
	d.WholeFolder = len(entries) > 0 && (onlyOwn || madeHere(abs))
	if !d.WholeFolder {
		for _, e := range entries {
			if isOwn(e.Name()) {
				d.Files = append(d.Files, filepath.Join(abs, e.Name()))
			}
		}
	}
	return d, nil
}

func isOwn(name string) bool {
	for _, o := range own {
		if strings.EqualFold(name, o) {
			return true
		}
	}
	return false
}

// madeHere tells whether a folder is one of the workspaces folder's own: Rıhtım made it there (an
// import's copy, an unpacked bundle, a variant).
func madeHere(dir string) bool {
	for _, home := range []string{Home(), DefaultHome()} {
		home, err := filepath.Abs(home)
		if err != nil || home == "" {
			continue
		}
		rel, err := filepath.Rel(home, dir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		return true
	}
	return false
}

// DeleteFiles deletes a workspace's files as d says (the whole folder, or only Rıhtım's own files in
// it) and takes it off the list. Its containers and volumes are the caller's: Docker's.
func DeleteFiles(d Deletion) error {
	if len(d.Variants) > 0 {
		return fmt.Errorf("delete its variants first: %s", strings.Join(d.Variants, ", "))
	}
	if d.Root == "" || filepath.Dir(d.Root) == d.Root {
		return errors.New("no workspace folder named")
	}
	if d.WholeFolder {
		// Only a workspace's folder goes: never the workspaces folder, a home or a drive.
		if config.FileIn(d.Root) == "" && !onlyOwnLeft(d.Root) {
			return fmt.Errorf("%s is not a workspace's folder: kept", d.Root)
		}
		for _, keep := range []string{Home(), DefaultHome(), homeDir()} {
			if keep != "" && same(keep, d.Root) {
				return fmt.Errorf("%s is kept", d.Root)
			}
		}
		if err := os.RemoveAll(d.Root); err != nil {
			return err
		}
	} else {
		for _, f := range d.Files {
			if !same(filepath.Dir(f), d.Root) || !isOwn(filepath.Base(f)) {
				continue
			}
			if err := os.RemoveAll(f); err != nil {
				return err
			}
		}
	}
	return Remove(d.Root)
}

func onlyOwnLeft(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !isOwn(e.Name()) {
			return false
		}
	}
	return true
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}
