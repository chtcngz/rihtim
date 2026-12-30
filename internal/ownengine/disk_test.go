package ownengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// disks is where a computer of the tests has the engine's disk, and what becomes of it.
type disks struct {
	where   string
	others  error   // distributions that would be closed
	open    int     // how often the disk is still held
	bad     error   // Windows does not make it smaller
	halfway error   // a move that leaves half of it behind
	closed  int     // how often WSL was
	pc      *fake   // to see that the engine is stopped
	sizes   []int64 // of the disk as it was moved
}

func (d *disks) Disk() string                 { return d.where }
func (d *disks) User() string                 { return "Şeyma" }
func (d *disks) Others(context.Context) error { return d.others }
func (d *disks) Private(dir string) error     { return os.MkdirAll(dir, 0o700) }
func (d *disks) CloseWSL(context.Context) error {
	if d.others != nil {
		return d.others
	}
	d.closed++
	return nil
}

// free is an error for as long as somebody has the disk.
func (d *disks) free() error {
	if d.pc.engine.running != "" {
		return errors.New("the engine runs")
	}
	if d.closed == 0 {
		return syscall.Errno(32)
	}
	if d.open > 0 {
		d.open--
		return errors.New("Error code: Wsl/Service/MoveDistro/ERROR_SHARING_VIOLATION")
	}
	return nil
}

func (d *disks) Compact(_ context.Context, file string, tell func(done, total int64)) error {
	if err := errors.Join(d.free(), d.bad); err != nil {
		return err
	}
	tell(1, 2)
	return os.Truncate(file, 5)
}

func (d *disks) manage(to string) (string, error) {
	if err := d.free(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return "", err
	}
	if d.halfway != nil {
		return "", errors.Join(d.halfway, os.WriteFile(filepath.Join(to, diskFile), []byte("ha"), 0o600))
	}
	st, err := os.Stat(filepath.Join(d.where, diskFile))
	if err != nil {
		return "", err
	}
	d.sizes = append(d.sizes, st.Size())
	if err := os.Rename(filepath.Join(d.where, diskFile), filepath.Join(to, diskFile)); err != nil {
		return "", err
	}
	d.where = to
	return "", nil
}

// newDisk is an engine that runs with two containers, and two drives: c, where it is, and d.
func newDisk(t *testing.T) (b *bench, e *engineFake, d string) {
	b, e = newUpdate(t, "29.10.2", "29.10.2")
	b.pc.disks.pc = b.pc
	top := filepath.Dir(b.Dir)
	d = filepath.Join(top, "d")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	vol, free, retry := volume, freeAt, retryDisk
	volume = func(p string) string {
		if p == d || strings.HasPrefix(p, d+string(filepath.Separator)) {
			return "D:"
		}
		return "C:"
	}
	freeAt = func(string) (int64, error) { return 50 << 30, nil }
	retryDisk = 0
	t.Cleanup(func() { volume, freeAt, retryDisk = vol, free, retry })
	return b, e, d
}

// whole checks that the engine runs as before, wherever its disk is.
func (b *bench) whole(t *testing.T, e *engineFake, dir string) {
	t.Helper()
	if e.running == "" || !slices.Equal(e.up, []string{"web", "db"}) {
		t.Errorf("%q runs with %v", e.running, e.up)
	}
	if b.pc.where != dir {
		t.Errorf("the disk is in %s, want %s", b.pc.where, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, diskFile)); err != nil {
		t.Error(err)
	}
	if m := readMarker(b.marker()); m.Job != nil {
		t.Errorf("a job is left: %+v", m.Job)
	}
}

func code(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Code
	}
	return ""
}

func TestCompact(t *testing.T) {
	b, e, _ := newDisk(t)
	b.pc.open = 2 // WSL lets go of it a moment later
	if err := b.Compact(t.Context()); err != nil {
		t.Fatal(err, b.log.String())
	}
	b.whole(t, e, b.disk())
	if got := b.states(); got != "computer:done trim:done close:done compact:done again:done" {
		t.Error(got)
	}
	last := b.shown[len(b.shown)-1]
	if last.Kind != KindCompact || last.Freed != int64(len("the containers")-5) {
		t.Errorf("%+v", last)
	}
	if !slices.ContainsFunc(e.scripts, func(s string) bool { return strings.Contains(s, "fstrim") }) {
		t.Error("Linux did not tell what is empty")
	}
	if l := b.events().Last(1); len(l) != 1 || l[0].Kind != KindCompact {
		t.Errorf("%+v", l)
	}
}

// Whatever goes wrong, the engine and its containers run afterwards.
func TestDiskWorkThatFails(t *testing.T) {
	cases := map[string]struct {
		break_ func(*fake)
		move   bool
		code   string
	}{
		"compacting is refused": {func(f *fake) { f.bad = errors.New("the file is odd") }, false, Crashed},
		"held for good":         {func(f *fake) { f.open = 100 }, false, Crashed},
		"the move gets no room": {func(f *fake) { f.halfway = errors.New("Error code: 0x80070070") }, true, SmallRoom},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, e, d := newDisk(t)
			c.break_(b.pc)
			err := error(nil)
			if c.move {
				err = b.Move(t.Context(), d)
			} else {
				err = b.Compact(t.Context())
			}
			if code(err) != c.code {
				t.Errorf("%v (%s)", err, code(err))
			}
			b.whole(t, e, b.disk())
			if list, _ := os.ReadDir(d); len(list) != 0 {
				t.Error("something is left on the other drive:", list)
			}
		})
	}
}

// Other distributions are not closed for it, and nothing is stopped either.
func TestDiskWorkBesideOtherDistributions(t *testing.T) {
	b, e, d := newDisk(t)
	b.pc.others = &Problem{Code: WSLOthers, Text: "running in WSL: Ubuntu"}
	for _, do := range []func() error{func() error { return b.Compact(t.Context()) }, func() error { return b.Move(t.Context(), d) }} {
		if err := do(); code(err) != WSLOthers {
			t.Error(err)
		}
		if b.pc.closed > 0 || slices.Contains(b.pc.calls, "launch") {
			t.Error("something was stopped")
		}
		b.whole(t, e, b.disk())
	}
}

func TestMove(t *testing.T) {
	b, e, d := newDisk(t)
	// Somebody else's things are in the folder it would go to.
	theirs := filepath.Join(d, "Rihtim", "Şeyma", "disk")
	if err := errors.Join(os.MkdirAll(theirs, 0o755), os.WriteFile(filepath.Join(theirs, diskFile), []byte("older"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := b.Move(t.Context(), d); err != nil {
		t.Fatal(err, b.log.String())
	}
	there := theirs + "-2"
	b.whole(t, e, there)
	if got := b.states(); got != "computer:done trim:done close:done compact:done move:done again:done" {
		t.Error(got)
	}
	if !slices.Equal(b.pc.sizes, []int64{5}) {
		t.Errorf("it was not made smaller first: %v", b.pc.sizes)
	}
	if data, _ := os.ReadFile(filepath.Join(theirs, diskFile)); string(data) != "older" {
		t.Errorf("what was there is %q", data)
	}
	if _, err := os.Stat(b.disk()); !os.IsNotExist(err) {
		t.Error("the old folder is left:", err)
	}
	// The copy an update makes goes where the disk is.
	if !strings.HasPrefix(b.kept(), filepath.Join(d, "Rihtim")) {
		t.Error(b.kept())
	}
	if err := b.Move(t.Context(), d); err == nil {
		t.Error("moved to where it is")
	}
	b.whole(t, e, there)
	os.RemoveAll(theirs)
	home := filepath.Dir(b.Dir)
	if err := b.Move(t.Context(), home); err != nil {
		t.Fatal(err)
	}
	b.whole(t, e, b.disk())
	if list, _ := os.ReadDir(d); len(list) != 0 {
		t.Error("left on the other drive:", list)
	}
}

func TestMoveWithoutRoom(t *testing.T) {
	b, e, d := newDisk(t)
	freeAt = func(string) (int64, error) { return moveFree - 1, nil }
	if err := b.Move(t.Context(), d); code(err) != SmallRoom {
		t.Error(err)
	}
	if b.pc.closed > 0 {
		t.Error("it was stopped for that")
	}
	b.whole(t, e, b.disk())
}

// An engine that a full disk keeps from starting is just the one that needs it.
func TestCompactWhileTheEngineDoesNotRun(t *testing.T) {
	b, e, _ := newDisk(t)
	e.stop()
	if err := b.Compact(t.Context()); err != nil {
		t.Fatal(err)
	}
	if e.running == "" {
		t.Error("it was not started afterwards")
	}
	if st, _ := os.Stat(filepath.Join(b.disk(), diskFile)); st.Size() != 5 {
		t.Error(st.Size())
	}
}

// Rıhtım was closed, or the computer went off, in the middle.
func TestDiskWorkCutShort(t *testing.T) {
	for _, moved := range []bool{false, true} {
		b, e, d := newDisk(t)
		to := filepath.Join(d, "Rihtim", "Şeyma", "disk")
		if err := os.MkdirAll(to, 0o755); err != nil {
			t.Fatal(err)
		}
		e.stop()
		b.pc.closed = 1
		where := b.disk()
		if moved {
			if _, err := b.pc.manage(to); err != nil {
				t.Fatal(err)
			}
			where = to
		} else if err := os.WriteFile(filepath.Join(to, diskFile), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := b.write(&Job{Kind: KindMove, To: to, Containers: []string{"web", "db"}}); err != nil {
			t.Fatal(err)
		}
		if !versionsIn(b.Dir).Unfinished {
			t.Error("it is not known to be unfinished")
		}
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.whole(t, e, where)
		if list, _ := os.ReadDir(d); !moved && len(list) != 0 {
			t.Error("half of it is left:", list)
		}
	}
}

// WSL takes the folder of a distribution it removes away by itself, and only that one.
func TestEmptied(t *testing.T) {
	b, _, d := newDisk(t)
	user := filepath.Join(d, "Rihtim", "Şeyma")
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	b.emptied(filepath.Join(user, "disk"))
	if list, _ := os.ReadDir(d); len(list) != 0 {
		t.Error("left:", list)
	}
	other := filepath.Join(d, "Rihtim", "Ali")
	if err := errors.Join(os.MkdirAll(user, 0o755), os.MkdirAll(other, 0o755)); err != nil {
		t.Fatal(err)
	}
	b.emptied(filepath.Join(user, "disk"))
	if _, err := os.Stat(other); err != nil {
		t.Error("another user's folder is gone:", err)
	}
}
