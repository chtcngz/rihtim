package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// A linked workspace is a compose project opened where it is: rihtim.yaml and everything else Rıhtım
// writes (.rihtim) are in a folder of Rıhtım's own, and compose.dir names the project's folder.
// Nothing of the project is copied and nothing of Rıhtım's is put into it; an edit in the app goes to
// the project's own files. Config.Root is then the project's folder, HomeDir and FileDir Rıhtım's.

// LinkedDir is the project folder the workspace at root is linked to; "" when it is not a linked one.
func LinkedDir(root string) string {
	data, err := os.ReadFile(filepath.Join(root, FileName))
	if err != nil {
		return ""
	}
	return linkedDir(data)
}

func linkedDir(data []byte) string {
	// Most are not: told without reading the YAML. compose is a key of the file's top mapping.
	if !bytes.Contains(data, []byte("dir:")) || !bytes.HasPrefix(data, []byte("compose:")) && !bytes.Contains(data, []byte("\ncompose:")) {
		return ""
	}
	var probe struct {
		Compose struct {
			Dir string `yaml:"dir"`
		} `yaml:"compose"`
	}
	if yaml.Unmarshal(data, &probe) != nil || strings.TrimSpace(probe.Compose.Dir) == "" {
		return ""
	}
	// The value is expanded like every other of rihtim.yaml; the project's .env, which is in the
	// folder it names, cannot have a part in it.
	vars := Vars(nil, os.Environ())
	dir, err := Interpolate(probe.Compose.Dir, func(n string) (string, bool) { v, ok := vars[n]; return v, ok })
	if err != nil {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(dir))
}

// ProjectDir is the folder the project's own files (the compose files, .env) of the workspace at
// root are in: root, but for a linked workspace.
func ProjectDir(root string) string {
	if dir := LinkedDir(root); dir != "" {
		return dir
	}
	return root
}

func projectDir(root string, data []byte) string {
	if dir := linkedDir(data); dir != "" {
		return dir
	}
	return root
}

// Unlink takes compose.dir out of a rihtim.yaml (its top mapping): for a copy that has the project's
// files next to it.
func Unlink(top *yaml.Node) {
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value != "compose" || top.Content[i+1].Kind != yaml.MappingNode {
			continue
		}
		c := top.Content[i+1]
		for j := 0; j+1 < len(c.Content); j += 2 {
			if c.Content[j].Value == "dir" {
				c.Content = append(c.Content[:j:j], c.Content[j+2:]...)
				return
			}
		}
	}
}

// Unlinked is a rihtim.yaml without its compose.dir.
func Unlinked(data []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return data, nil
	}
	Unlink(doc.Content[0])
	return yaml.Marshal(&doc)
}
