package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Extends is a service's compose base, as compose's extends: a service of a compose file of the
// workspace. It is read again each time rihtim.yaml is, so a change to the base reaches every
// service built on it: its image (if the service has none), env files and environment go under the
// service's own, and the rest of it under compose.
type Extends struct {
	// A compose file, a path of the workspace.
	File    string `yaml:"file"`
	Service string `yaml:"service"`
}

// Compose keys a base does not pass on: they name other containers.
var notInherited = map[string]bool{"links": true, "volumes_from": true, "container_name": true, "profiles": true, "extends": true}

func (c *Config) resolveExtends(lookup Lookup) error {
	var errs []string
	for _, s := range c.Services {
		if s.Extends == nil {
			continue
		}
		if s.Extends.File == "" || s.Extends.Service == "" {
			errs = append(errs, fmt.Sprintf("services.%s.extends: needs file and service", s.Name))
			continue
		}
		base, err := c.composeService(c.Abs(s.Extends.File), s.Extends.Service, lookup, 0)
		if err == nil {
			err = s.applyBase(base, lookup)
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("services.%s.extends: %v", s.Name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s:\n  %s", filepath.Base(c.File), strings.Join(errs, "\n  "))
	}
	return nil
}

// composeService reads a service of a compose file, its own extends followed, its values expanded
// and its relative paths made the workspace's.
func (c *Config) composeService(path, name string, lookup Lookup, depth int) (map[string]any, error) {
	if depth > 5 {
		return nil, errors.New("extends goes too deep (a loop?)")
	}
	rel := c.relPath(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, errors.Unwrap(err))
	}
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	svc, ok := doc.Services[name]
	if !ok {
		return nil, fmt.Errorf("%s has no service %s", rel, name)
	}
	if svc == nil {
		svc = map[string]any{}
	}
	expanded, err := interpolateValue(svc, lookup)
	if err != nil {
		return nil, fmt.Errorf("%s: services.%s: %w", rel, name, err)
	}
	svc = expanded.(map[string]any)
	dir := filepath.Dir(path)
	c.rebase(svc, dir)
	if ext, ok := svc["extends"]; ok {
		delete(svc, "extends")
		file, base := "", ""
		switch t := ext.(type) {
		case string:
			base = t
		case map[string]any:
			file, _ = t["file"].(string)
			base, _ = t["service"].(string)
		}
		parentPath := path
		if file != "" {
			parentPath = c.pathFrom(dir, file)
		}
		parent, err := c.composeService(parentPath, base, lookup, depth+1)
		if err != nil {
			return nil, err
		}
		mergeCompose(parent, svc)
		svc = parent
	}
	return svc, nil
}

// applyBase puts a base under the service.
func (s *Service) applyBase(base map[string]any, lookup Lookup) error {
	if s.Image == "" && s.Build == nil {
		if img, ok := base["image"].(string); ok {
			s.Image = img
		} else if _, built := base["build"]; built {
			return fmt.Errorf("%s is built (build): give the service an image or a build of its own", s.Extends.Service)
		}
	}
	var files []string
	seen := map[string]bool{}
	for _, f := range append(envFileList(base["env_file"]), s.EnvFiles...) {
		if !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	s.EnvFiles = files
	s.baseEnv = envPairs(base["environment"], lookup)

	rest := map[string]any{}
	for k, v := range base {
		switch k {
		case "image", "build", "env_file", "environment":
			continue
		}
		if !notInherited[k] && !strings.HasPrefix(k, "x-") {
			rest[k] = v
		}
	}
	if s.Compose != nil {
		if l, ok := rest["labels"]; ok {
			if own, ok := s.Compose["labels"]; ok {
				rest["labels"], s.Compose["labels"] = labelMap(l), labelMap(own)
			}
		}
		mergeCompose(rest, s.Compose)
	}
	if len(rest) > 0 {
		s.Compose = rest
	}
	return nil
}

// rebase makes a compose service's relative paths (env files, bind mounts, build context) the
// workspace's. They are relative to the compose file's folder, as compose takes a base's; one found
// only from the workspace's folder is taken from there, as some projects write them.
func (c *Config) rebase(svc map[string]any, dir string) {
	switch t := svc["env_file"].(type) {
	case string:
		svc["env_file"] = c.relPath(c.pathFrom(dir, t))
	case []any:
		for i, e := range t {
			switch f := e.(type) {
			case string:
				t[i] = c.relPath(c.pathFrom(dir, f))
			case map[string]any:
				if p, ok := f["path"].(string); ok {
					f["path"] = c.relPath(c.pathFrom(dir, p))
				}
			}
		}
	}
	if vols, ok := svc["volumes"].([]any); ok {
		for i, v := range vols {
			switch t := v.(type) {
			case string:
				src, rest, found := strings.Cut(t, ":")
				// A drive letter: C:\x:/y.
				if found && len(src) == 1 && len(rest) > 0 && (rest[0] == '\\' || rest[0] == '/') {
					if j := strings.Index(rest[1:], ":"); j >= 0 {
						src, rest = src+":"+rest[:j+1], rest[j+2:]
					}
				}
				if found && isPathSource(src) {
					vols[i] = c.relPath(c.pathFrom(dir, src)) + ":" + rest
				}
			case map[string]any:
				if src, ok := t["source"].(string); ok && isPathSource(src) {
					t["source"] = c.relPath(c.pathFrom(dir, src))
				}
			}
		}
	}
	switch t := svc["build"].(type) {
	case string:
		svc["build"] = c.relPath(c.pathFrom(dir, t))
	case map[string]any:
		if ctx, ok := t["context"].(string); ok {
			t["context"] = c.relPath(c.pathFrom(dir, ctx))
		}
	}
}

// pathFrom resolves a path of a compose file in dir: there, else from the workspace's folder if it
// is only there.
func (c *Config) pathFrom(dir, p string) string {
	if strings.HasPrefix(p, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	if filepath.IsAbs(p) || (len(p) > 1 && p[1] == ':') {
		return filepath.Clean(p)
	}
	here := filepath.Join(dir, filepath.FromSlash(p))
	if _, err := os.Stat(here); err != nil {
		if fromRoot := filepath.Join(c.Root, filepath.FromSlash(p)); fromRoot != here {
			if _, err := os.Stat(fromRoot); err == nil {
				return fromRoot
			}
		}
	}
	return here
}

// relPath names a path the way rihtim.yaml does: ./x inside the workspace, absolute outside it.
func (c *Config) relPath(path string) string {
	rel, err := filepath.Rel(c.Root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(path)
	}
	if rel == "." {
		return "."
	}
	return "./" + filepath.ToSlash(rel)
}

// isPathSource tells a bind mount's source from a named volume's name.
func isPathSource(src string) bool {
	return strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") || strings.ContainsAny(src, `/\`)
}

func envFileList(v any) []string {
	var out []string
	switch t := v.(type) {
	case string:
		out = append(out, t)
	case []any:
		for _, e := range t {
			switch f := e.(type) {
			case string:
				out = append(out, f)
			case map[string]any:
				if p, ok := f["path"].(string); ok {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// envPairs reads a compose environment: a mapping, or KEY=value lines; a KEY alone takes the
// value of rihtim.yaml's variables, as compose takes the shell's.
func envPairs(v any, lookup Lookup) Pairs {
	var out Pairs
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if t[k] == nil {
				if val, ok := lookup(k); ok {
					out = append(out, Pair{Key: k, Value: val})
				}
				continue
			}
			out = append(out, Pair{Key: k, Value: fmt.Sprint(t[k])})
		}
	case []any:
		for _, e := range t {
			k, val, ok := strings.Cut(fmt.Sprint(e), "=")
			if !ok {
				if val, found := lookup(k); found {
					out = append(out, Pair{Key: k, Value: val})
				}
				continue
			}
			out = append(out, Pair{Key: k, Value: val})
		}
	}
	return out
}

// labelMap makes compose labels a mapping: they are given either way.
func labelMap(v any) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	m := map[string]any{}
	for _, e := range list {
		k, val, _ := strings.Cut(fmt.Sprint(e), "=")
		m[k] = val
	}
	return m
}

// mergeCompose puts over onto into as compose merges a service over its base: mappings key by key,
// sequences joined without repeats, anything else replaced.
func mergeCompose(into, over map[string]any) {
	for k, v := range over {
		switch ov := v.(type) {
		case map[string]any:
			if iv, ok := into[k].(map[string]any); ok {
				mergeCompose(iv, ov)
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

// interpolateValue expands ${VAR} in every string of a value read from YAML (not in keys).
func interpolateValue(v any, lookup Lookup) (any, error) {
	switch t := v.(type) {
	case string:
		if !strings.Contains(t, "$") {
			return t, nil
		}
		return Interpolate(t, lookup)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			e, err := interpolateValue(x, lookup)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = e
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			e, err := interpolateValue(x, lookup)
			if err != nil {
				return nil, err
			}
			out[i] = e
		}
		return out, nil
	}
	return v, nil
}
