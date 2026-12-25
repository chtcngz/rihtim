package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// RestoreOptions says how RestoreVolume treats the data a volume holds now.
type RestoreOptions struct {
	// SafetyBackupDir, when set, gets an archive of the volume as it is before anything is replaced,
	// so a restore of the wrong file can itself be undone.
	SafetyBackupDir string `json:"safetyBackupDir,omitempty"`
}

// RestoreResult reports a finished restore.
type RestoreResult struct {
	Volume string `json:"volume"`
	Source string `json:"source"`
	// SafetyBackup is the archive of the data the volume held before, when one was asked for.
	SafetyBackup *BackupArtifact `json:"safetyBackup,omitempty"`
	// Restarted lists the containers stopped for the restore and started again after it.
	Restarted []string `json:"restarted,omitempty"`
}

// SafetyBackupDir is where the app keeps the copy of a volume's data taken just before a restore
// replaced it: apart from the scheduled backups, so their retention never prunes it.
func SafetyBackupDir() string {
	return filepath.Join(DefaultBackupDir(), "before-restore")
}

// Archives lists the local archives of volume, newest first: those in dir (DefaultBackupDir when
// empty) and in the local folder of every saved job that backs the volume up.
func (m *Manager) Archives(volume, dir string) []BackupArtifact {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultBackupDir()
	}
	dirs := []string{dir, SafetyBackupDir()}
	for _, j := range m.List() {
		if j.Destination.Type != "" && j.Destination.Type != "local" {
			continue
		}
		for _, v := range j.Volumes {
			if v == volume {
				d := j.Destination.LocalDir
				if d == "" {
					d = DefaultBackupDir()
				}
				dirs = append(dirs, d)
				break
			}
		}
	}
	return listArchives(volume, dirs)
}

// archiveName matches what backupVolume writes: <volume>-YYYYMMDD-HHMMSS.tar.gz.
func archiveNamePattern(volume string) *regexp.Regexp {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(sanitizeFileToken(volume)) + `-(\d{8}-\d{6})\.tar\.gz$`)
}

func listArchives(volume string, dirs []string) []BackupArtifact {
	re := archiveNamePattern(volume)
	seen := map[string]bool{}
	var out []BackupArtifact
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		entries, err := os.ReadDir(abs)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			mt := re.FindStringSubmatch(e.Name())
			if mt == nil {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			created, err := time.ParseInLocation("20060102-150405", mt[1], time.Local)
			if err != nil {
				created = info.ModTime()
			}
			out = append(out, BackupArtifact{Volume: volume, Location: filepath.Join(abs, e.Name()), Size: info.Size(), CreatedAt: created})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].Location > out[j].Location
	})
	return out
}

// RestoreVolume replaces everything in volume with the contents of the tar.gz archive at source.
//
// The archive is read through first, so a damaged or wrong file is refused before the volume is
// touched. The running containers that mount the volume are stopped for the restore (they would
// otherwise write into, or read, half-replaced data) and started again after it, whether or not it
// worked.
func (m *Manager) RestoreVolume(ctx context.Context, volume, source string, opts RestoreOptions) (RestoreResult, error) {
	res := RestoreResult{Volume: volume, Source: source}
	if strings.TrimSpace(volume) == "" {
		return res, errors.New("volume name is required")
	}
	if strings.TrimSpace(source) == "" {
		return res, errors.New("choose a backup file to restore")
	}
	if err := checkArchive(source); err != nil {
		return res, fmt.Errorf("%s is not a backup that can be restored: %w", filepath.Base(source), err)
	}

	m.mu.RLock()
	stopUsers, extract, archive, onAudit := m.stopUsers, m.extract, m.archive, m.onAudit
	m.mu.RUnlock()

	err := func() error {
		if stopUsers != nil {
			ids, err := stopUsers(ctx, volume)
			if len(ids) > 0 {
				res.Restarted = ids
				defer m.startAgain(ctx, ids)
			}
			if err != nil {
				return fmt.Errorf("stop containers using %s: %w", volume, err)
			}
		}
		if opts.SafetyBackupDir != "" {
			// The containers are stopped already: this copy is consistent.
			art, err := m.backupVolume(ctx, volume, BackupDestination{Type: "local", LocalDir: opts.SafetyBackupDir}, 0, archive)
			switch {
			case errors.Is(err, errNoVolume): // it was removed: no data to keep, the restore makes it again
			case err != nil:
				return fmt.Errorf("back up the current data first: %w", err)
			default:
				res.SafetyBackup = &art
			}
		}
		f, err := os.Open(source)
		if err != nil {
			return err
		}
		defer f.Close()
		return extract(ctx, volume, f)
	}()

	if onAudit != nil {
		if err != nil {
			onAudit("restore", volume, "error", err.Error())
		} else {
			onAudit("restore", volume, "ok", "from "+source)
		}
	}
	return res, err
}

// checkArchive reads a tar.gz through to its end.
func checkArchive(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	for {
		_, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return err
		}
	}
}

// restoreStage is the folder in the volume a restore unpacks into; one that was cut leaves it behind.
const restoreStage = ".rihtim-restore"

// extractScript unpacks the archive on its input beside the data of the volume at $1 and only then
// exchanges the two, by renames: an archive that ends early, a full disk, or Docker or Rıhtım going
// away midway leaves the data as it was. An exchange that fails is taken back; one that was cut (the
// machine went off within those renames) leaves the old data in old/, and the next restore puts it back
// before it begins. The volume's own folder gets the archive's owner and mode.
//
// "exchanged" is there once all of the old data is in old/: what is beside the stage is then new.
const extractScript = `set -e
cd "$1"
stage=.rihtim-restore
putback() {
	[ -d $stage/old ] || return 0
	if [ -e $stage/exchanged ]; then
		find . -mindepth 1 -maxdepth 1 ! -name $stage -exec rm -rf {} + || return 1
	fi
	find $stage/old -mindepth 1 -maxdepth 1 -exec mv {} . \; || return 1
	[ -z "$(ls -A $stage/old)" ]
}
putback
rm -rf $stage
mkdir -p $stage/new $stage/old
trap 'if putback; then rm -rf $stage; fi' EXIT
tar xzf - -C $stage/new
sync
find . -mindepth 1 -maxdepth 1 ! -name $stage -exec mv {} $stage/old/ \;
[ -z "$(find . -mindepth 1 -maxdepth 1 ! -name $stage)" ]
touch $stage/exchanged
find $stage/new -mindepth 1 -maxdepth 1 -exec mv {} . \;
[ -z "$(ls -A $stage/new)" ]
chown "$(stat -c %u:%g $stage/new)" .
chmod "$(stat -c %a $stage/new)" .
mv $stage/old $stage/replaced
`

// defaultExtractVolume replaces what the volume holds with the archive read from r, in a throwaway
// container.
func defaultExtractVolume(ctx context.Context, volumeName string, r io.Reader) error {
	var stderr bytes.Buffer
	cmd := run.Command(ctx, "docker", "run", "--rm", "-i", "-v", volumeName+":/restore-dst", archiveImage,
		"sh", "-c", extractScript, "sh", "/restore-dst")
	cmd.Stdin = r
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restore volume %s: %w: %s", volumeName, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
