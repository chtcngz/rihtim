package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// The project as docker compose reads it here is changed for a server: what is mounted from this
// computer comes from the copy there, and published ports open on the server itself only (Rıhtım brings
// them here). Images are still built from the files here: docker sends them.

// Workspace is what the change has to know.
type Workspace struct {
	Root   string   // its folder here
	Back   []string // folders in it that containers write and Rıhtım reads
	Base   string   // its folder there
	Socket string   // Docker's own there
}

// The parts of a computer that a container asks of the one it runs on.
var systemPaths = []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/var/log", "/var/lib/docker", "/etc", "/usr", "/lib", "/lib64", "/boot"}

func ofSystem(p string) bool {
	if p == "/" {
		return true
	}
	return slices.ContainsFunc(systemPaths, func(s string) bool { return p == s || strings.HasPrefix(p, s+"/") })
}

func within(dir, p string) (string, bool) {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// place is where p of this computer is there; the item is nil when it is the server's own.
func (w Workspace) place(p string) (string, *Item, error) {
	slashed := strings.ReplaceAll(p, `\`, "/")
	if runtime.GOOS != "windows" {
		slashed = p
	}
	if strings.HasSuffix(slashed, "/docker.sock") {
		if w.Socket != "" {
			return w.Socket, nil, nil
		}
		return "/var/run/docker.sock", nil, nil
	}
	rel, inside := within(w.Root, p)
	if !inside {
		// On Windows a path without a drive was always the engine's computer's.
		if ofSystem(slashed) || runtime.GOOS == "windows" && strings.HasPrefix(slashed, "/") && !strings.HasPrefix(slashed, "//") {
			return p, nil, nil
		}
	}
	it := Item{Local: filepath.Clean(p)}
	if inside {
		it.Remote = path.Join("workspace", rel)
		it.Back = slices.ContainsFunc(w.Back, func(b string) bool { return filepath.Clean(b) == it.Local })
	} else {
		if home, err := os.UserHomeDir(); err == nil && it.Local == filepath.Clean(home) || filepath.Dir(it.Local) == it.Local {
			return "", nil, fmt.Errorf("%s is mounted into a container: a whole home folder or drive is not copied to a server", p)
		}
		sum := sha256.Sum256([]byte(it.Local))
		it.Remote = path.Join("outside", hex.EncodeToString(sum[:6]), filepath.Base(it.Local))
	}
	return path.Join(w.Base, it.Remote), &it, nil
}

// Fit changes a project (docker compose config --format json) for the server and tells what has to be
// copied there.
func (w Workspace) Fit(model map[string]any) ([]Item, error) {
	var items []Item
	move := func(m map[string]any, key string) error {
		src, _ := m[key].(string)
		if src == "" {
			return nil
		}
		to, it, err := w.place(unescape(src))
		if err != nil {
			return err
		}
		m[key] = escape(to)
		if it != nil && !slices.Contains(items, *it) {
			items = append(items, *it)
		}
		return nil
	}
	services := object(model, "services")
	for _, name := range keys(services) {
		svc := object(services, name)
		// Only services that are on are in what compose printed.
		delete(svc, "profiles")
		for _, v := range list(svc, "volumes") {
			if v["type"] != "bind" {
				continue
			}
			if err := move(v, "source"); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		for _, p := range list(svc, "ports") {
			if ip, _ := p["host_ip"].(string); ip == "" {
				p["host_ip"] = "127.0.0.1"
			}
		}
	}
	for _, v := range objects(model, "volumes") {
		opts := object(v, "driver_opts")
		if o, _ := opts["o"].(string); slices.Contains(strings.Split(o, ","), "bind") {
			if err := move(opts, "device"); err != nil {
				return nil, err
			}
		}
	}
	w.keepBuildSecrets(model)
	for _, kind := range []string{"configs", "secrets"} {
		all := object(model, kind)
		for _, name := range keys(all) {
			if strings.HasSuffix(name, buildSecret) {
				continue
			}
			if err := move(object(all, name), "file"); err != nil {
				return nil, err
			}
		}
	}
	return items, nil
}

const buildSecret = "_rihtim_build"

// keepBuildSecrets: a build reads its secrets on this computer, a container on the server, and both name
// the same one.
func (w Workspace) keepBuildSecrets(model map[string]any) {
	secrets := object(model, "secrets")
	for _, svc := range objects(model, "services") {
		for _, use := range list(object(svc, "build"), "secrets") {
			name, _ := use["source"].(string)
			from := object(secrets, name)
			if from["file"] == nil {
				continue
			}
			here := map[string]any{}
			for k, v := range from {
				here[k] = v
			}
			delete(here, "name")
			secrets[name+buildSecret] = here
			use["source"] = name + buildSecret
			if use["target"] == nil {
				use["target"] = name
			}
		}
	}
}

// compose writes a dollar sign twice, as it would read a single one as a variable.
func escape(s string) string   { return strings.ReplaceAll(s, "$", "$$") }
func unescape(s string) string { return strings.ReplaceAll(s, "$$", "$") }

func object(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

func objects(m map[string]any, key string) []map[string]any {
	all := object(m, key)
	var out []map[string]any
	for _, k := range keys(all) {
		if o := object(all, k); o != nil {
			out = append(out, o)
		}
	}
	return out
}

func list(m map[string]any, key string) []map[string]any {
	all, _ := m[key].([]any)
	var out []map[string]any
	for _, v := range all {
		if o, ok := v.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
