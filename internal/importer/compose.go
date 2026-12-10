package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// loader reads compose files as docker compose would: YAML anchors and merge keys resolved, include
// followed, a service given again in a later file merged over the earlier one, extends applied.
type loader struct {
	projectDir string
	order      []string
	services   map[string]map[string]any
	// Per service: the file it came from (relative to the project) and the directory its relative
	// paths are relative to (the project's, or an included file's own).
	file     map[string]string
	base     map[string]string
	volumes  map[string]any
	networks map[string]any
	name     string
	warnings []string
	seen     map[string]bool
	// A service's extends, kept (rihtim reads the base each time): the base's file (absolute) and
	// name; the service with its base merged, for what the import works out (its image, say); and
	// the services other services of the files read are built on.
	extends map[string]extRef
	merged  map[string]map[string]any
	bases   map[string]bool
}

type extRef struct{ file, service string }

func newLoader(projectDir string) *loader {
	return &loader{projectDir: projectDir, services: map[string]map[string]any{}, file: map[string]string{},
		base: map[string]string{}, volumes: map[string]any{}, networks: map[string]any{}, seen: map[string]bool{},
		extends: map[string]extRef{}, merged: map[string]map[string]any{}, bases: map[string]bool{}}
}

func (l *loader) warn(format string, args ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

// load reads a compose file; base is what its relative paths are relative to.
func (l *loader) load(path, base string, depth int) error {
	path = filepath.Clean(path)
	if l.seen[path] || depth > 8 {
		return nil
	}
	l.seen[path] = true
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%s: %w", l.rel(path), err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("%s: not a compose file", l.rel(path))
	}
	top := doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		key, val := top.Content[i].Value, top.Content[i+1]
		switch key {
		case "name":
			if l.name == "" {
				l.name = val.Value
			}
		case "include":
			var includes []any
			if err := val.Decode(&includes); err != nil {
				return fmt.Errorf("%s: include: %w", l.rel(path), err)
			}
			for _, inc := range includes {
				var paths []string
				switch t := inc.(type) {
				case string:
					paths = []string{t}
				case map[string]any:
					switch p := t["path"].(type) {
					case string:
						paths = []string{p}
					case []any:
						for _, x := range p {
							paths = append(paths, fmt.Sprint(x))
						}
					}
				}
				for _, p := range paths {
					full := resolve(filepath.Dir(path), p)
					// An included file's relative paths are its own directory's.
					if err := l.load(full, filepath.Dir(full), depth+1); err != nil {
						return err
					}
				}
			}
		case "services":
			if val.Kind != yaml.MappingNode {
				return fmt.Errorf("%s: services is not a mapping", l.rel(path))
			}
			for j := 0; j+1 < len(val.Content); j += 2 {
				name := val.Content[j].Value
				var svc map[string]any
				if err := val.Content[j+1].Decode(&svc); err != nil {
					return fmt.Errorf("%s: services.%s: %w", l.rel(path), name, err)
				}
				if svc == nil {
					svc = map[string]any{}
				}
				if old, ok := l.services[name]; ok {
					l.warn("%s: %s is also in %s; merged over it, as compose does", l.rel(path), name, l.file[name])
					mergeService(old, svc)
					continue
				}
				l.order = append(l.order, name)
				l.services[name] = svc
				l.file[name] = l.rel(path)
				l.base[name] = base
			}
		case "volumes", "networks":
			var m map[string]any
			if err := val.Decode(&m); err == nil {
				for k, v := range m {
					if key == "volumes" {
						l.volumes[k] = v
					} else {
						l.networks[k] = v
					}
				}
			}
		case "configs", "secrets":
			l.warn("%s: top-level %s are not carried over; mount the files as volumes instead", l.rel(path), key)
		}
	}
	return nil
}

// applyExtends works out each service's base: kept as a reference (extends), and merged under a
// copy of the service for what the import works out from it.
func (l *loader) applyExtends() {
	for _, name := range l.order {
		ext, ok := l.services[name]["extends"]
		if !ok {
			continue
		}
		ref := extRef{file: filepath.Join(l.projectDir, filepath.FromSlash(l.file[name]))}
		switch t := ext.(type) {
		case string:
			ref.service = t
		case map[string]any:
			ref.service, _ = t["service"].(string)
			if f, _ := t["file"].(string); f != "" {
				ref.file = resolve(l.base[name], f)
			}
		}
		l.extends[name] = ref
		if l.seen[filepath.Clean(ref.file)] {
			l.bases[ref.service] = true
		}
		cur := deepCopy(l.services[name]).(map[string]any)
		for depth := 0; depth < 5; depth++ {
			svc := cur
			ext, ok := svc["extends"]
			if !ok {
				break
			}
			delete(svc, "extends")
			var baseName, file string
			switch t := ext.(type) {
			case string:
				baseName = t
			case map[string]any:
				baseName, _ = t["service"].(string)
				file, _ = t["file"].(string)
			}
			var base map[string]any
			if file == "" {
				base = l.services[baseName]
			} else {
				other := newLoader(l.projectDir)
				if err := other.load(resolve(l.base[name], file), l.base[name], 0); err == nil {
					base = other.services[baseName]
				}
			}
			if base == nil {
				l.warn("%s: extends %s, which is not found; left out", name, baseName)
				break
			}
			merged := deepCopy(base).(map[string]any)
			mergeService(merged, svc)
			cur = merged
		}
		l.merged[name] = cur
	}
	for name := range l.extends {
		delete(l.services[name], "extends")
	}
}

// mergedOf is a service with its base merged under it.
func (l *loader) mergedOf(name string) map[string]any {
	if m, ok := l.merged[name]; ok {
		return m
	}
	return l.services[name]
}

// template tells a service that is only a base of others': no image, no build of its own.
func (l *loader) template(name string) bool {
	m := l.mergedOf(name)
	_, img := m["image"]
	_, build := m["build"]
	return l.bases[name] && !img && !build
}

// mergeService puts over onto into as compose merges files: mappings key by key, sequences joined
// without repeats, anything else replaced.
func mergeService(into, over map[string]any) {
	for k, v := range over {
		switch ov := v.(type) {
		case map[string]any:
			if iv, ok := into[k].(map[string]any); ok {
				mergeService(iv, ov)
				continue
			}
		case []any:
			if iv, ok := into[k].([]any); ok && k != "command" && k != "entrypoint" {
				seen := map[string]bool{}
				for _, x := range iv {
					seen[fmt.Sprint(x)] = true
				}
				for _, x := range ov {
					if !seen[fmt.Sprint(x)] {
						iv = append(iv, x)
					}
				}
				into[k] = iv
				continue
			}
		}
		into[k] = v
	}
}

func (l *loader) rel(path string) string {
	if r, err := filepath.Rel(l.projectDir, path); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(path)
}

func resolve(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, filepath.FromSlash(p))
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = deepCopy(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = deepCopy(x)
		}
		return out
	default:
		return v
	}
}
