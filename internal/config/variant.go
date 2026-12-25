package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Variant is a workspace made from another one, its base: a rihtim.yaml with base: in it. The
// services, files, gateway and everything else are the base's, read afresh each time (a change in
// the base is in every variant); the variant has its own compose project (its own containers and
// volumes), its own state (profiles, environment, refs: .rihtim next to its rihtim.yaml) and the
// images it gives instead of the base's.
type Variant struct {
	// The base workspace's folder; relative to the variant's.
	Base    string `yaml:"base"`
	Project string `yaml:"project"`
	// service -> image, instead of the base's (image services only: a built one builds its own).
	Images map[string]string `yaml:"images,omitempty"`
}

// ReadVariant reads a variant's rihtim.yaml; ok is false when the file is not one (no base:).
func ReadVariant(data []byte) (v Variant, ok bool, err error) {
	var probe struct {
		Base string `yaml:"base"`
	}
	if yaml.Unmarshal(data, &probe) != nil || strings.TrimSpace(probe.Base) == "" {
		return v, false, nil
	}
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&v); err != nil {
		return v, true, fmt.Errorf("%s (a variant: base, project, images): %w", FileName, err)
	}
	return v, true, nil
}

// WriteVariant writes a variant's rihtim.yaml into dir.
func WriteVariant(dir string, v Variant) error {
	var b strings.Builder
	b.WriteString("# A workspace made from another, its base: services, files and gateway are the base's, read afresh\n")
	b.WriteString("# each time. This one has its own project (containers, volumes), its own profiles and\n")
	b.WriteString("# environment (.rihtim/state.json), and the images below instead of the base's.\n")
	fmt.Fprintf(&b, "base: %s\n", yamlString(v.Base))
	fmt.Fprintf(&b, "project: %s\n", v.Project)
	if len(v.Images) > 0 {
		b.WriteString("images:\n")
		names := make([]string, 0, len(v.Images))
		for n := range v.Images {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(&b, "  %s: %s\n", n, yamlString(v.Images[n]))
		}
	}
	return os.WriteFile(filepath.Join(dir, FileName), []byte(b.String()), 0o644)
}

func yamlString(s string) string {
	out, _ := yaml.Marshal(s)
	return strings.TrimSpace(string(out))
}

// ParseVariant reads a variant's rihtim.yaml as given (not yet saved) for the folder root.
func ParseVariant(root string, data []byte) (*Config, error) {
	v, ok, err := ReadVariant(data)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s: not a variant (no base:)", FileName)
	}
	return loadVariant(root, v, 0)
}

// loadVariant reads the base and makes it the variant's.
func loadVariant(root string, v Variant, depth int) (*Config, error) {
	if depth > 4 {
		return nil, fmt.Errorf("%s: a variant's base is a variant of a variant… (too deep, or a loop)", root)
	}
	base := v.Base
	if !filepath.IsAbs(base) {
		base = filepath.Join(root, base)
	}
	base = filepath.Clean(base)
	if strings.EqualFold(base, filepath.Clean(root)) {
		return nil, fmt.Errorf("%s: a variant cannot be its own base", root)
	}
	c, err := load(base, depth+1)
	if err != nil {
		return nil, fmt.Errorf("the base workspace %s: %w", base, err)
	}
	if !nameRe.MatchString(v.Project) {
		return nil, fmt.Errorf("%s: project %q must be lower case letters, digits, - and _", root, v.Project)
	}
	if v.Project == c.Project {
		return nil, fmt.Errorf("%s: project %q is the base's: this workspace needs a name of its own", root, v.Project)
	}
	c.BaseProject = c.Project
	c.Project = v.Project
	c.Home = root
	c.Base = c.FileDir()
	c.VariantFile = filepath.Join(root, FileName)
	for name, image := range v.Images {
		s := c.Service(name)
		if s == nil {
			return nil, fmt.Errorf("%s: images.%s: the base has no such service", root, name)
		}
		if s.Build != nil {
			return nil, fmt.Errorf("%s: images.%s: it is built from source, not pulled", root, name)
		}
		if strings.TrimSpace(image) != "" {
			s.BaseImage = s.Image
			s.Image = strings.TrimSpace(image)
		}
	}
	return c, nil
}
