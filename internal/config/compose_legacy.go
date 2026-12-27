package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// docker compose config --no-env-resolution (which env files a service reads, and what its own
// environment is) came with docker compose 2.35, but up to 2.40 its answer lacks the env files and
// has their variables under environment, as if the compose file wrote them; 5.0 is the first that
// tells them apart. Rıhtım works with 2.27 and newer: on an older docker compose the same is read
// from the compose files.
const envResolutionVersion = "5.0.0"

var composeChecked struct {
	sync.Mutex
	ok bool
}

// composeNewEnough is ComposeVersion's error, asked of docker compose until it answers that it is
// new enough. Where docker compose does not answer at all, running it says why.
var composeNewEnough = func(ctx context.Context) error {
	composeChecked.Lock()
	defer composeChecked.Unlock()
	if composeChecked.ok {
		return nil
	}
	v, err := ComposeVersion(ctx)
	if err != nil {
		if v != "" {
			return err
		}
		return nil
	}
	composeChecked.ok = true
	return nil
}

// composeKeepsEnvFiles tells whether docker compose config --no-env-resolution answers with the
// services' env files. Where docker compose does not tell its version, the flag is not used.
var composeKeepsEnvFiles = func(ctx context.Context) bool {
	v, err := ComposeVersion(ctx)
	return err == nil && !versionLess(v, envResolutionVersion)
}

// composeLookup is what docker compose expands the compose files' variables with: the shell's,
// else the project's env files (--env-file, else the folder's .env).
func composeLookup(c *Config) Lookup {
	vars := map[string]string{}
	var files []string
	if c.Compose != nil {
		for _, f := range c.Compose.EnvFiles {
			files = append(files, c.Abs(f))
		}
	}
	if len(files) == 0 {
		files = []string{filepath.Join(c.Root, EnvFile)}
	}
	for _, f := range files {
		if m, err := ReadDotenv(f); err == nil {
			for k, v := range m {
				vars[k] = v
			}
		}
	}
	for _, kv := range ComposeEnv() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			vars[k] = v
		}
	}
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// unresolvedFromFiles is docker compose config --no-env-resolution's services as far as rihtim
// reads them: each service's env_file (absolute paths, in the order compose reads them) and its
// own environment's keys, its extends followed.
func unresolvedFromFiles(sc scan, services map[string]any, lookup Lookup) map[string]any {
	type part struct {
		envFiles []any
		env      map[string]any
	}
	parts := map[string]*part{}
	docs := map[string]map[string]any{}
	read := func(path string) map[string]any {
		if d, ok := docs[path]; ok {
			return d
		}
		var doc struct {
			Services map[string]any `yaml:"services"`
		}
		if data, err := os.ReadFile(path); err == nil {
			_ = yaml.Unmarshal(data, &doc)
		}
		docs[path] = doc.Services
		return doc.Services
	}
	var collect func(p *part, path, dir, name string, depth int)
	collect = func(p *part, path, dir, name string, depth int) {
		svc := mapOf(read(path)[name])
		if svc == nil || depth > 8 {
			return
		}
		if ext, ok := svc["extends"]; ok {
			file, base := "", ""
			switch t := ext.(type) {
			case string:
				base = t
			case map[string]any:
				file, _ = t["file"].(string)
				base, _ = t["service"].(string)
			}
			baseFile, baseDir := path, dir
			if file != "" {
				file = expand(file, lookup)
				baseFile = filepath.Clean(existing(filepath.Dir(path), dir, file))
				if baseFile != filepath.Clean(path) {
					baseDir = filepath.Dir(baseFile)
				}
			}
			if base != "" {
				collect(p, baseFile, baseDir, base, depth+1)
			}
		}
		for _, f := range envFilesOf(svc["env_file"]) {
			full := joinPath(dir, expand(f.path, lookup))
			p.envFiles = append(p.envFiles, map[string]any{"path": full, "required": f.required})
		}
		switch t := svc["environment"].(type) {
		case map[string]any:
			for k, v := range t {
				p.env[expand(k, lookup)] = v
			}
		case []any:
			for _, e := range t {
				s, _ := e.(string)
				k, v, _ := strings.Cut(s, "=")
				p.env[expand(k, lookup)] = v
			}
		}
	}
	for _, path := range sc.model {
		for name := range read(path) {
			if _, ok := services[name]; !ok {
				continue
			}
			p := parts[name]
			if p == nil {
				p = &part{env: map[string]any{}}
				parts[name] = p
			}
			collect(p, path, sc.dirs[path], name, 0)
		}
	}
	out := map[string]any{}
	for name, p := range parts {
		svc := map[string]any{"environment": p.env}
		// Compose reads an env file once, where it is first named.
		seen := map[string]bool{}
		var files []any
		for _, f := range p.envFiles {
			path := f.(map[string]any)["path"].(string)
			if !seen[path] {
				seen[path] = true
				files = append(files, f)
			}
		}
		if len(files) > 0 {
			svc["env_file"] = files
		}
		out[name] = svc
	}
	return map[string]any{"services": out}
}

func expand(s string, lookup Lookup) string {
	if !strings.Contains(s, "$") {
		return s
	}
	if v, err := Interpolate(s, lookup); err == nil {
		return v
	}
	return s
}
