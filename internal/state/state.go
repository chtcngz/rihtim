// Package state keeps what the developer changed from rihtim.yaml without editing it: pins,
// services they stopped, refs and environment overrides, services turned on or off. It lives in
// .rihtim/state.json, next to the plain files the switch container reads (.rihtim/state/).
package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/files"
)

const (
	Dir      = ".rihtim"
	fileName = "state.json"
	// Read by the switch container, one service per line.
	SwitchDir  = "state"
	PinnedFile = "pinned"
	// Written by the switch: the local ports it reaches on the developer's machine now, one a line.
	SeenDir     = "seen"
	SeenFile    = "ports"
	StoppedFile = "stopped"
)

type State struct {
	// Kept stopped in Docker whether or not the service runs on the developer's machine.
	Pinned []string `json:"pinned,omitempty"`
	// Stopped by the developer: the switch does not start them again.
	Stopped []string `json:"stopped,omitempty"`
	// The ref a service is built from instead of rihtim.yaml's.
	Refs map[string]string `json:"refs,omitempty"`
	// Container environment over rihtim.yaml's, per service.
	Env map[string]map[string]string `json:"env,omitempty"`
	// How services run on the developer's machine, over rihtim.yaml's switch, local_port and host_env.
	Local map[string]Local `json:"local,omitempty"`
	// Turned on or off over rihtim.yaml's enabled.
	Enabled map[string]bool `json:"enabled,omitempty"`
	// The compose profiles turned on: their services are in the stack.
	Profiles []string `json:"profiles,omitempty"`
	// A new workspace not started yet, made with import --fresh: its first start deletes the volumes
	// its compose project has from before (an earlier run of the project, or a workspace of the same
	// name), so it is installed afresh. Not named "fresh" in the file: older versions wrote that
	// for every import, unasked, and it must not delete anything now.
	Fresh bool `json:"deleteVolumes,omitempty"`
	// The Actuator given to a Spring Boot service from outside (internal/spring).
	Actuators map[string]*Actuator `json:"actuators,omitempty"`
	// The gateway's port was held on this computer when the stack started: it is on another one.
	GatewayMoved *PortMove `json:"gatewayMoved,omitempty"`
	// The Docker environment (its id) of the server the workspace runs on; empty: whichever is in use.
	Engine string `json:"engine,omitempty"`
	// The services that run on the developer's machine while a start is made; never saved. The others
	// do not wait for their containers, which stay stopped.
	Away []string `json:"-"`
}

// The parts Rıhtım adds to a service from outside.
const (
	ActuatorPart = "actuator"
	DocsPart     = "springdoc" // tells its requests (an OpenAPI document)
)

// Actuator is what was added to a service's container: an Actuator, springdoc or both. Its libraries are in
// ActuatorDir on this computer.
type Actuator struct {
	// The files each part needs; none: an Actuator alone, all the files being its own.
	Parts map[string][]string `json:"parts,omitempty"`
	// The image it was made for, by its ID: another one may have another Spring Boot in it.
	Image string `json:"image"`
	// The image, entrypoint and command the service had in its files.
	From string `json:"from,omitempty"`
	// The command that loads the libraries too, and its variables.
	Command []string          `json:"command"`
	Env     map[string]string `json:"env,omitempty"`
}

// Has tells whether a part was added (also of a service with nothing added).
func (a *Actuator) Has(part string) bool {
	if a == nil {
		return false
	}
	if len(a.Parts) == 0 {
		return part == ActuatorPart
	}
	_, ok := a.Parts[part]
	return ok
}

// Uses tells whether a part needs the file.
func (a *Actuator) Uses(file string) bool {
	for _, files := range a.Parts {
		if slices.Contains(files, file) {
			return true
		}
	}
	return false
}

// Without is what is left when a part goes: nil when nothing is.
func (a *Actuator) Without(part string) *Actuator {
	if a == nil || len(a.Parts) == 0 && part == ActuatorPart {
		return nil
	}
	left := *a
	left.Parts = maps.Clone(a.Parts)
	delete(left.Parts, part)
	if len(a.Parts) > 0 && len(left.Parts) == 0 {
		return nil
	}
	return &left
}

// ActuatorTarget is where the libraries are in the container.
const ActuatorTarget = "/rihtim-actuator"

// ActuatorDir is the folder of a service's added libraries, in the workspace at home.
func ActuatorDir(home, service string) string {
	return filepath.Join(home, Dir, "actuator", service)
}

// PortMove: the port rihtim.yaml (or the project) gives, and the one used in its place.
type PortMove struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// MarkFresh marks the workspace at root as new and to be installed afresh by its first start.
func MarkFresh(root string) error {
	_, err := NewStore(root).Update(func(st *State) { st.Fresh = true })
	return err
}

// Store reads and writes the state of one workspace. Its methods are safe for concurrent use;
// separate processes (the CLI and the desktop app) see each other's changes on the next Update.
type Store struct {
	root string
	mu   sync.Mutex
}

func NewStore(root string) *Store {
	return &Store{root: root}
}

func (s *Store) Dir() string {
	return filepath.Join(s.root, Dir)
}

func (s *Store) path() string { return FileOf(s.root) }

// FileOf is the state's file of the workspace at root.
func FileOf(root string) string { return filepath.Join(root, Dir, fileName) }

func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() (State, error) {
	var st State
	data, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	// A power cut can leave the file with its name and size and nothing in it. There is nothing to
	// lose then, and an error would keep the workspace from starting until someone deletes the file.
	if blank(data) {
		return st, nil
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("%s: %w", s.path(), err)
	}
	return st, nil
}

func blank(data []byte) bool { return len(bytes.Trim(data, "\x00 \t\r\n")) == 0 }

// Update reads the state, applies change and writes it back with the switch's files.
func (s *Store) Update(change func(*State)) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return st, err
	}
	change(&st)
	st.normalize()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return st, err
	}
	if err := writeFile(s.path(), append(data, '\n')); err != nil {
		return st, err
	}
	return st, s.writeSwitchFiles(st)
}

// WriteSwitchFiles writes the switch's view of the state; Update does it too.
func (s *Store) WriteSwitchFiles() error {
	st, err := s.Load()
	if err != nil {
		return err
	}
	return s.writeSwitchFiles(st)
}

func (s *Store) writeSwitchFiles(st State) error {
	dir := filepath.Join(s.Dir(), SwitchDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// In a project's own folder, git does not see Rıhtım's: the project's .gitignore is not touched.
	ignore := filepath.Join(s.Dir(), ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		if err := writeFile(ignore, []byte("*\n")); err != nil {
			return err
		}
	}
	// Made here: Docker would make it as root's.
	if err := os.MkdirAll(filepath.Join(s.Dir(), SeenDir), 0o755); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, PinnedFile), lines(st.Pinned)); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, StoppedFile), lines(st.Stopped))
}

// Always \n: the switch's grep reads it on Linux, whatever wrote it.
func lines(items []string) []byte {
	if len(items) == 0 {
		return nil
	}
	return []byte(strings.Join(items, "\n") + "\n")
}

// writeFile replaces a file whole, so a reader never sees half of it.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return files.Replace(path, data, 0o644)
}

func (st *State) normalize() {
	st.Pinned = unique(st.Pinned)
	st.Stopped = unique(st.Stopped)
	for k, v := range st.Refs {
		if v == "" {
			delete(st.Refs, k)
		}
	}
	for k, v := range st.Local {
		if v.Empty() {
			delete(st.Local, k)
		}
	}
	for k, v := range st.Env {
		if len(v) == 0 {
			delete(st.Env, k)
		}
	}
}

func unique(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

func (st State) IsPinned(service string) bool  { return contains(st.Pinned, service) }
func (st State) IsStopped(service string) bool { return contains(st.Stopped, service) }

// ProfileOn tells whether one of profiles is turned on.
func (st State) ProfileOn(profiles ...string) bool {
	for _, p := range profiles {
		if contains(st.Profiles, p) {
			return true
		}
	}
	return false
}

func contains(items []string, item string) bool {
	for _, i := range items {
		if i == item {
			return true
		}
	}
	return false
}

// Set adds or removes item.
func Set(items []string, item string, on bool) []string {
	out := items[:0:0]
	for _, i := range items {
		if i != item {
			out = append(out, i)
		}
	}
	if on {
		out = append(out, item)
	}
	return out
}
