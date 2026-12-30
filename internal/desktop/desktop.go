// Package desktop reads and changes the settings Docker Desktop has in its own window: its settings
// file, the engine's daemon.json and WSL's .wslconfig; and it stops and starts Docker Desktop.
//
// Docker Desktop keeps its settings in memory and writes its file again as it runs, so a change is
// made while it is stopped: the files are backed up, Docker quits, they are written, Docker starts,
// and the containers that were running are started again. With an engine of its own (Linux, no
// Docker Desktop) only daemon.json is there to change.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Paths are the files the settings are in; "" where there is none.
type Paths struct {
	Store  string `json:"store"`
	Daemon string `json:"daemon"`
	WSL    string `json:"wsl"`
	// Where the files go before they are changed.
	Backups string `json:"backups"`
}

// control stops and starts the engine.
type control interface {
	// Running tells whether Docker Desktop (or the engine) is up, or coming up.
	Running() bool
	// Stop asks it to quit and returns once it has.
	Stop(ctx context.Context) error
	Start() error
	// Ready waits until the engine answers.
	Ready(ctx context.Context) error
	StopWSL(ctx context.Context) error
	Containers(ctx context.Context) ([]string, error)
	StartContainers(ctx context.Context, ids []string, out io.Writer) error
}

type Manager struct {
	// What runs the engine Rıhtım is connected to: desktop | engine (this Linux system's own) | wsl (one
	// in a WSL distribution) | own (Rıhtım's own, internal/ownengine) | rancher (Rancher Desktop, Windows) | other (something Rıhtım cannot stop or start) | none
	Kind  string
	Paths Paths
	// The computer's, to check what WSL is given; 0 when not known.
	Threads  int
	MemoryMB int

	os      string
	host    string
	control control
	// Tells whether Docker Desktop runs, whatever Kind is; nil where it is not installed.
	desktopRuns func() bool
	// How Docker Desktop's backend is reached (storage.go); nil: its pipe or socket.
	dialBackend func(context.Context) (net.Conn, error)
}

// Distro is a WSL distribution, and whether Docker is usable in it.
type Distro struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Running bool   `json:"running"`
	On      bool   `json:"on"`
}

type Settings struct {
	Kind string `json:"kind"`
	// The engine's address, and for one in WSL its distribution.
	Host   string `json:"host"`
	Distro string `json:"distro"`
	// Why the distribution is not known: then nothing of the engine can be changed.
	DistroError string `json:"distroError"`
	Running     bool   `json:"running"`
	Paths       Paths  `json:"paths"`
	// Docker's engine is in WSL: its CPU and memory are WSL's.
	WSLEngine bool     `json:"wslEngine"`
	Groups    []Group  `json:"groups"`
	WSL       *WSL     `json:"wsl"`
	Threads   int      `json:"threads"`
	MemoryMB  int      `json:"memoryMB"`
	Distros   []Distro `json:"distros"`
	Daemon    string   `json:"daemon"`
	// daemon.json can be written by this user.
	DaemonWritable bool `json:"daemonWritable"`
}

// Change is what to change; what is nil stays as it is.
type Change struct {
	// Setting -> value, for the fields of Settings.Groups.
	Settings map[string]any `json:"settings"`
	// The WSL distributions Docker is usable in: distribution -> on.
	Distros map[string]bool `json:"distros"`
	WSL     *WSL            `json:"wsl"`
	Daemon  *string         `json:"daemon"`
	// Start the containers running now again once Docker is back.
	StartAgain bool `json:"startAgain"`
}

func (m *Manager) Read(ctx context.Context, distros []Distro) (Settings, error) {
	s := Settings{Kind: m.Kind, Host: m.host, Running: m.control.Running(), Paths: m.Paths, Threads: m.Threads, MemoryMB: m.MemoryMB}
	if w := m.inWSL(); w != nil {
		distro, err := w.find(ctx)
		if err != nil {
			s.DistroError = err.Error()
			s.Paths.Daemon = ""
		} else {
			data, err := m.readFile(ctx, m.Paths.Daemon)
			if err != nil {
				return s, err
			}
			s.Distro, s.Daemon, s.DaemonWritable = distro, string(data), true
		}
	} else if m.Paths.Daemon != "" {
		data, err := os.ReadFile(m.Paths.Daemon)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return s, err
		}
		s.Daemon = string(data)
		s.DaemonWritable = writable(m.Paths.Daemon)
	}
	if m.Kind != "desktop" {
		if m.Paths.WSL != "" && (m.Kind == "wsl" || m.Kind == "own" || m.Kind == "rancher") {
			s.WSLEngine = true
			for _, d := range distros {
				d.On = d.Name == s.Distro
				s.Distros = append(s.Distros, d)
			}
			data, _ := os.ReadFile(m.Paths.WSL)
			w := parseWSL(string(data))
			s.WSL = &w
		}
		return s, nil
	}
	st, err := m.store()
	if err != nil {
		return s, err
	}
	s.WSLEngine = m.wslEngine(st)
	for _, g := range groups() {
		fields := g.Fields[:0:0]
		for _, f := range g.Fields {
			if !m.applies(f, s.WSLEngine) {
				continue
			}
			f.fill(st)
			fields = append(fields, f)
		}
		g.Fields = fields
		s.Groups = append(s.Groups, g)
	}
	if s.WSLEngine {
		data, _ := os.ReadFile(m.Paths.WSL)
		w := parseWSL(string(data))
		s.WSL = &w
		byDefault, on := m.integrated(st)
		for _, d := range distros {
			d.On = on[d.Name] || (d.Default && byDefault)
			s.Distros = append(s.Distros, d)
		}
	}
	return s, nil
}

func (m *Manager) store() (*store, error) {
	data, err := os.ReadFile(m.Paths.Store)
	if err != nil {
		return nil, err
	}
	return parseStore(data, strings.EqualFold(filepath.Base(m.Paths.Store), "settings.json"))
}

func (m *Manager) wslEngine(st *store) bool {
	if m.os != "windows" {
		return false
	}
	on := true
	st.get("WslEngineEnabled", &on)
	return on
}

func (m *Manager) integrated(st *store) (byDefault bool, on map[string]bool) {
	byDefault, on = true, map[string]bool{}
	st.get(keyDefaultDistro, &byDefault)
	var names []string
	st.get(keyDistros, &names)
	for _, n := range names {
		on[n] = true
	}
	return byDefault, on
}

func (m *Manager) applies(f Field, wsl bool) bool {
	switch f.where {
	case onWSL:
		return wsl
	case onVM:
		return !wsl
	case onWindows:
		return m.os == "windows"
	}
	return true
}

type edit struct {
	path string
	data []byte
}

// edits works out the files a change writes, from what they hold now. Nothing is written.
func (m *Manager) edits(c Change, distros []Distro) ([]edit, error) {
	var out []edit
	if len(c.Settings) > 0 || len(c.Distros) > 0 {
		if m.Kind != "desktop" {
			return nil, errors.New("these are settings of Docker Desktop, which is not on this computer")
		}
		st, err := m.store()
		if err != nil {
			return nil, err
		}
		if err := m.change(st, c, distros); err != nil {
			return nil, err
		}
		data, err := st.bytes()
		if err != nil {
			return nil, err
		}
		out = append(out, edit{m.Paths.Store, data})
	}
	if c.WSL != nil {
		if m.Paths.WSL == "" {
			return nil, errors.New("there is no WSL on this computer")
		}
		w, err := c.WSL.clean(m.Threads, m.MemoryMB)
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(m.Paths.WSL)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		out = append(out, edit{m.Paths.WSL, []byte(editWSL(string(data), w))})
	}
	if c.Daemon != nil {
		if m.Paths.Daemon == "" {
			return nil, errors.New("Rıhtım cannot change the daemon.json of this engine")
		}
		data, err := CheckDaemon(*c.Daemon)
		if err != nil {
			return nil, err
		}
		out = append(out, edit{m.Paths.Daemon, data})
	}
	if len(out) == 0 {
		return nil, errors.New("nothing to change")
	}
	return out, nil
}

func (m *Manager) change(st *store, c Change, distros []Distro) error {
	fields := map[string]Field{}
	wsl := m.wslEngine(st)
	for _, g := range groups() {
		for _, f := range g.Fields {
			if m.applies(f, wsl) {
				fields[f.Key] = f
			}
		}
	}
	for key, v := range c.Settings {
		f, ok := fields[key]
		if !ok {
			return fmt.Errorf("%s is not a setting Rıhtım changes", key)
		}
		v, err := f.accept(v)
		if err != nil {
			return err
		}
		if f.Key == "DiskSizeMiB" {
			if f.fill(st); f.Set && v.(int64) < f.Value.(int64) {
				return errors.New("Disk limit: a smaller one makes Docker delete its disk image, with every image, container and volume; it is only raised here")
			}
		}
		if err := st.set(f.Key, v); err != nil {
			return err
		}
	}
	if len(c.Distros) == 0 {
		return nil
	}
	byDefault, on := m.integrated(st)
	for _, d := range distros {
		want, asked := c.Distros[d.Name]
		if !asked {
			continue
		}
		// The default distribution goes by its own switch; listed as well, it would stay on.
		if d.Default {
			byDefault = want
			delete(on, d.Name)
		} else if want {
			on[d.Name] = true
		} else {
			delete(on, d.Name)
		}
	}
	names := []string{}
	var before []string
	st.get(keyDistros, &before)
	for _, n := range before {
		if on[n] {
			names = append(names, n)
			delete(on, n)
		}
	}
	for _, d := range distros {
		if on[d.Name] {
			names = append(names, d.Name)
		}
	}
	if err := st.set(keyDefaultDistro, byDefault); err != nil {
		return err
	}
	return st.set(keyDistros, names)
}

// CheckDaemon checks a daemon.json: a JSON object, or nothing at all (no settings).
func CheckDaemon(text string) ([]byte, error) {
	if strings.TrimSpace(text) == "" {
		return []byte("{}\n"), nil
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(text), &v); err != nil || v == nil {
		if err == nil || errors.As(err, new(*json.UnmarshalTypeError)) {
			return nil, errors.New("daemon.json: an object, { … }")
		}
		return nil, fmt.Errorf("daemon.json: %w", err)
	}
	return []byte(strings.TrimRight(text, " \t\r\n") + "\n"), nil
}

// Check tells what is wrong with a change, if anything, without making it.
func (m *Manager) Check(c Change, distros []Distro) error {
	_, err := m.edits(c, distros)
	return err
}

// Apply makes the change. Docker is stopped for it and started again when it is running.
func (m *Manager) Apply(ctx context.Context, c Change, distros []Distro, out io.Writer) error {
	if err := m.Check(c, distros); err != nil {
		return err
	}
	backup := ""
	write := func() error {
		// Worked out now, not before: Docker writes its file once more as it quits.
		edits, err := m.edits(c, distros)
		if err != nil {
			return err
		}
		if backup, err = m.backup(ctx, edits); err != nil {
			return fmt.Errorf("the files could not be backed up, nothing was changed: %w", err)
		}
		fmt.Fprintf(out, "The files as they were are in %s\n", backup)
		for _, e := range edits {
			if err := m.writeFile(ctx, e.path, e.data); err != nil {
				return err
			}
			fmt.Fprintf(out, "Wrote %s\n", e.path)
		}
		return nil
	}
	if !m.control.Running() {
		if err := write(); err != nil {
			return err
		}
		fmt.Fprintln(out, "Docker is not running: it starts with these settings next time.")
		if c.WSL != nil {
			fmt.Fprintln(out, "WSL reads its part when it next starts from nothing (wsl --shutdown).")
		}
		return nil
	}
	err := m.around(ctx, c.StartAgain, out, func() error {
		if err := write(); err != nil {
			return err
		}
		if c.WSL == nil {
			return nil
		}
		fmt.Fprintln(out, "Stopping WSL, so it starts with its new settings")
		return m.control.StopWSL(ctx)
	})
	if err != nil && backup != "" {
		return fmt.Errorf("%w\nThe settings from before are in %s", err, backup)
	}
	return err
}

// Restart stops and starts Docker.
func (m *Manager) Restart(ctx context.Context, startAgain bool, out io.Writer) error {
	return m.around(ctx, startAgain, out, func() error { return nil })
}

func (m *Manager) Stop(ctx context.Context, out io.Writer) error {
	fmt.Fprintln(out, "Stopping Docker and its containers")
	return m.control.Stop(ctx)
}

func (m *Manager) Start(ctx context.Context, out io.Writer) error {
	fmt.Fprintln(out, "Starting Docker")
	if err := m.control.Start(); err != nil {
		return err
	}
	if err := m.control.Ready(ctx); err != nil {
		return err
	}
	fmt.Fprintln(out, "Docker answers")
	return nil
}

// around stops Docker, does what is given and starts Docker again, whether or not it worked.
func (m *Manager) around(ctx context.Context, startAgain bool, out io.Writer, do func() error) error {
	var ids []string
	if startAgain {
		var err error
		if ids, err = m.control.Containers(ctx); err != nil {
			return fmt.Errorf("the running containers could not be listed, nothing was changed: %w", err)
		}
	}
	// Once asked to quit, Docker is seen through and brought back, even when the task is cancelled.
	asked := ctx
	ctx = context.WithoutCancel(ctx)
	if err := m.Stop(ctx, out); err != nil {
		return fmt.Errorf("Docker did not stop, nothing was changed: %w", err)
	}
	failed := asked.Err()
	if failed == nil {
		failed = do()
	}
	if err := m.Start(ctx, out); err != nil {
		return errors.Join(failed, err)
	}
	if len(ids) > 0 {
		fmt.Fprintf(out, "Starting the %d containers that were running\n", len(ids))
		if err := m.control.StartContainers(ctx, ids, out); err != nil {
			failed = errors.Join(failed, fmt.Errorf("Docker is back, but not every container: %w", err))
		}
	}
	return failed
}

const keepBackups = 10

// backup copies the files about to be changed into a folder of their own.
func (m *Manager) backup(ctx context.Context, edits []edit) (string, error) {
	dir := filepath.Join(m.Paths.Backups, time.Now().Format("20060102-150405.000"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for _, e := range edits {
		data, err := m.readFile(ctx, e.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, filepath.Base(e.path)), data, 0o600)
		}
		if err != nil {
			return "", err
		}
	}
	if old, err := os.ReadDir(m.Paths.Backups); err == nil {
		for i := 0; i < len(old)-keepBackups; i++ { // named by time: the oldest first
			_ = os.RemoveAll(filepath.Join(m.Paths.Backups, old[i].Name()))
		}
	}
	return dir, nil
}

func writable(path string) bool {
	if _, err := os.Stat(path); err != nil {
		info, err := os.Stat(filepath.Dir(path))
		return err == nil && info.IsDir() && dirWritable(filepath.Dir(path))
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".rihtim-*")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}
