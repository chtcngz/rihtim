package ownengine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Room given back and the disk taken to another drive and back, on a real Windows.
func TestE2EOwnEngineMove(t *testing.T) {
	newHard(t, DockerVersion, engineFile).disks(1, 2000, 2, false)
}

// The same with much data, and with the computer going off while it is moved.
func TestHardMove(t *testing.T) { newHard(t, DockerVersion, engineFile).disks(10, 60000, 10, true) }

func (h *hard) disks(gb, files, gone int, cuts bool) {
	ctx := h.Context()
	size := func() int64 {
		h.Helper()
		st, err := os.Stat(filepath.Join(h.Computer.Disk(), diskFile))
		if err != nil {
			h.Fatal(err)
		}
		return st.Size()
	}
	home := h.Computer.Disk()
	if home != h.disk() {
		h.Fatal("it was made in", home)
	}
	h.fill(gb, files)
	h.waste(gone)
	h.eventually("the helper knows how much is used", 30*time.Second, func() bool {
		d, err := DiskHere(Now(ctx).Used)
		return err == nil && d.Used > 0 && d.File-d.Used > int64(gone)<<30*8/10
	})

	// Somebody else's distribution is not closed for it.
	if err := h.bring(ctx, &Step{}, []File{rootFile}); err != nil {
		h.Fatal(err)
	}
	other := filepath.Join(h.T.TempDir(), "other")
	if out, err := runWSL(ctx, nil, "--import", "rihtim-test-other", other, filepath.Join(h.cache(), rootFile.Name), "--version", "2"); err != nil {
		h.Fatal(out, err)
	}
	sleeps := exec.Command("wsl.exe", "-d", "rihtim-test-other", "-e", "sleep", "100000")
	if err := sleeps.Start(); err != nil {
		h.Fatal(err)
	}
	h.eventually("the other distribution runs", 30*time.Second, func() bool { return len(othersRun(ctx)) == 1 })
	err := h.Compact(ctx)
	h.note("beside another distribution: %v", err)
	if code(err) != WSLOthers || !strings.Contains(err.Error(), "rihtim-test-other") {
		h.Error(err)
	}
	h.as(DockerVersion)
	_ = sleeps.Process.Kill()
	_ = sleeps.Wait()
	if out, err := runWSL(ctx, nil, "--unregister", "rihtim-test-other"); err != nil {
		h.Error(out, err)
	}

	was := size()
	if err := h.Compact(ctx); err != nil {
		h.Fatal(err)
	}
	h.note("%d MB, was %d MB; freed %d MB", size()>>20, was>>20, h.setup.Freed>>20)
	if was-size() < int64(gone)<<30*8/10 || h.setup.Freed < int64(gone)<<30*8/10 {
		h.Errorf("too little was given back: %d", was-size())
	}
	h.as(DockerVersion)

	drives, err := Drives()
	h.note("drives: %+v %v", drives, err)
	away, here := "", ""
	for _, d := range drives {
		if d.Here {
			here = d.Root
		} else if away == "" {
			away = d.Root
		}
	}
	if away == "" || here == "" {
		h.Fatal("this computer has one drive only")
	}
	if cuts {
		h.cut("while it was moved", updateTo{Job: KindMove, Path: away}, func() bool {
			j := readMarker(h.marker()).Job
			if j == nil {
				return false
			}
			if _, err := os.Stat(filepath.Join(j.To, diskFile)); err != nil {
				return false
			}
			time.Sleep(3 * time.Second)
			return true
		})
		h.note("Rıhtım is opened: %v; the disk is in %s", h.Resume(ctx), h.Computer.Disk())
		h.as(DockerVersion)
		if !sameDrive(h.Computer.Disk(), away) { // the move was not done: nothing is left of it
			if _, err := os.Stat(filepath.Join(away, "Rihtim")); !os.IsNotExist(err) {
				h.Error("half of it is left:", err)
			}
		} else if err := h.Move(ctx, here); err != nil {
			h.Fatal(err)
		}
	}
	if err := h.Move(ctx, away); err != nil {
		h.Fatal(err)
	}
	h.note("moved to %s", h.Computer.Disk())
	if !sameDrive(h.Computer.Disk(), away) {
		h.Error("it is in", h.Computer.Disk())
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		h.Error("the old folder is left:", err)
	}
	if out, err := exec.Command("icacls", h.Computer.Disk()).CombinedOutput(); err != nil || strings.Contains(string(out), `BUILTIN\Users`) || strings.Contains(string(out), "Authenticated Users") {
		h.Errorf("others can look into it: %s %v", out, err)
	}
	h.as(DockerVersion)
	if d, err := DiskHere(Now(ctx).Used); err != nil || d.File != size() || d.Free == 0 {
		h.Errorf("%+v %v", d, err)
	}

	// The drive is taken off.
	if err := Stop(ctx); err != nil {
		h.Error(err)
	}
	if err := endWSL(ctx); err != nil {
		h.Error(err)
	}
	file := filepath.Join(h.Computer.Disk(), diskFile)
	if err := os.Rename(file, file+".off"); err != nil {
		h.Fatal(err)
	}
	if err := Start(ctx, "t1"); code(err) != NoDrive {
		h.Errorf("without its drive: %v (%s)", err, code(err))
	}
	if err := os.Rename(file+".off", file); err != nil {
		h.Fatal(err)
	}
	if err := h.start(ctx); err != nil {
		h.Error("with its drive again:", err)
	}
	h.ok("start", "hard-plain")
	h.as(DockerVersion)

	if err := h.Move(ctx, here); err != nil {
		h.Fatal(err)
	}
	h.as(DockerVersion)
	if h.Computer.Disk() != home {
		h.Error("it did not come back to", home, "but to", h.Computer.Disk())
	}
	if _, err := os.Stat(filepath.Join(away, "Rihtim")); !os.IsNotExist(err) {
		h.Error("something is left on the other drive:", err)
	}
	// It is taken off the computer from another drive too: the test's clean-up does that.
	if cuts {
		if err := h.Move(ctx, away); err != nil {
			h.Fatal(err)
		}
		h.Cleanup(func() {
			if err := Remove(context.Background()); err != nil {
				h.Error(err)
			}
			if _, err := os.Stat(filepath.Join(away, "Rihtim")); !os.IsNotExist(err) {
				var left []string
				_ = filepath.WalkDir(filepath.Join(away, "Rihtim"), func(p string, _ os.DirEntry, _ error) error {
					left = append(left, p)
					return nil
				})
				h.Error("something is left on the other drive after it was removed:", err, left)
			}
		})
	}
}

// waste makes gb of data and deletes it.
func (h *hard) waste(gb int) {
	h.Helper()
	h.ok("run", "--rm", "-v", "hard-gone:/data", hardAlpine, "sh", "-ec", "dd if=/dev/urandom of=/data/big bs=1M count="+strconv.Itoa(gb<<10)+" 2>/dev/null; sync")
	h.ok("volume", "rm", "hard-gone")
}
