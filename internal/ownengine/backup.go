package ownengine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/shirou/gopsutil/v4/disk"
)

// A backup is everything in the engine in one file, for another computer or for after an accident:
// Docker's data as it is on the engine's disk, and its daemon.json. The engine is stopped while its data
// is read, so that a database's files belong together. Putting one back unpacks it beside the data that
// is there while the engine still runs; then the two change places by renames, and change back where
// Docker does not start on it.
//
// The file is an ordinary .tar.zst: what Rıhtım wants to know of it stands before and after the data in
// frames that zstd leaves out. So it can be opened without Rıhtım too.

// Kinds of a Setup, and of a Job.
const (
	KindBackup  = "backup"
	KindRestore = "restore"
)

// Their steps beside StepComputer, StepSwitch, StepTry and StepAgain.
const (
	StepCopy   = "copy"   // stopped, the data written to the file, started
	StepVerify = "verify" // the file is whole
	StepUnpack = "unpack" // beside the data that is there
	StepUndo   = "undo"   // something failed: the data before is back
)

// Codes of what is wrong with a file, or with where it goes to.
const (
	NoBackup    = "backup"       // not one of Rıhtım's, or not whole
	NewerBackup = "backup-newer" // of a Docker this one cannot read
	NoRoom      = "backup-room"  // the drive it is written to is full
	TooLarge    = "backup-large" // that drive takes no file of this size (FAT32)
)

const (
	partial = ".part"
	// A frame zstd skips begins with one of sixteen numbers.
	headMagic, tailMagic = 0x184D2A5B, 0x184D2A5C
	backupFormat         = 1
	headLimit            = 16 << 20
	tailSize             = 8 + sha256.Size
	// restoreFree is left on the drive beside what a restore unpacks.
	restoreFree = 2 << 30

	dockerNew    = dockerData + ".new"
	dockerBefore = dockerData + ".before"
	daemonFile   = "/etc/docker/daemon.json"
)

// Backup is what a file says of itself.
type Backup struct {
	Format int       `json:"format"`
	Made   time.Time `json:"made"`
	// Docker's version its data is of.
	Docker string `json:"docker"`
	// How much the data is, unpacked.
	Data int64 `json:"data"`
	// How much there is of each.
	Containers int `json:"containers"`
	Images     int `json:"images"`
	Volumes    int `json:"volumes"`
	// The containers that ran, by their IDs.
	Ran []string `json:"ran,omitempty"`
	// daemon.json; "" when there was none.
	Config string `json:"config,omitempty"`
}

func frame(magic uint32, content []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, magic)
	return append(binary.LittleEndian.AppendUint32(b, uint32(len(content))), content...)
}

// readFrame gives the content of the frame r begins with.
func readFrame(r io.Reader, magic uint32, limit int) ([]byte, bool) {
	var h [8]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || binary.LittleEndian.Uint32(h[:]) != magic {
		return nil, false
	}
	n := binary.LittleEndian.Uint32(h[4:])
	if int64(n) > int64(limit) {
		return nil, false
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err == nil
}

// ReadBackup tells what a file is a backup of. That its data is whole is seen only by reading all of it.
func ReadBackup(path string) (Backup, error) {
	f, err := os.Open(path)
	if err != nil {
		return Backup{}, err
	}
	defer f.Close()
	b, _, err := readBackup(f)
	return b, err
}

// readBackup leaves f where the data begins, and gives the sum the file has to have.
func readBackup(f *os.File) (b Backup, sum []byte, err error) {
	none := &Problem{Code: NoBackup, Text: "this file is not a backup of Rıhtım's Docker engine"}
	head, ok := readFrame(f, headMagic, headLimit)
	if !ok || json.Unmarshal(head, &b) != nil || b.Format == 0 {
		return b, nil, none
	}
	if b.Format > backupFormat {
		return b, nil, &Problem{Code: NewerBackup, Text: "this backup was made by a newer Rıhtım"}
	}
	st, err := f.Stat()
	if err != nil {
		return b, nil, err
	}
	begin := int64(8 + len(head))
	if st.Size() < begin+tailSize {
		return b, nil, cutShort()
	}
	sum, ok = readFrame(io.NewSectionReader(f, st.Size()-tailSize, tailSize), tailMagic, sha256.Size)
	if !ok || len(sum) != sha256.Size {
		return b, nil, cutShort()
	}
	_, err = f.Seek(begin, io.SeekStart)
	return b, sum, err
}

func cutShort() error {
	return &Problem{Code: NoBackup, Text: "this backup is not whole: its end is missing"}
}

// Backup writes everything in the engine to the file at path.
func (i *Installer) Backup(ctx context.Context, path string) error {
	if err := i.unfinished(ctx); err != nil {
		return err
	}
	i.setup = Setup{Kind: KindBackup, To: path}
	b := Backup{Format: backupFormat}
	if err := i.steps(ctx, []step{{StepComputer, func(ctx context.Context, _ *Step) error {
		if !i.runs(ctx) {
			return errors.New("Rıhtım's Docker engine has to run for this: start it first")
		}
		// Whether the file can be written there at all.
		f, err := os.OpenFile(path+partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		f.Close()
		_ = os.Remove(path + partial)
		if err := i.measure(ctx); err != nil {
			return err
		}
		// How small it gets is not known. Images hardly do, databases do.
		if free, err := freeAt(filepath.Dir(path)); err == nil && free < i.data/4 {
			return &Problem{Code: NoRoom, Text: fmt.Sprintf("%.1f GB is free there, and Docker's data is %.1f GB", gb(free), gb(i.data))}
		}
		return i.describe(ctx, &b)
	}}}); err != nil {
		return i.failed(err)
	}
	j := &Job{Kind: KindBackup, To: path}
	if err := i.begin(ctx, j); err != nil {
		return i.failed(err)
	}
	b.Ran = j.Containers
	err := i.steps(ctx, []step{{StepCopy, func(ctx context.Context, s *Step) error { return i.writeBackup(ctx, s, b, path) }}})
	if err != nil {
		i.say("%v", err)
	}
	// Seen through even when the task is cancelled.
	on := context.WithoutCancel(ctx)
	var late error
	if e := i.steps(on, []step{{StepAgain, func(ctx context.Context, _ *Step) error {
		if e := i.start(ctx); e != nil {
			return e
		}
		late = i.again(ctx, j.Containers)
		return i.mark(func(m *marker) { m.Job = nil })
	}}}); e != nil {
		return i.failed(errors.Join(err, e))
	}
	if err != nil {
		return i.failed(err)
	}
	i.notes(late)
	i.events().Add("backup", nil)
	return nil
}

// unfinished finishes what was cut short before anything else is begun.
func (i *Installer) unfinished(ctx context.Context) error {
	if !versionsIn(i.Dir).Unfinished {
		return nil
	}
	return i.Resume(ctx)
}

// notes has what went well tell what did not.
func (i *Installer) notes(err error) {
	if err != nil {
		i.say("%v", err)
		i.setup.Notes = strings.Split(err.Error(), "\n")
		i.show()
	}
}

func gb(n int64) float64 { return float64(n) / (1 << 30) }

// freeAt is what is free on the drive of a folder; replaced in tests.
var freeAt = func(dir string) (int64, error) {
	u, err := disk.Usage(dir)
	if err != nil {
		return 0, err
	}
	return int64(u.Free), nil
}

// describe fills in what is known while the engine runs.
func (i *Installer) describe(ctx context.Context, b *Backup) error {
	b.Data = i.data
	out, err := i.Docker(ctx, nil, "version", "--format", "{{.Server.Version}}")
	if err != nil {
		return err
	}
	b.Docker = strings.TrimSpace(out)
	for n, args := range map[*int][]string{
		&b.Containers: {"ps", "-aq"}, &b.Images: {"images", "-aq", "--no-trunc"}, &b.Volumes: {"volume", "ls", "-q"},
	} {
		if out, err = i.Docker(ctx, nil, args...); err != nil {
			return err
		}
		seen := map[string]bool{} // an image has a line for each of its names
		for _, id := range strings.Fields(out) {
			seen[id] = true
		}
		*n = len(seen)
	}
	b.Config, err = i.inside(ctx, nil, "[ ! -e "+daemonFile+" ] || cat "+daemonFile)
	return err
}

// writeBackup stops the engine and writes the file; it has its name only when it is whole.
func (i *Installer) writeBackup(ctx context.Context, s *Step, b Backup, path string) error {
	part := path + partial
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	defer out.Close()
	if err := i.stop(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b.Made = time.Now()
	head, err := json.Marshal(b)
	if err != nil {
		return err
	}
	i.say("%s (%d MB)", path, i.data>>20)
	sum := sha256.New()
	to := &counted{w: io.MultiWriter(out, sum), tell: func(int64) {}}
	err = func() error {
		if _, err := to.Write(frame(headMagic, head)); err != nil {
			return err
		}
		z, err := zstd.NewWriter(to)
		if err != nil {
			return err
		}
		if err := errors.Join(i.copyData(ctx, s, z), z.Close()); err != nil {
			return err
		}
		_, err = out.Write(frame(tailMagic, sum.Sum(nil)))
		return err
	}()
	if to.err != nil {
		return cannotWrite(to.err)
	}
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return cannotWrite(err)
	}
	return os.Rename(part, path)
}

// cannotWrite gives Windows' reasons, whose words are in its own language, a code.
func cannotWrite(err error) error {
	var no syscall.Errno
	if !errors.As(err, &no) {
		return err
	}
	full, large := no == syscall.ENOSPC, no == syscall.EFBIG
	if goruntime.GOOS == "windows" {
		full, large = no == 112 || no == 39, no == 223 // ERROR_DISK_FULL, ERROR_HANDLE_DISK_FULL, ERROR_FILE_TOO_LARGE
	}
	switch {
	case full:
		return &Problem{Code: NoRoom, Text: "the drive the backup is written to is full: " + err.Error()}
	case large:
		return &Problem{Code: TooLarge, Text: "the drive the backup is written to does not take a file this large: " + err.Error()}
	}
	return err
}

// Restore puts the backup at path in the place of everything in the engine.
func (i *Installer) Restore(ctx context.Context, path string) error {
	if err := i.unfinished(ctx); err != nil {
		return err
	}
	i.setup = Setup{Kind: KindRestore, To: path}
	f, err := os.Open(path)
	if err != nil {
		return i.failed(err)
	}
	defer f.Close()
	b, sum, err := readBackup(f)
	if err != nil {
		return i.failed(err)
	}
	j := &Job{Kind: KindRestore, To: path}
	if err := i.steps(ctx, []step{
		{StepComputer, func(ctx context.Context, _ *Step) error { return i.fits(ctx, b) }},
		{StepVerify, func(ctx context.Context, s *Step) error { return i.verify(ctx, s, f, sum) }},
		{StepUnpack, func(ctx context.Context, s *Step) error {
			// What an earlier one left is of no use to this one, and swapBack would take it for the data before.
			if _, err := i.inside(ctx, nil, swapDone); err != nil {
				return err
			}
			if err := i.begin(ctx, j); err != nil {
				return err
			}
			return i.unpackBeside(ctx, s, f, b)
		}},
	}); err != nil {
		if readMarker(i.marker()).Job != nil { // nothing took the place of anything, and the engine runs
			on := context.WithoutCancel(ctx)
			if _, e := i.inside(on, nil, swapBack); e != nil {
				i.say("%v", e)
			}
			_ = i.mark(func(m *marker) { m.Job = nil })
		}
		return i.failed(err)
	}
	// Once the engine is asked to stop it is seen through.
	return i.settle(context.WithoutCancel(ctx), j, b.Ran, false)
}

// fits tells whether this engine can take the backup.
func (i *Installer) fits(ctx context.Context, b Backup) error {
	if !i.runs(ctx) {
		return errors.New("Rıhtım's Docker engine has to run for this: start it first")
	}
	now := versionsIn(i.Dir).Now
	if newer(b.Docker, now) {
		return &Problem{Code: NewerBackup, Text: fmt.Sprintf("this backup is of Docker %s, and Docker %s cannot read it", b.Docker, now)}
	}
	if err := i.measure(ctx); err != nil { // for its tar
		return err
	}
	_, _, free, err := i.Computer.Check()
	if err != nil {
		return err
	}
	if needs := b.Data + restoreFree; free < needs {
		return &Problem{Code: DiskFull, Text: fmt.Sprintf("%.1f GB is free on the disk, and putting the backup back needs %.1f GB", gb(free), gb(needs))}
	}
	return nil
}

// newer: data of a later main version may have a form this one does not read.
func newer(of, now string) bool {
	a, err := strconv.Atoi(major(of))
	b, err2 := strconv.Atoi(major(now))
	return err != nil || err2 != nil || a > b
}

// reading counts what is read of a file, and ends with its context.
type reading struct {
	ctx  context.Context
	r    io.Reader
	tell *counted
}

func (r *reading) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	_, _ = r.tell.Write(p[:n])
	return n, err
}

// progress has s show how much of total was read.
func (i *Installer) progress(ctx context.Context, s *Step, r io.Reader, total int64) io.Reader {
	s.Total = total
	return &reading{ctx, r, &counted{w: io.Discard, tell: func(n int64) { s.Done = min(n, total); i.show() }}}
}

// verify reads the whole file once, before anything is changed.
func (i *Installer) verify(ctx context.Context, s *Step, f *os.File, want []byte) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	size := st.Size() - tailSize
	var sum hash.Hash = sha256.New()
	if _, err := io.CopyBuffer(sum, i.progress(ctx, s, io.NewSectionReader(f, 0, size), size), make([]byte, 1<<20)); err != nil {
		return err
	}
	if !bytes.Equal(sum.Sum(nil), want) {
		return &Problem{Code: NoBackup, Text: "this backup is damaged: it is not what was written"}
	}
	return nil
}

// unpacked is said after everything was: wsl.exe may tell a failure for a command that went well.
const unpacked = "rihtim: unpacked"

// unpackBeside unpacks the data beside what the engine works on.
func (i *Installer) unpackBeside(ctx context.Context, s *Step, f *os.File, b Backup) error {
	z, err := zstd.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	defer z.Close()
	// An engine nobody uses is closed, and its distribution with it.
	stays, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for t := time.NewTicker(30 * time.Second); ; {
			select {
			case <-stays.Done():
				t.Stop()
				return
			case <-t.C:
				_ = i.Computer.Ask(stays, http.MethodPost, "/stay", nil)
			}
		}
	}()
	config := "rm -f " + daemonFile + ".new"
	if b.Config != "" {
		config = "cat >" + daemonFile + ".new"
	}
	if _, err := i.inside(ctx, strings.NewReader(b.Config), "mkdir -p /etc/docker; "+config); err != nil {
		return err
	}
	i.say("%s (%d MB)", i.setup.To, b.Data>>20)
	out, err := i.inside(ctx, i.progress(ctx, s, z, b.Data), unpack(dockerNew)+"; echo "+unpacked)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if strings.Contains(out, unpacked) {
		return nil
	}
	if err == nil {
		err = errors.New("the backup was not unpacked to its end")
	}
	return err
}

// The two change places; an empty daemon.json.before is one that was not there. Each may be cut short
// anywhere and be done again.
const (
	swapIn = "set -e; [ -d " + dockerNew + " ]; " +
		"if [ -e " + daemonFile + " ]; then cp -p " + daemonFile + " " + daemonFile + ".tmp; mv " + daemonFile + ".tmp " + daemonFile + ".before; else : >" + daemonFile + ".before; fi; " +
		"if [ -e " + daemonFile + ".new ]; then mv " + daemonFile + ".new " + daemonFile + "; else rm -f " + daemonFile + "; fi; sync; " +
		"mv " + dockerData + " " + dockerBefore + "; mv " + dockerNew + " " + dockerData + "; sync"
	swapBack = "set -e; if [ -e " + dockerBefore + " ]; then rm -rf " + dockerNew + "; " +
		"if [ -e " + dockerData + " ]; then mv " + dockerData + " " + dockerNew + "; fi; mv " + dockerBefore + " " + dockerData + "; fi; " +
		"if [ -s " + daemonFile + ".before ]; then mv " + daemonFile + ".before " + daemonFile + "; elif [ -e " + daemonFile + ".before ]; then rm -f " + daemonFile + " " + daemonFile + ".before; fi; " +
		"rm -rf " + leftNew + " || { sleep 3; rm -rf " + leftNew + "; }; sync" // a tar that was just ended may still write
	swapDone = "rm -rf " + dockerBefore + " " + daemonFile + ".before " + leftNew + "; sync"
	leftNew  = dockerNew + " " + daemonFile + ".new " + daemonFile + ".tmp"
)

// settle has the engine run on what was unpacked, or on what was there before where it does not. used:
// it was cut short after the engine had run on it, and going back would take away what was done since.
func (i *Installer) settle(ctx context.Context, j *Job, ran []string, used bool) error {
	var late error
	why := i.steps(ctx, []step{
		{StepSwitch, func(ctx context.Context, _ *Step) error {
			if j.Switched.IsZero() {
				if err := i.stop(ctx); err != nil {
					return err
				}
				if _, err := i.inside(ctx, nil, swapIn); err != nil {
					return err
				}
				j.Switched = time.Now()
				if err := i.write(j); err != nil {
					return err
				}
			}
			return i.start(ctx)
		}},
		{StepTry, i.tryChange},
		// A folder of the other computer that is not on this one is no reason to go back.
		{StepAgain, func(ctx context.Context, _ *Step) error { late = i.again(ctx, ran); return nil }},
	})
	if why != nil && used {
		return i.failed(why)
	}
	if why != nil {
		i.say("%v", why)
		if err := i.steps(ctx, []step{{StepUndo, func(ctx context.Context, _ *Step) error { return i.undo(ctx, j) }}}); err != nil {
			return i.failed(fmt.Errorf("the backup did not work, and what was there before did not come back either: %w", err))
		}
		return i.failed(why)
	}
	if err := i.mark(func(m *marker) { m.Job = nil }); err != nil {
		return i.failed(err)
	}
	if _, err := i.inside(ctx, nil, swapDone); err != nil {
		i.say("%v", err)
	}
	_ = os.RemoveAll(i.cache())
	i.notes(late)
	i.events().Add("restored", nil)
	return nil
}

func (i *Installer) undo(ctx context.Context, j *Job) error {
	j.Undoing = true
	if err := i.write(j); err != nil {
		return err
	}
	if err := i.stop(ctx); err != nil { // it may not have come up at all
		i.say("%v", err)
	}
	if _, err := i.inside(ctx, nil, swapBack); err != nil {
		return err
	}
	_ = os.RemoveAll(i.cache())
	return i.end(ctx, j)
}

func (i *Installer) resumeRestore(ctx context.Context, j *Job) error {
	if j.Undoing || j.Switched.IsZero() { // it may have been renamed all the same: the computer went off before that was noted
		return i.undo(ctx, j)
	}
	b, err := ReadBackup(j.To)
	if err != nil { // the drive it is on is not there: those that start by themselves do
		i.say("%v", err)
	}
	used := false
	for _, e := range i.events().Last(keepEvents) {
		used = used || e.Kind == "started" && e.At.After(j.Switched)
	}
	return i.settle(ctx, j, b.Ran, used)
}
