// Package pull is the one way Rıhtım pulls an image: through the registries `docker login` signed in
// to, or the ones the developer's rules name, with the same progress wherever the pull comes from.
// The image keeps its name: what a registry gives is tagged as the image asked for, so compose and
// docker run find it under the name they know.
package pull

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Rule sends the images of a registry to others, tried in order.
type Rule struct {
	// Source is the registry the images name: docker.io (Docker Hub), ghcr.io, quay.io…, or * for any.
	Source string `json:"source"`
	// Targets are where they are pulled from instead, in order: host[:port][/path]
	// (nexus.corp:8082/dockerhub).
	Targets []string `json:"targets"`
}

// Settings are this computer's rules (registries.json next to Rıhtım's other settings).
type Settings struct {
	Rules []Rule `json:"rules,omitempty"`
	// Strict: where a rule or a login gives targets and none of them has the image, the pull fails
	// rather than going to the image's own registry (Docker Hub). Off unless the developer turns it on.
	Strict bool `json:"strict"`
}

// DefaultPath is <user config>/rihtim/registries.json ("" where there is no user config folder).
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "registries.json")
}

// Load reads the settings; a file that is not there is the defaults (no rules, strict off).
func Load(path string) (Settings, error) {
	if path == "" {
		return Settings{}, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", path, err)
	}
	return s.Normalize()
}

// Save writes the settings ("" path: kept in memory only).
func Save(path string, s Settings) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Normalize trims the rules' names (no scheme, no trailing slash, Docker Hub's names as docker.io)
// and drops repeated targets. A rule needs a source and a target, and a source has one rule.
func (s Settings) Normalize() (Settings, error) {
	out := Settings{Strict: s.Strict}
	seen := map[string]bool{}
	for i, r := range s.Rules {
		src := registryName(r.Source)
		if src == "" {
			return Settings{}, fmt.Errorf("rule %d: no source registry", i+1)
		}
		if docker.IsDockerHub(src) {
			src = "docker.io"
		}
		if seen[src] {
			return Settings{}, fmt.Errorf("%s has two rules", src)
		}
		seen[src] = true
		var targets []string
		tseen := map[string]bool{}
		for _, t := range r.Targets {
			t = registryName(t)
			if t == "" || tseen[t] {
				continue
			}
			if strings.ContainsAny(t, " \t") {
				return Settings{}, fmt.Errorf("%q is not a registry", t)
			}
			tseen[t] = true
			targets = append(targets, t)
		}
		if len(targets) == 0 {
			return Settings{}, fmt.Errorf("the rule for %s has no target", src)
		}
		out.Rules = append(out.Rules, Rule{Source: src, Targets: targets})
	}
	return out, nil
}

// registryName is a registry as typed ("https://nexus:8082/dockerhub/ ") as nexus:8082/dockerhub.
func registryName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimRight(s, "/")
	if host, path, ok := strings.Cut(s, "/"); ok {
		return strings.ToLower(host) + "/" + path
	}
	return strings.ToLower(s)
}

// Candidate is one place a pull tries.
type Candidate struct {
	Ref      string `json:"ref"`      // what is pulled (nexus.corp:8082/postgres:16)
	Registry string `json:"registry"` // where from (nexus.corp:8082; docker.io: Docker Hub)
	LoggedIn bool   `json:"loggedIn"` // docker login signed in to it
	// Own: the image's own registry (Docker Hub for postgres:16), tried after the targets.
	Own bool `json:"own,omitempty"`
}

// Plan is where a pull of an image goes, in order.
type Plan struct {
	Image  string `json:"image"`
	Source string `json:"source"` // the registry the image names (docker.io)
	// Rule is the rule's source the plan follows ("": none, the logins are tried), Logins whether
	// the targets are the registries logged in to.
	Rule       string      `json:"rule,omitempty"`
	Logins     bool        `json:"logins,omitempty"`
	Strict     bool        `json:"strict"`
	Candidates []Candidate `json:"candidates"`
}

// Route is where a pull of the image goes: the targets of the rule for its registry (or the rule
// for *), else, for a Docker Hub image, the registries logged in to; then, unless strict mode
// holds it back, the image's own registry. An image that names a registry no rule is for is pulled
// from that registry.
func Route(image string, s Settings, loggedIn []string) Plan {
	image = strings.TrimSpace(image)
	src := docker.RefRegistry(image)
	if docker.IsDockerHub(src) {
		src = "docker.io"
	}
	path := image
	if src != "docker.io" || strings.HasPrefix(path, "docker.io/") {
		path = path[strings.IndexByte(path, '/')+1:]
	}
	logged := map[string]bool{}
	for _, r := range loggedIn {
		logged[registryName(r)] = true
	}
	p := Plan{Image: image, Source: src, Strict: s.Strict}
	var targets []string
	var rule *Rule
	for i := range s.Rules {
		if s.Rules[i].Source == src {
			rule = &s.Rules[i]
		}
	}
	if rule == nil {
		for i := range s.Rules {
			if s.Rules[i].Source == "*" {
				rule = &s.Rules[i]
			}
		}
	}
	switch {
	case rule != nil:
		p.Rule, targets = rule.Source, rule.Targets
	case src == "docker.io":
		p.Logins, targets = len(loggedIn) > 0, loggedIn
	}
	for _, t := range targets {
		t = registryName(t)
		host, _, _ := strings.Cut(t, "/")
		if t == src {
			continue
		}
		p.Candidates = append(p.Candidates, Candidate{Ref: t + "/" + path, Registry: t, LoggedIn: logged[host]})
	}
	if !s.Strict || len(p.Candidates) == 0 {
		own := image
		if src == "docker.io" {
			own = path
		}
		p.Candidates = append(p.Candidates, Candidate{Ref: own, Registry: src, LoggedIn: logged[src], Own: true})
	}
	return p
}
