package agent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRoom(t *testing.T) {
	const gb = 1 << 30
	for _, c := range []struct {
		free, file, used int64
		runs             bool
		want             int64
	}{
		{50 * gb, 10 * gb, 10 * gb, true, 49 * gb},
		{gb / 2, 10 * gb, 10 * gb, true, 0},
		// It has to start for anything to be cleaned up.
		{gb / 2, 10 * gb, 10 * gb, false, gb/2 - 128<<20},
		// Something was deleted: its place in the file can be written again though Windows has none.
		{0, 21*gb + gb/2, 1 * gb, true, 18 * gb},
	} {
		if got := room(c.free, c.file, c.used, c.runs); got != c.want {
			t.Errorf("%+v: %.1f GB", c, float64(got)/gb)
		}
	}
}

// A real ext4 in a file, as the engine's is: what goes beyond the room is refused, to root as well, and
// the disk goes on.
func TestDiskLeavesRoom(t *testing.T) {
	t.Run("nothing is kept for root", testRoom)
	t.Run("on an older Linux", func(t *testing.T) {
		was := forAll
		forAll = func(string) error { return syscall.ENOTTY }
		t.Cleanup(func() { forAll = was })
		testRoom(t)
	})
}

func testRoom(t *testing.T) {
	dir := t.TempDir()
	img, at := filepath.Join(dir, "img"), filepath.Join(dir, "at")
	for _, c := range [][]string{{"truncate", "-s", "4G", img}, {"mkfs.ext4", "-q", img}, {"mkdir", at}, {"mount", "-o", "loop,errors=remount-ro", img, at}} {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Skipf("no file system of its own here: %v %s", err, out)
		}
	}
	t.Cleanup(func() { _ = exec.Command("umount", at).Run() })
	d := ownDisk(at)
	kept := d.(*ext4).ofRoot > 0
	t.Log("something is kept for root:", kept)
	if err := os.Mkdir(filepath.Join(at, "db"), 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(filepath.Join(at, "db"), 0o777)
	_ = os.Chmod(dir, 0o755)
	_ = os.Chmod(filepath.Dir(dir), 0o755)
	db := func(mb string) error { // as a database does, which is not root
		c := exec.Command("dd", "if=/dev/zero", "of="+filepath.Join(at, "db", "x"), "bs=1M", "count="+mb)
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 70, Gid: 70}}
		out, err := c.CombinedOutput()
		if err != nil {
			err = fmt.Errorf("%w: %s", err, out)
		}
		return err
	}
	write := func(name string, mb int) error {
		f, err := os.Create(filepath.Join(at, name))
		if err != nil {
			return err
		}
		defer f.Close()
		for range mb {
			if _, err := f.Write(make([]byte, 1<<20)); err != nil {
				return err
			}
		}
		return f.Sync()
	}
	if err := d.Leave(KeepFree+100<<20, 0, true); err != nil {
		t.Fatal(err)
	}
	if err := db("80"); err != nil {
		t.Error("80 MB where there is room for 100:", err)
	}
	if err := db("300"); err == nil {
		t.Error("300 MB where there is room for 100")
	}
	_ = os.Remove(filepath.Join(at, "db", "x"))
	if err := write("much", 300); !kept && !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("300 MB where there is room for 100: %v", err)
	}
	if d.ReadOnly() {
		t.Error("it is read-only")
	}
	_ = os.Remove(filepath.Join(at, "much"))
	if err := errors.Join(d.Leave(KeepFree+1000<<20, 0, true), write("much", 300)); err != nil {
		t.Error("once there is room:", err)
	}
	// An error of the disk below has the kernel take it away; since Linux 6.15 its flags do not tell.
	if err := os.WriteFile(filepath.Join(filepath.Dir(d.(*ext4).reserved), "trigger_fs_error"), []byte("made to fail"), 0o200); err != nil {
		t.Fatal(err)
	}
	if !d.ReadOnly() {
		t.Error("it is not known to be taken away")
	}
}

// Elsewhere it is left as it is.
func TestDiskOfAnotherKind(t *testing.T) {
	if err := (&ext4{path: "/proc"}).Leave(0, 0, true); err != nil {
		t.Error(err)
	}
}
