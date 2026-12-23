package lab

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// In-place restore requires identical input paths, an offline project and a
// verified safety capture. A mismatched manifest can never add a write target.
func compatible(a, b Snapshot) bool {
	if a.Root != b.Root || a.Project != b.Project || a.Engine != b.Engine || len(a.Files) != len(b.Files) || !slices.Equal(a.Volumes, b.Volumes) {
		return false
	}
	for n := range a.Files {
		if _, ok := b.Files[n]; !ok {
			return false
		}
	}
	return true
}

func replaceInput(work, archive *os.Root, n, previous, want string) error {
	current, e := digest(work, n, nil)
	if e != nil || current != previous {
		return fmt.Errorf("input changed: %s", n)
	}
	if current == want {
		return nil
	}
	original, e := work.Lstat(n)
	if e != nil {
		return e
	}
	f, e := archive.Open("workspace/" + n)
	if e != nil {
		return e
	}
	defer f.Close()
	tmp := filepath.ToSlash(filepath.Join(filepath.Dir(n), ".rihtim-"+rand.Text()))
	dst, e := work.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer work.Remove(tmp)
	_, write := io.Copy(dst, f)
	if e = errors.Join(write, dst.Sync(), dst.Close()); e != nil {
		return e
	}
	sum, e := digest(work, tmp, nil)
	if e != nil || sum != want {
		return errors.New("staged configuration checksum mismatch")
	}
	if e = work.Chmod(tmp, original.Mode().Perm()); e != nil {
		return e
	}
	current, e = digest(work, n, nil)
	if e != nil || current != previous {
		return errors.New("configuration changed before activation")
	}
	return work.Rename(tmp, n)
}

func archiveTree(dir, n string) (string, error) {
	f, e := os.Open(filepath.Join(dir, "volumes", n+".tar.gz"))
	if e != nil {
		return "", e
	}
	defer f.Close()
	return treeID(f)
}

// helpers are the names of the containers this process started for its own work.
var helpers sync.Map

func helperName() string {
	name := "rihtim-restore-" + strings.ToLower(rand.Text())
	helpers.Store(name, nil)
	return name
}

// discard removes a helper whose docker client failed or was killed: the container itself goes on
// without its client. It returns once the engine no longer lists it.
func (d engine) discard(helper string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for {
		_, _ = d.query(ctx, "rm", "-f", helper)
		left, e := d.query(ctx, "ps", "-aq", "--filter", "name=^/"+helper+"$")
		if e == nil && left == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("helper container %s may still be running", helper)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (d engine) readVolume(ctx context.Context, image, name string) (tree, error) {
	helper := helperName()
	read := run.Command(ctx, "docker", "run", "--rm", "--name", helper, "--network=none", "--read-only", "--mount", "type=volume,src="+name+",dst=/data,readonly,volume-nocopy", image, "tar", "cf", "-", "-C", "/data", ".")
	read.Env = d.env
	pipe, e := read.StdoutPipe()
	if e != nil {
		return tree{}, e
	}
	if e = read.Start(); e != nil {
		return tree{}, e
	}
	got, e := readTree(pipe)
	pipe.Close()
	if e = errors.Join(e, read.Wait()); e != nil {
		return tree{}, errors.Join(e, d.discard(helper))
	}
	return got, nil
}

// volumeTree is the identity of what a volume holds.
func (d engine) volumeTree(ctx context.Context, image, name string) (string, error) {
	got, e := d.readVolume(ctx, image, name)
	if e == nil && got.manual != "" {
		e = manualEntry(got.manual)
	}
	if e != nil {
		return "", e
	}
	return got.id, nil
}

// The temporary subdirectory is on the same filesystem. Extraction completes
// before moving any live entries; until then a failure (a full disk) removes the stage, afterwards
// it holds live data and stays. A fresh safety archive is kept outside Docker.
const swapVolume = `set -eu
cd /data
stage=$(mktemp -d .rihtim-stage-XXXXXXXX)
trap 'rm -rf -- "$stage"' EXIT
mkdir "$stage/new" "$stage/old"
tar xzpf - -C "$stage/new"
test ! -e "$stage/new/$stage"
trap - EXIT
for item in .[!.]* ..?* *; do
  [ -e "$item" ] || continue
  [ "$item" = "$stage" ] || mv -- "$item" "$stage/old/"
done
for item in "$stage/new"/.[!.]* "$stage/new"/..?* "$stage/new"/*; do
  [ -e "$item" ] || continue
  mv -- "$item" .
done
chown "$(stat -c '%u:%g' "$stage/new")" .
chmod "$(stat -c '%a' "$stage/new")" .
rm -rf -- "$stage"`

func (d engine) installVolume(ctx context.Context, image, name, dir, want string) error {
	f, e := os.Open(filepath.Join(dir, "volumes", name+".tar.gz"))
	if e != nil {
		return e
	}
	defer f.Close()
	sum, e := treeID(f)
	if e != nil {
		return fmt.Errorf("cannot read the replacement archive of %s: %w", name, e)
	}
	if sum != want {
		return fmt.Errorf("replacement archive checksum mismatch: %s", name)
	}
	if _, e = f.Seek(0, 0); e != nil {
		return e
	}
	helper := helperName()
	cmd := run.Command(ctx, "docker", "run", "--rm", "-i", "--name", helper, "--network=none", "--read-only", "--mount", "type=volume,src="+name+",dst=/data,volume-nocopy", image, "sh", "-ec", swapVolume)
	cmd.Env = d.env
	cmd.Stdin = f
	if e = cmd.Run(); e != nil {
		return errors.Join(fmt.Errorf("volume activation %s: %w", name, e), d.discard(helper))
	}
	got, e := d.volumeTree(ctx, image, name)
	if e != nil {
		return fmt.Errorf("cannot read volume %s back to verify it: %w", name, e)
	}
	if got != want {
		return fmt.Errorf("restored volume checksum mismatch: %s", name)
	}
	return nil
}

// revertVolume puts the safety copy back. A volume that still holds it is left alone: writing it
// again needs room for a second copy, which a full disk does not have.
func (d engine) revertVolume(ctx context.Context, image, name, dir, want string) error {
	if got, e := d.volumeTree(ctx, image, name); e == nil && got == want {
		return nil
	}
	return d.installVolume(ctx, image, name, dir, want)
}

func (s ArchiveStore) InPlace(ctx context.Context, c *config.Config, id, confirm string, validate func() error) (string, error) {
	if c.IsVariant() || confirm != c.Project || confirm == "" {
		return "", errors.New("enter the exact project name; variants must be restored separately")
	}
	target, e := s.read(c.Root, c.Project, id)
	if e != nil {
		return "", e
	}
	if e = target.restorable(); e != nil {
		return "", e
	}
	lock := filepath.Join(s.Base, ".in-place")
	journal, e := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", errors.New("restore in progress or interrupted; inspect .in-place before retrying")
	}
	keep := false
	defer func() {
		journal.Close()
		if !keep {
			os.Remove(lock)
		}
	}()
	d := engine{run.DockerEnv()}
	var fingerprint strings.Builder
	var image string
	var watch *mountWatch
	budget := patience(0)
	offline := func(ctx context.Context) error {
		if len(target.Volumes) == 0 {
			ids, e := d.query(ctx, "ps", "-q", "--filter", "label=com.docker.compose.project="+c.Project)
			if e != nil || ids != "" {
				return errors.New("stop project containers before restoring")
			}
			return nil
		}
		engineID, e := d.query(ctx, "info", "--format", "{{.ID}}")
		if e != nil || engineID != target.Engine {
			return errors.New("wrong Docker engine")
		}
		var current strings.Builder
		names, _, e := d.offline(ctx, c, &current)
		if e != nil || !slices.Equal(names, target.Volumes) {
			return errors.New("volume identities or container state changed")
		}
		if fingerprint.Len() == 0 {
			fingerprint.WriteString(current.String())
		}
		if fingerprint.String() != current.String() {
			return errors.New("containers changed during restore")
		}
		return nil
	}
	if e = offline(ctx); e != nil {
		return "", e
	}
	if len(target.Volumes) > 0 {
		if image, e = d.helper(ctx); e != nil {
			return "", e
		}
		size, e := d.size(ctx, image, target.Volumes)
		if e != nil {
			return "", e
		}
		budget = patience(size + target.bytes(s))
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
		if watch, e = d.watchMounts(ctx, image, target.Volumes); e != nil {
			return "", e
		}
		defer watch.stop()
		// Whoever was there before the watch is still seen by the engine.
		if e = offline(ctx); e != nil {
			return "", e
		}
	}
	alone := func() error {
		if watch == nil {
			return nil
		}
		return watch.check(ctx)
	}
	targetDir, e := s.Restore(c.Root, c.Project, id)
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(targetDir)
	if st, e := state.NewStore(filepath.Join(targetDir, "workspace")).Load(); e != nil || st.Fresh {
		return "", errors.New("invalid or fresh state; use isolated restore")
	}
	safety, e := s.Capture(ctx, c, len(target.Volumes) > 0, validate)
	if e != nil {
		return "", e
	}
	if e = safety.restorable(); e != nil {
		return "", e
	}
	if !compatible(target, safety) {
		return "", errors.New("inputs or volumes differ; use isolated recovery")
	}
	backupDir, e := s.Restore(c.Root, c.Project, safety.ID)
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(backupDir)
	work, e := os.OpenRoot(c.Root)
	if e != nil {
		return "", e
	}
	defer work.Close()
	src, e := os.OpenRoot(targetDir)
	if e != nil {
		return "", e
	}
	defer src.Close()
	old, e := os.OpenRoot(backupDir)
	if e != nil {
		return "", e
	}
	defer old.Close()
	var paths []string
	for k := range target.Files {
		if n, ok := strings.CutPrefix(k, "workspace/"); ok && target.Files[k] != safety.Files[k] {
			paths = append(paths, n)
		}
	}
	slices.Sort(paths)
	next, prev := map[string]string{}, map[string]string{}
	for _, n := range target.Volumes {
		if next[n], e = archiveTree(targetDir, n); e != nil {
			return "", e
		}
		if prev[n], e = archiveTree(backupDir, n); e != nil {
			return "", e
		}
	}
	if _, e = fmt.Fprintf(journal, "target=%s\nsafety=%s\n", id, safety.ID); e != nil {
		return "", e
	}
	if e = journal.Sync(); e != nil {
		return "", e
	}
	if e = validate(); e != nil {
		return "", e
	}
	if e = errors.Join(offline(ctx), alone()); e != nil {
		return "", e
	}
	// From here on only a finished restore or a clean rollback removes the journal.
	keep = true
	var files, volumes []string
	rollback := func(cause error) (string, error) {
		clean, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		var undo error
		for _, n := range files {
			key := "workspace/" + n
			undo = errors.Join(undo, replaceInput(work, old, n, target.Files[key], safety.Files[key]))
		}
		for _, n := range volumes {
			if err := offline(clean); err != nil {
				undo = errors.Join(undo, err)
				break
			}
			undo = errors.Join(undo, d.revertVolume(clean, image, n, backupDir, prev[n]))
		}
		if len(files) > 0 {
			undo = errors.Join(undo, state.NewStore(c.Root).WriteSwitchFiles())
		}
		keep = undo != nil
		if keep {
			return "", fmt.Errorf("manual recovery required, safety snapshot %s: %w", safety.ID, errors.Join(cause, undo))
		}
		return "", fmt.Errorf("restore cancelled, safety snapshot %s: %w", safety.ID, cause)
	}
	for _, n := range target.Volumes {
		if next[n] == prev[n] {
			continue
		}
		if e = offline(ctx); e != nil {
			return rollback(e)
		}
		before, err := d.volumeTree(ctx, image, n)
		if err != nil {
			return rollback(fmt.Errorf("cannot read volume %s before writing it: %w", n, err))
		}
		if before != prev[n] {
			return rollback(errors.New("volume contents changed since safety backup"))
		}
		stamp, err := d.stamps(ctx, image, []string{n})
		if err != nil {
			return rollback(err)
		}
		if stamp[n] != safety.stamps[n] {
			return rollback(fmt.Errorf("volume %s was written to since the safety backup", n))
		}
		volumes = append(volumes, n)
		if e = d.installVolume(ctx, image, n, targetDir, next[n]); e != nil {
			return rollback(e)
		}
	}
	if e = validate(); e != nil {
		return rollback(e)
	}
	for _, n := range paths {
		key := "workspace/" + n
		if e = replaceInput(work, src, n, safety.Files[key], target.Files[key]); e != nil {
			return rollback(e)
		}
		files = append(files, n)
	}
	if e = errors.Join(offline(ctx), alone()); e != nil {
		return rollback(e)
	}
	restored, e := config.Load(c.Root)
	if e != nil || restored.Project != c.Project || restored.IsVariant() {
		return rollback(errors.New("restored configuration failed validation"))
	}
	for _, n := range paths {
		got, e := digest(work, n, nil)
		if e != nil || got != target.Files["workspace/"+n] {
			return rollback(errors.New("configuration read-back mismatch"))
		}
	}
	if e = state.NewStore(c.Root).WriteSwitchFiles(); e != nil {
		return rollback(e)
	}
	keep = false
	return safety.ID, nil
}
