// Package snapshot saves a workspace's settings with the data of its Docker volumes, and puts them
// back: over the workspace (restore.go) or as a new one beside it (copy.go).
//
// A restore never leaves the data half replaced for good. What comes is unpacked and checked beside
// the data in use, then the two are exchanged by renames, and what was there is deleted only once
// all is in place. A journal on disk tells how far it got: after a crash or a power cut Recover
// brings the earlier data back, and the stack is not started before that (Pending).
package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

const (
	manifestName = "manifest.json"
	filesDir     = "workspace"
	volumesDir   = "volumes"
	version      = 1
)

// Snapshot is a workspace at one moment.
type Snapshot struct {
	ID      string `json:",omitempty"`
	Version int
	Created time.Time
	Note    string `json:",omitempty"`
	// Safety: taken by a restore, of what it replaced.
	Safety  bool `json:",omitempty"`
	Project string
	Root    string
	// The project's folder, where the workspace is linked to one: its files are of there.
	Dir     string            `json:",omitempty"`
	Engine  string            `json:",omitempty"`
	Files   map[string]string // the settings files, relative to the root, and their SHA-256
	Volumes []Volume
	// Data: taken with the volumes (there may have been none).
	Data    bool
	Outside []Outside `json:",omitempty"`
	// Broken: its manifest does not read. List only.
	Broken bool `json:",omitempty"`
	// Packed is the room its archives take. List only.
	Packed int64 `json:",omitempty"`
}

// Volume is an archived volume. Key is its name in the compose file, Sum the archive's SHA-256.
type Volume struct {
	Name, Key, Sum string
	Packed         int64
	Tree           Tree
}

func (s Snapshot) volume(name string) (Volume, bool) {
	i := slices.IndexFunc(s.Volumes, func(v Volume) bool { return v.Name == name })
	if i < 0 {
		return Volume{}, false
	}
	return s.Volumes[i], true
}

// Bytes is what the volumes hold, unpacked.
func (s Snapshot) Bytes() int64 {
	var n int64
	for _, v := range s.Volumes {
		n += v.Tree.Bytes
	}
	return n
}

// Step is how far an operation is. Phase: archive, check, unpack, verify, swap, undo or files.
type Step struct {
	Phase, Volume string
	Done, Total   int64
}

type Progress func(Step)

// at gives a counter for one phase of a volume.
func (p Progress) at(phase, volume string, total int64) func(int64) {
	var done, told int64
	if p != nil {
		p(Step{Phase: phase, Volume: volume, Total: total})
	}
	return func(n int64) {
		if done += n; p != nil && done-told >= 4<<20 {
			told = done
			p(Step{phase, volume, done, total})
		}
	}
}

// Store is where a workspace's snapshots are.
type Store struct{ Base string }

// For is the store of the workspace at root, in the user's settings folder: deleting the workspace's
// folder does not take its snapshots along.
func For(root string) (Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Store{}, err
	}
	return Store{filepath.Join(dir, "rihtim", "snapshots", fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(root))))[:32])}, nil
}

func (s Store) engine() engine { return engine{filepath.Base(s.Base)} }

// Folder is where a snapshot's files and archives are.
func (s Store) Folder(id string) string { return filepath.Join(s.Base, id) }

// busyError: another operation, of this process or another, holds the store.
type busyError struct{}

func (busyError) Error() string {
	return i18n.T("Another snapshot or restore of this workspace is running")
}

// lock makes the store this process's until release. The system lets go of it when the process ends,
// however it ends, so what a lock holder finds unfinished belongs to nobody.
func (s Store) lock() (release func(), err error) {
	if err = os.MkdirAll(s.Base, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Base, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	// A look at it (pending) holds it for an instant.
	for range 10 {
		if tryLock(f) == nil {
			return func() { f.Close() }, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.Close()
	return nil, busyError{}
}

// tidy removes what a crash left unfinished: snapshots being taken, workspaces being made.
func (s Store) tidy(ctx context.Context) {
	left, _ := filepath.Glob(filepath.Join(s.Base, ".pending-*"))
	for _, dir := range left {
		_ = os.RemoveAll(dir)
	}
	s.tidyCopies(ctx)
}

// settings are the files the workspace is configured by, relative to its root; those elsewhere are
// told as outside.
func settings(c *config.Config) (names []string, outside []Outside, err error) {
	files := append([]string{c.File}, c.ComposeFiles()...)
	files = append(files, c.ComposeInputs...)
	if c.Compose != nil {
		files = append(files, c.Compose.EnvFiles...)
	}
	for _, s := range c.Services {
		files = append(files, s.EnvFiles...)
	}
	files = append(files, config.EnvFile, filepath.Join(state.Dir, "state.json"))
	for _, p := range files {
		abs := c.Abs(p)
		root := c.Root
		if ownFile(p) || p == c.File {
			root = c.HomeDir()
			if p != c.File {
				abs = filepath.Join(root, p)
			}
		}
		if _, err := os.Stat(abs); errors.Is(err, os.ErrNotExist) {
			continue // an optional env file
		} else if err != nil {
			return nil, nil, err
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || !filepath.IsLocal(rel) {
			outside = append(outside, Outside{Type: "file", Source: abs})
			continue
		}
		names = append(names, filepath.ToSlash(rel))
	}
	slices.Sort(names)
	return slices.Compact(names), slices.Compact(outside), nil
}

// ownFile tells Rıhtım's own files of a workspace (by their names in a snapshot) from the project's:
// in a linked workspace they are in another folder.
func ownFile(name string) bool {
	return name == config.FileName || name == config.LegacyName || strings.HasPrefix(filepath.ToSlash(name), state.Dir+"/")
}

// placeOf is where a snapshot's file is in a workspace: home is rihtim.yaml's folder, dir the
// project's ("": the same).
func placeOf(home, dir, name string) string {
	if dir == "" || ownFile(name) {
		dir = home
	}
	return filepath.Join(dir, filepath.FromSlash(name))
}

// linkedDir is the project's folder of a linked workspace, "" for any other.
func linkedDir(c *config.Config) string {
	if c.Root == c.HomeDir() {
		return ""
	}
	return c.Root
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// hashIfThere is "" for a file that is not there.
func hashIfThere(path string) (string, error) {
	sum, err := hashFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return sum, err
}

// place writes a file whole or not at all, and has it on the disk when it returns.
func place(path string, mode os.FileMode, write func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".rihtim-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = errors.Join(write(f), f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	return place(to, mode, func(w io.Writer) error { _, err := io.Copy(w, in); return err })
}

type Options struct {
	Note string
	// Data takes the volumes too; the project's containers must be at rest (RunningError).
	Data     bool
	Progress Progress
}

// Take saves the workspace as it is now.
func (s Store) Take(ctx context.Context, c *config.Config, o Options) (Snapshot, error) {
	if c.IsVariant() {
		return Snapshot{}, errVariant()
	}
	release, err := s.lock()
	if err != nil {
		return Snapshot{}, err
	}
	defer release()
	if err = Pending(c.HomeDir()); err != nil {
		return Snapshot{}, err
	}
	ctx = run.PinDocker(ctx)
	s.tidy(ctx)
	m, _, err := s.take(ctx, c, o)
	return m, err
}

func errVariant() error {
	return errors.New(i18n.T("Snapshots of a variant are not supported. Open its base workspace"))
}

// take also returns the stamp of each volume: the same later, nothing was written since. A safety
// snapshot is given the files the restore replaces; those there are saved whether or not the
// configuration names them now.
func (s Store) take(ctx context.Context, c *config.Config, o Options, replaced ...string) (m Snapshot, stamps map[string]string, err error) {
	m = Snapshot{Version: version, Created: time.Now().UTC(), Note: o.Note, Safety: len(replaced) > 0, Project: c.Project, Root: c.HomeDir(), Dir: linkedDir(c), Data: o.Data, Files: map[string]string{}, Volumes: []Volume{}}
	names, outside, err := settings(c)
	if err != nil {
		return m, nil, err
	}
	m.Outside = outside
	for _, n := range replaced {
		if _, err := os.Stat(placeOf(c.HomeDir(), c.Root, n)); err == nil && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	tmp, err := os.MkdirTemp(s.Base, ".pending-")
	if err != nil {
		return m, nil, err
	}
	defer os.RemoveAll(tmp)
	for _, n := range names {
		to := filepath.Join(tmp, filesDir, filepath.FromSlash(n))
		if err = copyFile(placeOf(c.HomeDir(), c.Root, n), to, 0o600); err != nil {
			return m, nil, err
		}
		if m.Files[n], err = hashFile(to); err != nil {
			return m, nil, err
		}
	}
	if o.Data {
		if stamps, err = s.takeVolumes(ctx, c, tmp, &m, o.Progress); err != nil {
			return m, nil, err
		}
	}
	for n, sum := range m.Files {
		if now, err := hashFile(placeOf(c.HomeDir(), c.Root, n)); err != nil || now != sum {
			return m, nil, errors.New(i18n.F("%s changed while the snapshot was taken. Try again", n))
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return m, nil, err
	}
	if err = place(filepath.Join(tmp, manifestName), 0o600, func(w io.Writer) error { _, err := w.Write(data); return err }); err != nil {
		return m, nil, err
	}
	if err = ctx.Err(); err != nil {
		return m, nil, err
	}
	m.ID = fmt.Sprintf("%x", sha256.Sum256(data))
	if err = os.Rename(tmp, s.Folder(m.ID)); err != nil {
		return m, nil, err
	}
	return m, stamps, syncDir(s.Base)
}

func (s Store) takeVolumes(ctx context.Context, c *config.Config, tmp string, m *Snapshot, progress Progress) (map[string]string, error) {
	e := s.engine()
	var err error
	if m.Engine, err = engineID(ctx); err != nil {
		return nil, err
	}
	before, err := atRest(ctx, c)
	if err != nil {
		return nil, err
	}
	names := before.names()
	m.Outside = append(m.Outside, before.outside...)
	if err = os.Mkdir(filepath.Join(tmp, volumesDir), 0o700); err != nil {
		return nil, err
	}
	size, err := e.size(ctx, names)
	if err != nil {
		return nil, err
	}
	stamps := map[string]string{}
	for _, n := range names {
		if stamps[n], err = e.stamp(ctx, n); err != nil {
			return nil, err
		}
	}
	var done int64
	for _, n := range names {
		count := progress.at("archive", n, size)
		count(done)
		v, err := e.archive(ctx, n, filepath.Join(tmp, volumesDir, n+".tar.gz"), count)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		v.Key = before.volumes[n]
		done += v.Tree.Bytes
		m.Volumes = append(m.Volumes, v)
	}
	if err = syncDir(filepath.Join(tmp, volumesDir)); err != nil {
		return nil, err
	}
	// Unchanged since before the first was read: all are of the same moment.
	for _, n := range names {
		if now, err := e.stamp(ctx, n); err != nil {
			return nil, err
		} else if now != stamps[n] {
			return nil, errors.New(i18n.F("Something wrote to the volume %s while the snapshot was taken. Try again", n))
		}
	}
	after, err := atRest(ctx, c)
	if err != nil {
		return nil, err
	}
	if after.mark != before.mark {
		return nil, errors.New(i18n.T("The workspace's containers changed while the snapshot was taken. Try again"))
	}
	return stamps, nil
}

// DeleteAll removes every snapshot of the workspace at root, which is itself deleted.
func DeleteAll(root string) error {
	s, err := For(root)
	if err != nil {
		return err
	}
	if _, err = os.Stat(s.Base); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	release, err := s.lock()
	if err != nil {
		return err
	}
	// Windows does not delete an open file.
	release()
	return os.RemoveAll(s.Base)
}

func validID(id string) bool {
	return len(id) == 64 && strings.Trim(id, "0123456789abcdef") == ""
}

// Get reads a snapshot's manifest.
func (s Store) Get(id string) (Snapshot, error) {
	var m Snapshot
	if !validID(id) {
		return m, errors.New("invalid snapshot")
	}
	data, err := os.ReadFile(filepath.Join(s.Folder(id), manifestName))
	if err != nil {
		return m, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != id || json.Unmarshal(data, &m) != nil || m.Version != version {
		return Snapshot{}, errors.New(i18n.T("The snapshot is damaged"))
	}
	for n := range m.Files {
		if !filepath.IsLocal(filepath.FromSlash(n)) {
			return Snapshot{}, errors.New(i18n.T("The snapshot is damaged"))
		}
	}
	for _, v := range m.Volumes {
		if !volumeName.MatchString(v.Name) {
			return Snapshot{}, errors.New(i18n.T("The snapshot is damaged"))
		}
		m.Packed += v.Packed
	}
	m.ID = id
	return m, nil
}

// List gives the snapshots, the latest first.
func (s Store) List() ([]Snapshot, error) {
	list := []Snapshot{}
	entries, err := os.ReadDir(s.Base)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !validID(e.Name()) {
			continue
		}
		m, err := s.Get(e.Name())
		if err != nil {
			m = Snapshot{ID: e.Name(), Broken: true}
		}
		list = append(list, m)
	}
	slices.SortFunc(list, func(a, b Snapshot) int { return b.Created.Compare(a.Created) })
	return list, nil
}

// Delete removes a snapshot; not the one an interrupted restore goes back to.
func (s Store) Delete(id string) error {
	if !validID(id) {
		return errors.New("invalid snapshot")
	}
	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()
	if j, err := s.journal(); err != nil {
		return err
	} else if j != nil && (j.Safety == id || j.Target == id) {
		return errors.New(i18n.T("An interrupted restore still needs this snapshot"))
	}
	// Its manifest first: a half deleted one is not listed as whole.
	if err := os.Remove(filepath.Join(s.Folder(id), manifestName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(s.Folder(id))
}

// check reads a snapshot's files and archives through: they are as they were written.
func (s Store) check(ctx context.Context, m Snapshot, progress Progress) error {
	dir := s.Folder(m.ID)
	for n, want := range m.Files {
		if got, err := hashFile(filepath.Join(dir, filesDir, filepath.FromSlash(n))); err != nil || got != want {
			return errors.New(i18n.F("The snapshot is damaged: %s", n))
		}
	}
	var total, done int64
	for _, v := range m.Volumes {
		total += v.Packed
	}
	for _, v := range m.Volumes {
		count := progress.at("check", v.Name, total)
		count(done)
		done += v.Packed
		f, err := os.Open(s.archivePath(m.ID, v.Name))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(h, counter(count)), ctxReader{ctx, f})
		f.Close()
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != v.Sum {
			return errors.New(i18n.F("The snapshot is damaged: %s", v.Name))
		}
	}
	return nil
}

func (s Store) archivePath(id, volume string) string {
	return filepath.Join(s.Folder(id), volumesDir, volume+".tar.gz")
}

type counter func(int64)

func (c counter) Write(p []byte) (int, error) { c(int64(len(p))); return len(p), nil }

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
