package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

const journalName = "restore.json"

// journal is on disk from before the first change of a restore to after its last. Until Committed
// the restore is undone, from then on only what was there before is left to delete.
type journal struct {
	Started        time.Time
	Root, Project  string
	Engine         string
	Target, Safety string
	// The project's folder, where the workspace is linked to one.
	Dir       string `json:",omitempty"`
	Committed bool
	Volumes   []journalVolume
	Files     []journalFile
}

type journalVolume struct {
	Name, Key string
	// New: there was no such volume before.
	New bool `json:",omitempty"`
	// Rest is what the volume was like before (engine.rest), to tell that all of it is back.
	Rest string `json:",omitempty"`
}

// journalFile is a settings file; "" for one that is not there.
type journalFile struct{ Path, Before, After string }

func (s Store) journal() (*journal, error) {
	data, err := os.ReadFile(filepath.Join(s.Base, journalName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j journal
	if err = json.Unmarshal(data, &j); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(s.Base, journalName), err)
	}
	return &j, nil
}

func (s Store) write(j *journal) error {
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return place(filepath.Join(s.Base, journalName), 0o600, func(w io.Writer) error { _, err := w.Write(data); return err })
}

func (s Store) closeJournal() error {
	if err := os.Remove(filepath.Join(s.Base, journalName)); err != nil {
		return err
	}
	return syncDir(s.Base)
}

// PendingError: a restore of the workspace has not ended.
type PendingError struct {
	// Running: it is under way now, in this process or another.
	Running bool
	Started time.Time
	Safety  string
}

func (e *PendingError) Error() string {
	if e.Running {
		return i18n.T("A snapshot is being restored to this workspace. Wait for it to end")
	}
	return i18n.T("A restore of this workspace was interrupted. Bring the earlier data back first: Tools > Workspace Tools > Snapshots")
}

// Pending gives a *PendingError while a restore of the workspace at root has not ended: its volumes
// may hold half of each, and nothing is to start on them.
func Pending(root string) error {
	s, err := For(root)
	if err != nil {
		return nil // no settings folder, so no restore either
	}
	return s.pending()
}

func (s Store) pending() error {
	j, err := s.journal()
	if j == nil {
		return err
	}
	p := &PendingError{Started: j.Started, Safety: j.Safety}
	f, err := os.Open(filepath.Join(s.Base, ".lock"))
	if err != nil {
		return p
	}
	defer f.Close()
	p.Running = tryLock(f) != nil
	return p
}

// reached is called at the points of a restore a test interrupts.
var reached = func(point string) {}

// Restored is how a restore, or a recovery, ended.
type Restored struct {
	// Safety is the snapshot of what was there before the restore.
	Safety string
	// Undone: the workspace is as it was before the restore. Else the restore is complete.
	Undone bool
	// Kept are copies of settings files edited after the restore was interrupted.
	Kept []string
	// Untouched are the volumes the project has now and the snapshot does not.
	Untouched []string
}

type RestoreOptions struct {
	Progress Progress
	// Room is the free space under Docker's disk image, where that is a file of this machine that
	// grows; not asked when nil.
	Room func(context.Context) (int64, bool)
}

// Restore puts a snapshot in the workspace's place, after a safety snapshot of what is there. It
// fails with the workspace as it was, or, when that cannot be done either, with a *PendingError.
func (s Store) Restore(ctx context.Context, c *config.Config, id string, o RestoreOptions) (Restored, error) {
	var res Restored
	if c.IsVariant() {
		return res, errVariant()
	}
	release, err := s.lock()
	if err != nil {
		return res, err
	}
	defer release()
	if j, err := s.journal(); err != nil {
		return res, err
	} else if j != nil {
		return res, &PendingError{Started: j.Started, Safety: j.Safety}
	}
	ctx = run.PinDocker(ctx)
	s.tidy(ctx)
	target, err := s.Get(id)
	if err != nil {
		return res, err
	}
	if target.Root != c.HomeDir() || target.Project != c.Project {
		return res, errors.New(i18n.F("The snapshot is of the project %s in %s", target.Project, target.Root))
	}
	if err = s.check(ctx, target, o.Progress); err != nil {
		return res, err
	}
	e := s.engine()
	j := &journal{Started: time.Now().UTC(), Root: c.HomeDir(), Dir: linkedDir(c), Project: c.Project, Target: id}
	var before project
	var watch *mountWatch
	if target.Data {
		if j.Engine, err = engineID(ctx); err != nil {
			return res, err
		}
		if j.Engine != target.Engine {
			return res, errors.New(i18n.T("The snapshot's volumes are of another Docker engine. Open it as a new workspace instead"))
		}
		if before, err = atRest(ctx, c); err != nil {
			return res, err
		}
		if watch, err = e.watchMounts(ctx); err != nil {
			return res, err
		}
		defer watch.stop()
	}
	safety, stamps, err := s.take(ctx, c, Options{Data: target.Data, Progress: o.Progress}, slices.Sorted(maps.Keys(target.Files))...)
	if err != nil {
		return res, fmt.Errorf("%s: %w", i18n.T("The safety snapshot could not be taken; nothing was changed"), err)
	}
	res.Safety, j.Safety = safety.ID, safety.ID
	if err = s.check(ctx, safety, o.Progress); err != nil {
		return res, err
	}
	for _, v := range target.Volumes {
		_, there := before.volumes[v.Name]
		if exists, err := volumeExists(ctx, v.Name); err != nil {
			return res, err
		} else if exists != there {
			return res, errors.New(i18n.F("The volume %s is no longer the project's own", v.Name))
		}
		j.Volumes = append(j.Volumes, journalVolume{Name: v.Name, Key: v.Key, New: !there})
	}
	for _, n := range before.names() {
		if _, ok := target.volume(n); !ok {
			res.Untouched = append(res.Untouched, n)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(target.Files)) {
		now, err := hashIfThere(placeOf(c.HomeDir(), c.Root, n))
		if err != nil {
			return res, err
		}
		if now != safety.Files[n] {
			return res, errors.New(i18n.F("%s changed while the snapshot was taken. Try again", n))
		}
		if now != target.Files[n] {
			j.Files = append(j.Files, journalFile{n, now, target.Files[n]})
		}
	}
	if err = s.room(ctx, target, o.Room); err != nil {
		return res, err
	}
	for i, v := range j.Volumes {
		if !v.New {
			if j.Volumes[i].Rest, err = e.rest(ctx, v.Name); err != nil {
				return res, err
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return res, err
	}
	if err = s.write(j); err != nil {
		return res, err
	}
	err = s.exchange(ctx, c, j, target, before, stamps, watch, o.Progress)
	if err != nil {
		// Cancelled or not, going back runs to its end.
		undo, undoErr := s.settle(context.WithoutCancel(ctx), j, o.Progress)
		res.Undone, res.Kept = undoErr == nil, undo.Kept
		if undoErr != nil {
			return res, errors.Join(&PendingError{Started: j.Started, Safety: j.Safety}, err, undoErr)
		}
		return res, err
	}
	// In place. What is left cannot fail the restore; a leftover is cleared by Recover.
	if _, err = s.settle(context.WithoutCancel(ctx), j, o.Progress); err != nil {
		return res, errors.Join(&PendingError{Started: j.Started, Safety: j.Safety}, err)
	}
	return res, nil
}

// room refuses a restore Docker's disk has no space for, before anything is written to it.
func (s Store) room(ctx context.Context, target Snapshot, under func(context.Context) (int64, bool)) error {
	var need int64
	for _, v := range target.Volumes {
		need += v.Tree.Bytes + int64(v.Tree.Files)*4096
	}
	if need == 0 {
		return nil
	}
	free, err := s.engine().free(ctx)
	if err != nil {
		return err
	}
	if under != nil {
		if host, ok := under(ctx); ok {
			free = min(free, host-spare)
		}
	}
	if free < need {
		return errors.New(i18n.F("Not enough room on Docker's disk: the restore needs %s, %s are free", docker.FormatBytes(need), docker.FormatBytes(max(free, 0))))
	}
	return nil
}

// exchange does the restore up to the commit.
func (s Store) exchange(ctx context.Context, c *config.Config, j *journal, target Snapshot, before project, stamps map[string]string, watch *mountWatch, progress Progress) error {
	e := s.engine()
	alone := func() error {
		if !target.Data {
			return nil
		}
		now, err := atRest(ctx, c)
		if err != nil {
			return err
		}
		for _, v := range j.Volumes {
			if v.New {
				delete(now.volumes, v.Name)
			}
		}
		if !slices.Equal(now.names(), before.names()) {
			return errors.New(i18n.T("The workspace's volumes changed during the restore"))
		}
		return watch.check(ctx, target.Volumes)
	}
	var total, done int64
	for _, v := range target.Volumes {
		total += v.Tree.Bytes
	}
	// The long part: the data in use is not touched yet.
	for i, v := range target.Volumes {
		if j.Volumes[i].New {
			if err := makeVolume(ctx, v.Name, c.Project, v.Key); err != nil {
				return err
			}
		}
		count := progress.at("unpack", v.Name, 2*total)
		count(done)
		if err := e.unpack(ctx, s.archivePath(target.ID, v.Name), v.Name, stageScript, count); err != nil {
			return fmt.Errorf("%s: %w", v.Name, err)
		}
		done += v.Tree.Bytes
		reached("unpacked " + v.Key)
		count = progress.at("verify", v.Name, 2*total)
		count(done)
		got, err := e.tree(ctx, v.Name, stage+"/new", nil, count)
		if err != nil {
			return fmt.Errorf("%s: %w", v.Name, err)
		}
		if got.ID != v.Tree.ID {
			return errors.New(i18n.F("What was written to the volume %s does not read back the same", v.Name))
		}
		done += v.Tree.Bytes
	}
	if err := alone(); err != nil {
		return err
	}
	for _, v := range j.Volumes {
		if v.New {
			continue
		}
		if now, err := e.stamp(ctx, v.Name); err != nil {
			return err
		} else if now != stamps[v.Name] {
			return errors.New(i18n.F("Something wrote to the volume %s during the restore", v.Name))
		}
	}
	for _, v := range j.Volumes {
		progress.at("swap", v.Name, 0)
		if err := e.script(ctx, v.Name, swapScript); err != nil {
			return fmt.Errorf("%s: %w", v.Name, err)
		}
		reached("swapped " + v.Key)
	}
	progress.at("files", "", 0)
	for _, f := range j.Files {
		path := placeOf(j.Root, j.Dir, f.Path)
		if now, err := hashIfThere(path); err != nil {
			return err
		} else if now != f.Before {
			return errors.New(i18n.F("%s changed during the restore", f.Path))
		}
		if err := s.putFile(j.Target, f.Path, path); err != nil {
			return err
		}
		reached("file " + f.Path)
	}
	restored, err := config.Load(c.HomeDir())
	if err != nil {
		return err
	}
	if restored.Project != c.Project {
		return errors.New(i18n.F("The snapshot is of the project %s in %s", restored.Project, c.HomeDir()))
	}
	if err := installed(c.HomeDir()); err != nil {
		return err
	}
	if err := alone(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	j.Committed = true
	if err := s.write(j); err != nil {
		j.Committed = false
		return err
	}
	reached("committed")
	return nil
}

// Unread stands for the configuration of a workspace that does not load, for a restore to mend it.
func (s Store) Unread(root, id string) (*config.Config, error) {
	m, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	c := projectAt(root, m.Dir, m.Project)
	c.File = config.FileIn(root)
	return c, nil
}

// projectAt is what is known of a workspace without reading its rihtim.yaml.
func projectAt(root, dir, project string) *config.Config {
	if dir == "" {
		dir = root
	}
	return &config.Config{Root: dir, Home: root, Project: project}
}

// installed: the workspace has its data. Marked fresh, its first start would delete the volumes.
func installed(root string) error {
	store := state.NewStore(root)
	st, err := store.Load()
	if err != nil {
		return err
	}
	if st.Fresh {
		_, err = store.Update(func(st *state.State) { st.Fresh = false })
		return err
	}
	return store.WriteSwitchFiles()
}

// putFile puts a snapshot's copy of a settings file in place, with the mode of the one there.
func (s Store) putFile(id, name, path string) error {
	mode := os.FileMode(0o644)
	if filepath.Base(path) == config.EnvFile {
		mode = 0o600
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	// Through a link, to the file it names.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return copyFile(filepath.Join(s.Folder(id), filesDir, filepath.FromSlash(name)), path, mode)
}

// ErrOtherEngine: the engine in use is not the one the restore was interrupted on.
var ErrOtherEngine = errors.New("another Docker engine is in use than the one the restore was interrupted on")

// SameEngine gives ErrOtherEngine when Recover would without anyEngine.
func (s Store) SameEngine(ctx context.Context) error {
	j, err := s.journal()
	if err != nil || j == nil || len(j.Volumes) == 0 {
		return err
	}
	id, err := engineID(run.PinDocker(ctx))
	if err == nil && id != j.Engine {
		err = ErrOtherEngine
	}
	return err
}

// Recover ends an interrupted restore: the workspace is as before it, or, when it was interrupted
// after its last step, as restored. The project's containers must be at rest. It can be interrupted
// and run again as often as it takes. anyEngine: go on although the engine is another one, as after
// Docker was installed anew; missing volumes are made again from the safety snapshot.
func (s Store) Recover(ctx context.Context, anyEngine bool, progress Progress) (Restored, error) {
	release, err := s.lock()
	if err != nil {
		return Restored{}, err
	}
	defer release()
	j, err := s.journal()
	if err != nil {
		return Restored{}, err
	}
	if j == nil {
		return Restored{}, errors.New(i18n.T("No interrupted restore is left"))
	}
	ctx = run.PinDocker(ctx)
	if len(j.Volumes) > 0 {
		id, err := engineID(ctx)
		if err != nil {
			return Restored{}, err
		}
		if id != j.Engine && !anyEngine {
			return Restored{}, ErrOtherEngine
		}
		if err = s.engine().clear(ctx); err != nil {
			return Restored{}, err
		}
		if _, err = atRest(ctx, projectAt(j.Root, j.Dir, j.Project)); err != nil {
			return Restored{}, err
		}
	}
	return s.settle(ctx, j, progress)
}

// settle brings the workspace to one side of the journal's restore, and closes the journal.
func (s Store) settle(ctx context.Context, j *journal, progress Progress) (Restored, error) {
	res := Restored{Safety: j.Safety, Undone: !j.Committed}
	e := s.engine()
	if j.Committed {
		for _, v := range j.Volumes {
			if exists, err := volumeExists(ctx, v.Name); err != nil {
				return res, err
			} else if !exists {
				continue
			}
			if err := e.script(ctx, v.Name, dropScript); err != nil {
				return res, fmt.Errorf("%s: %w", v.Name, err)
			}
		}
		return res, s.closeJournal()
	}
	safety, err := s.Get(j.Safety)
	if err != nil {
		return res, err
	}
	for _, v := range j.Volumes {
		progress.at("undo", v.Name, 0)
		if err := s.undoVolume(ctx, j, v, safety, progress); err != nil {
			return res, fmt.Errorf("%s: %w", v.Name, err)
		}
		reached("undone " + v.Key)
	}
	for _, f := range j.Files {
		path := placeOf(j.Root, j.Dir, f.Path)
		now, err := hashIfThere(path)
		if err != nil {
			return res, err
		}
		if now == f.Before {
			continue
		}
		if now != "" && now != f.After && f.Path != state.Dir+"/state.json" {
			kept := path + time.Now().Format(".rihtim-20060102-150405")
			if err = copyFile(path, kept, 0o600); err != nil {
				return res, err
			}
			res.Kept = append(res.Kept, kept)
		}
		if f.Before == "" {
			err = os.Remove(path)
		} else {
			err = s.putFile(j.Safety, f.Path, path)
		}
		if err != nil {
			return res, err
		}
	}
	if err := state.NewStore(j.Root).WriteSwitchFiles(); err != nil {
		return res, err
	}
	return res, s.closeJournal()
}

func (s Store) undoVolume(ctx context.Context, j *journal, v journalVolume, safety Snapshot, progress Progress) error {
	e := s.engine()
	exists, err := volumeExists(ctx, v.Name)
	if err != nil {
		return err
	}
	// It had not been made yet, or holds only what the restore put there.
	if v.New {
		if !exists {
			return nil
		}
		_, err = query(ctx, "volume", "rm", v.Name)
		return err
	}
	if exists {
		if err = e.script(ctx, v.Name, undoScript); err != nil {
			return err
		}
		if now, err := e.rest(ctx, v.Name); err != nil {
			return err
		} else if now == v.Rest {
			return nil
		}
	} else if err = makeVolume(ctx, v.Name, j.Project, v.Key); err != nil {
		return err
	}
	// The volume was written to since, or is gone: its data comes from the safety snapshot, in the
	// same steps, so stopping here loses nothing either.
	saved, ok := safety.volume(v.Name)
	if !ok {
		return errors.New(i18n.T("The snapshot is damaged"))
	}
	if now, err := e.tree(ctx, v.Name, ".", nil, progress.at("verify", v.Name, saved.Tree.Bytes)); err != nil {
		return err
	} else if now.ID == saved.Tree.ID {
		return nil
	}
	if err = s.check(ctx, Snapshot{ID: safety.ID, Volumes: []Volume{saved}}, progress); err != nil {
		return err
	}
	if err = e.unpack(ctx, s.archivePath(safety.ID, v.Name), v.Name, stageScript, progress.at("unpack", v.Name, saved.Tree.Bytes)); err != nil {
		return err
	}
	if now, err := e.tree(ctx, v.Name, stage+"/new", nil, progress.at("verify", v.Name, saved.Tree.Bytes)); err != nil {
		return err
	} else if now.ID != saved.Tree.ID {
		return errors.New(i18n.F("What was written to the volume %s does not read back the same", v.Name))
	}
	return e.script(ctx, v.Name, swapScript+"\ncd /; "+dropScript)
}

// Interrupted is the project of the interrupted restore, "" when only settings were restored.
func (s Store) Interrupted() (project string, err error) {
	j, err := s.journal()
	if err != nil {
		return "", err
	}
	if j == nil {
		return "", errors.New(i18n.T("No interrupted restore is left"))
	}
	if len(j.Volumes) == 0 {
		return "", nil
	}
	return j.Project, nil
}
