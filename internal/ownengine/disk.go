package ownengine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// The engine's disk is one file on Windows' (ext4.vhdx). It grows as Docker writes and does not get
// smaller when something is deleted in it: that room is Docker's to use again, but not Windows'. Here it
// is given back, and the file is taken to another drive. WSL holds the file for as long as any
// distribution runs, so the engine is stopped for either and all of WSL with it, which is not done to
// somebody else's distributions: they have to be closed first.

// Kinds of a Setup, and of a Job.
const (
	KindCompact = "compact"
	KindMove    = "move"
)

// Their steps beside StepComputer and StepAgain.
const (
	StepTrim    = "trim"    // Linux tells which parts of its disk are empty; Docker still runs
	StepClose   = "close"   // the engine, and WSL
	StepCompact = "compact" // Windows takes the empty parts out of the file
	StepMove    = "move"
)

// Codes of what is in the way.
const (
	WSLOthers = "wsl-others" // other distributions run, nothing was changed
	NoDrive   = "drive"      // the drive the disk is on is not there
	SmallRoom = "move-room"  // too little is free on the drive it is to go to
)

const (
	diskFile = "ext4.vhdx"
	// moveFree is left on the drive the disk goes to.
	moveFree = 2 << 30
)

// DiskState is the engine's disk as Windows sees it.
type DiskState struct {
	Folder string `json:"folder"`
	// The size of its file.
	File int64 `json:"file"`
	// How much of it Docker uses, as last seen; 0 where that is not known.
	Used int64 `json:"used,omitempty"`
	// What is free on its drive.
	Free int64 `json:"free"`
}

// DiskHere tells of the one on this computer; used is of the helper's status.
func DiskHere(used int64) (DiskState, error) {
	dir := diskFolder()
	st, err := os.Stat(filepath.Join(dir, diskFile))
	if err != nil {
		return DiskState{Folder: dir}, err
	}
	free, err := freeAt(dir)
	return DiskState{Folder: dir, File: st.Size(), Used: used, Free: free}, err
}

// Drive is one the disk can go to.
type Drive struct {
	Root string `json:"root"` // D:\
	Free int64  `json:"free"`
	// The disk is there now.
	Here bool `json:"here,omitempty"`
}

// volume is the drive of a path; replaced in tests.
var volume = filepath.VolumeName

func sameDrive(a, b string) bool { return strings.EqualFold(volume(a), volume(b)) }

// folderOn is where the disk goes on a drive: into Rıhtım's own folder on the one that has it, and into
// one with the user's name on others, as other users may move theirs there too. One that is not empty is
// left alone, whatever is in it.
func (i *Installer) folderOn(root, user string) (string, error) {
	base := i.Dir
	if !sameDrive(root, i.Dir) {
		base = filepath.Join(root, "Rihtim", user)
	}
	for n := 1; n < 100; n++ {
		dir := filepath.Join(base, "disk")
		if n > 1 {
			dir = fmt.Sprintf("%s-%d", dir, n)
		}
		list, err := os.ReadDir(dir)
		if os.IsNotExist(err) || err == nil && len(list) == 0 {
			return dir, nil
		}
	}
	return "", fmt.Errorf("there is no free folder for the engine's disk in %s", base)
}

// Compact gives the room Docker does not use anymore back to Windows.
func (i *Installer) Compact(ctx context.Context) error {
	if err := i.unfinished(ctx); err != nil {
		return err
	}
	i.setup = Setup{Kind: KindCompact}
	runs, err := i.prepare(ctx, nil)
	if err != nil {
		return i.failed(err)
	}
	return i.closed(ctx, &Job{Kind: KindCompact}, runs, []step{{StepCompact, i.compact}})
}

// Move takes the disk to another drive, whose root is given. What Docker does not use is taken out of it
// first, so there is less to copy.
func (i *Installer) Move(ctx context.Context, root string) error {
	if err := i.unfinished(ctx); err != nil {
		return err
	}
	i.setup = Setup{Kind: KindMove, To: root}
	from, to := i.Computer.Disk(), ""
	runs, err := i.prepare(ctx, func(size int64) (err error) {
		if sameDrive(from, root) {
			return fmt.Errorf("the engine's disk is on %s already", root)
		}
		if to, err = i.folderOn(root, i.Computer.User()); err != nil {
			return err
		}
		return enough(root, size)
	})
	if err != nil {
		return i.failed(err)
	}
	return i.closed(ctx, &Job{Kind: KindMove, To: to}, runs, []step{
		{StepCompact, func(ctx context.Context, s *Step) error {
			if err := i.compact(ctx, s); err != nil {
				i.say("%v", err) // more to copy, and no reason not to
			}
			return nil
		}},
		{StepMove, func(ctx context.Context, _ *Step) error { return i.move(ctx, from, to, root) }},
	})
}

// enough tells whether size fits on a drive.
func enough(root string, size int64) error {
	free, err := freeAt(root)
	if err != nil {
		return err
	}
	if free < size+moveFree {
		return &Problem{Code: SmallRoom, Text: fmt.Sprintf("%.1f GB is free on %s, and the engine's disk needs %.1f GB", gb(free), root, gb(size+moveFree))}
	}
	return nil
}

// prepare looks whether it can be done, and has Linux tell what is empty. Nothing is stopped yet. runs
// tells whether the engine does: it need not, for a full disk may be why. fits is asked with the size the
// disk will have.
func (i *Installer) prepare(ctx context.Context, fits func(int64) error) (runs bool, err error) {
	err = i.steps(ctx, []step{
		{StepComputer, func(ctx context.Context, _ *Step) error {
			var st Status
			err := i.Computer.Ask(ctx, http.MethodGet, "/status", &st)
			if err == nil && (st.State == Asleep || st.State == agent.Starting) {
				err = WaitRunning(ctx, i.Computer.Ask)
				_ = i.Computer.Ask(ctx, http.MethodGet, "/status", &st)
			}
			runs = err == nil && st.State == agent.Running
			file, err := os.Stat(filepath.Join(i.Computer.Disk(), diskFile))
			if err != nil {
				return err
			}
			i.say("%s: %.1f GB, of which Docker uses %.1f GB", i.Computer.Disk(), gb(file.Size()), gb(st.Used))
			if fits != nil {
				size := file.Size()
				if st.Used > 0 { // not every empty part can be taken out
					size = min(size, st.Used+st.Used/10+1<<30)
				}
				if err := fits(size); err != nil {
					return err
				}
			}
			return i.Computer.Others(ctx)
		}},
		{StepTrim, func(ctx context.Context, _ *Step) error {
			out, err := i.inside(ctx, nil, "sync; fstrim -v /")
			if err != nil { // most of it was told as it was deleted
				i.say("%v", err)
			}
			i.say("%s", strings.TrimSpace(out))
			return nil
		}},
	})
	return runs, err
}

// closed does the steps with the engine and WSL closed, and has the engine run again whatever they come to.
func (i *Installer) closed(ctx context.Context, j *Job, runs bool, list []step) error {
	var err error
	if runs {
		err = i.begin(ctx, j)
	} else {
		err = i.write(j)
	}
	if err != nil {
		return i.failed(err)
	}
	// Seen through from here on: Windows does its part to the end anyway.
	ctx = context.WithoutCancel(ctx)
	err = i.steps(ctx, append([]step{{StepClose, func(ctx context.Context, _ *Step) error {
		if err := i.stop(ctx); err != nil && runs {
			return err
		}
		return i.Computer.CloseWSL(ctx)
	}}}, list...))
	if err != nil {
		i.say("%v", err)
	}
	var late error
	if e := i.steps(ctx, []step{{StepAgain, func(ctx context.Context, _ *Step) error {
		late = i.end(ctx, j)
		if readMarker(i.marker()).Job != nil { // it does not run
			return late
		}
		return nil
	}}}); e != nil {
		return i.failed(errors.Join(err, e))
	}
	if err != nil {
		return i.failed(err)
	}
	i.notes(late)
	i.events().Add(j.Kind, nil)
	return nil
}

// free does something that needs WSL to have let go of the disk, which it does a moment after it ended;
// and somebody may have opened the distribution again, to read a file in it say.
func (i *Installer) free(ctx context.Context, do func() error) (err error) {
	for n := range 5 {
		if n > 0 {
			time.Sleep(retryDisk)
			if e := i.Computer.CloseWSL(ctx); e != nil {
				return e
			}
		}
		if err = do(); err == nil || !diskHeld(err) {
			return err
		}
		i.say("%v", err)
	}
	return err
}

var retryDisk = 3 * time.Second

func (i *Installer) compact(ctx context.Context, s *Step) error {
	file := filepath.Join(i.Computer.Disk(), diskFile)
	was, err := os.Stat(file)
	if err != nil {
		return err
	}
	if err := i.free(ctx, func() error {
		return i.Computer.Compact(ctx, file, func(done, total int64) { s.Done, s.Total = done, total; i.show() })
	}); err != nil {
		return err
	}
	now, err := os.Stat(file)
	if err != nil {
		return err
	}
	i.setup.Freed = max(0, was.Size()-now.Size())
	i.say("%.1f GB, was %.1f GB", gb(now.Size()), gb(was.Size()))
	return nil
}

func (i *Installer) move(ctx context.Context, from, to, root string) error {
	st, err := os.Stat(filepath.Join(from, diskFile))
	if err != nil {
		return err
	}
	if err := enough(root, st.Size()); err != nil {
		return err
	}
	if err := i.Computer.Private(filepath.Dir(to)); err != nil {
		return err
	}
	i.say("wsl --manage %s --move %s", Distro, to)
	// How far it is cannot be told: Windows takes the room for all of it at once.
	err = i.free(ctx, func() error {
		_, err := i.Computer.WSL(ctx, nil, "--manage", Distro, "--move", to)
		return err
	})
	if err != nil {
		if diskSays(err, "0x80070070", "ERROR_DISK_FULL", "not enough space") {
			err = &Problem{Code: SmallRoom, Text: err.Error()}
		}
		i.leftover(to)
		return err
	}
	if got := i.Computer.Disk(); !strings.EqualFold(got, to) {
		return fmt.Errorf("WSL says the engine's disk is in %s instead of %s", got, to)
	}
	i.emptied(from)
	return nil
}

// leftover takes away what a move that failed has left in the folder it went to, which was empty before it.
func (i *Installer) leftover(to string) {
	if to == "" || strings.EqualFold(i.Computer.Disk(), to) {
		return
	}
	if err := os.Remove(filepath.Join(to, diskFile)); err != nil && !os.IsNotExist(err) {
		i.say("%v", err)
		return
	}
	i.emptied(to)
}

// emptied takes away the folder the disk was in, and those above it that were made for it: each only
// when nothing is in it. WSL may have taken the first away itself.
func (i *Installer) emptied(dir string) {
	for ; !strings.EqualFold(dir, i.Dir); dir = filepath.Dir(dir) {
		if err := os.Remove(dir); err != nil && !os.IsNotExist(err) || strings.EqualFold(filepath.Base(dir), "Rihtim") {
			return
		}
	}
}

func (i *Installer) resumeMove(ctx context.Context, j *Job) error {
	// WSL goes on with a move whoever asked for it, and lets the engine start only once that is over.
	err := i.end(ctx, j)
	for n := 0; n < 20 && err != nil && readMarker(i.marker()).Job != nil && i.moving(ctx, j.To); n++ {
		err = i.end(ctx, j)
	}
	if readMarker(i.marker()).Job == nil {
		i.leftover(j.To)
	}
	return err
}

// moving tells whether the disk may still be on its way to a folder.
func (i *Installer) moving(ctx context.Context, to string) bool {
	if _, err := os.Stat(filepath.Join(to, diskFile)); err != nil || strings.EqualFold(i.Computer.Disk(), to) {
		return false
	}
	var st Status
	return i.Computer.Ask(ctx, http.MethodGet, "/status", &st) == nil && st.State == agent.Starting
}

func diskSays(err error, any ...string) bool {
	low := strings.ToLower(err.Error())
	for _, w := range any {
		if strings.Contains(low, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// diskHeld tells whether err is that WSL, or somebody else for a moment, has the disk open.
func diskHeld(err error) bool {
	const sharing = syscall.Errno(32) // Windows' ERROR_SHARING_VIOLATION, whose words are in its language
	return errors.Is(err, sharing) || diskSays(err, "ERROR_SHARING_VIOLATION", "0x80070020", "WSL_E_DISTRO_NOT_STOPPED")
}
