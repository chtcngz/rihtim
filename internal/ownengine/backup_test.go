package ownengine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func diskOf(e *engineFake) string { b, _ := os.ReadFile(e.disk()); return string(b) }

// saved is an engine with a backup of it, and changed since.
func saved(t *testing.T) (*bench, *engineFake, string) {
	t.Helper()
	b, e := newUpdate(t, "29.10.2", "29.10.2")
	e.conf = `{"debug":true}`
	path := filepath.Join(t.TempDir(), "docker.tar.zst")
	if err := b.Backup(t.Context(), path); err != nil {
		t.Fatal(err, b.log.String())
	}
	e.conf = `{"debug":false}`
	os.WriteFile(e.disk(), []byte("something else"), 0o600)
	e.up = []string{"other"}
	return b, e, path
}

// whole checks that the engine is as it was before a restore that did not work.
func (b *bench) unchanged(t *testing.T, e *engineFake) {
	t.Helper()
	if diskOf(e) != "something else" || e.conf != `{"debug":false}` || !slices.Equal(e.up, []string{"other"}) || e.running == "" || e.fresh != "" || e.before != "" {
		t.Errorf("%q %+v", diskOf(e), e)
	}
	if versionsIn(b.Dir).Unfinished {
		t.Error("a job is left")
	}
}

func TestBackupAndRestore(t *testing.T) {
	b, e, path := saved(t)
	if got := b.states(); got != "computer:done copy:done again:done" {
		t.Error(got)
	}
	got, err := ReadBackup(path)
	if err != nil || got.Docker != "29.10.2" || got.Data != 3<<10 || got.Containers != 2 || !slices.Equal(got.Ran, []string{"web", "db"}) || time.Since(got.Made) > time.Minute {
		t.Errorf("%+v %v", got, err)
	}
	// Any zstd opens it: what is Rıhtım's own is left out.
	f, _ := os.Open(path)
	defer f.Close()
	z, _ := zstd.NewReader(f)
	if data, err := io.ReadAll(z); err != nil || string(data) != "the containers" {
		t.Errorf("%q %v", data, err)
	}
	if list, _ := os.ReadDir(filepath.Dir(path)); len(list) != 1 {
		t.Error("left beside it:", list)
	}

	if err := b.Restore(t.Context(), path); err != nil {
		t.Fatal(err, b.log.String())
	}
	if got := b.states(); got != "computer:done verify:done unpack:done switch:done try:done again:done" {
		t.Error(got)
	}
	if diskOf(e) != "the containers" || e.conf != `{"debug":true}` || !slices.Equal(e.up, []string{"web", "db"}) || e.before != "" || versionsIn(b.Dir).Unfinished {
		t.Errorf("%q %+v", diskOf(e), e)
	}
}

func TestBackupThatFails(t *testing.T) {
	begin := func(t *testing.T) (*bench, *engineFake, string) {
		b, e := newUpdate(t, "29.10.2", "29.10.2")
		path := filepath.Join(t.TempDir(), "docker.tar.zst")
		os.WriteFile(path, []byte("last week's"), 0o600)
		return b, e, path
	}
	same := func(t *testing.T, b *bench, e *engineFake, path string) {
		t.Helper()
		if data, _ := os.ReadFile(path); string(data) != "last week's" {
			t.Errorf("the backup before is gone: %q", data)
		}
		if list, _ := os.ReadDir(filepath.Dir(path)); len(list) != 1 {
			t.Error("left:", list)
		}
		if e.running == "" || !slices.Equal(e.up, []string{"web", "db"}) || versionsIn(b.Dir).Unfinished {
			t.Errorf("%+v", e)
		}
	}
	t.Run("half way", func(t *testing.T) {
		b, e, path := begin(t)
		e.full = errors.New("tar: read error")
		if err := b.Backup(t.Context(), path); err == nil || !strings.Contains(err.Error(), "read error") {
			t.Error(err)
		}
		same(t, b, e, path)
	})
	t.Run("cancelled", func(t *testing.T) {
		b, e, path := begin(t)
		ctx, cancel := context.WithCancel(t.Context())
		b.Show = func(s Setup) {
			if l := s.Steps[len(s.Steps)-1]; l.ID == StepCopy {
				cancel()
			}
		}
		if err := b.Backup(ctx, path); err == nil {
			t.Error("not cancelled")
		}
		same(t, b, e, path)
	})
	t.Run("no room", func(t *testing.T) {
		b, e, path := begin(t)
		was := freeAt
		freeAt = func(string) (int64, error) { return 100, nil }
		defer func() { freeAt = was }()
		problem(t, b.Backup(t.Context(), path), NoRoom)
		same(t, b, e, path)
	})
	t.Run("nowhere to write to", func(t *testing.T) {
		b, e, path := begin(t)
		if err := b.Backup(t.Context(), filepath.Join(filepath.Dir(path), "no", "folder")); err == nil {
			t.Error("written")
		}
		same(t, b, e, path)
	})
	t.Run("the engine does not run", func(t *testing.T) {
		b, e, path := begin(t)
		e.stop()
		if err := b.Backup(t.Context(), path); err == nil {
			t.Error("written")
		}
	})
}

func TestCannotWrite(t *testing.T) {
	for no, code := range map[syscall.Errno]string{syscall.ENOSPC: NoRoom, syscall.EFBIG: TooLarge} {
		if p := problemOf(cannotWrite(&os.PathError{Op: "write", Path: "x", Err: no})); p.Code != code && no == syscall.ENOSPC && os.PathSeparator == '/' {
			t.Errorf("%v: %+v", no, p)
		}
	}
}

// What is wrong with a file is found before anything is changed.
func TestRestoreLooksAtTheFileFirst(t *testing.T) {
	b, e, path := saved(t)
	whole, _ := os.ReadFile(path)
	damaged := bytes.Clone(whole)
	damaged[len(damaged)-tailSize-3] ^= 1
	head := func(text string) []byte {
		return append(frame(headMagic, []byte(text)), whole[len(whole)-tailSize:]...)
	}
	for name, c := range map[string]struct {
		data []byte
		code string
	}{
		"empty":                {nil, NoBackup},
		"another file":         {[]byte(strings.Repeat("PK\x03\x04", 100)), NoBackup},
		"cut short":            {whole[:len(whole)-5], NoBackup},
		"only its head":        {whole[:20], NoBackup},
		"damaged":              {damaged, NoBackup},
		"a later main version": {head(`{"format":1,"docker":"30.0.0"}`), NewerBackup},
		"a later format":       {head(`{"format":2,"docker":"29.0.0"}`), NewerBackup},
		"no version":           {head(`{"format":1}`), NewerBackup},
		"too much data":        {head(`{"format":1,"docker":"29.0.0","data":999999999999999}`), DiskFull},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "x")
			os.WriteFile(file, c.data, 0o600)
			problem(t, b.Restore(t.Context(), file), c.code)
			b.unchanged(t, e)
		})
	}
	if err := b.Restore(t.Context(), filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("no file")
	}
	b.unchanged(t, e)
}

func TestRestoreGoesBack(t *testing.T) {
	t.Run("not unpacked", func(t *testing.T) {
		b, e, path := saved(t)
		e.torn = errors.New("tar: no space left on device")
		problem(t, b.Restore(t.Context(), path), DiskFull)
		b.unchanged(t, e)
	})
	t.Run("Docker does not start on it", func(t *testing.T) {
		b, e, path := saved(t)
		launch := b.Installer.Computer
		b.Installer.Computer = &picky{launch.(*fake), e}
		if err := b.Restore(t.Context(), path); err == nil {
			t.Fatal("it works")
		}
		if !strings.HasSuffix(b.states(), "undo:done") {
			t.Error(b.states())
		}
		b.unchanged(t, e)
	})
}

// picky is a computer whose Docker does not start on the data of the backup.
type picky struct {
	*fake
	e *engineFake
}

func (p *picky) Launch(ctx context.Context) error {
	if diskOf(p.e) == "the containers" {
		return errors.New("failed to start daemon")
	}
	return p.fake.Launch(ctx)
}

// A container that does not start on this computer is told of, and is no reason to go back.
func TestRestoreTellsWhatDoesNotStart(t *testing.T) {
	b, e, path := saved(t)
	e.stuck["db"] = true
	if err := b.Restore(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if n := b.shown[len(b.shown)-1].Notes; len(n) != 1 || !strings.Contains(n[0], "db") || diskOf(e) != "the containers" {
		t.Error(n)
	}
}

func TestResumeOfAJob(t *testing.T) {
	t.Run("a backup", func(t *testing.T) {
		b, e, path := saved(t)
		os.WriteFile(path+partial, []byte("half"), 0o600)
		_ = b.mark(func(m *marker) { m.Job = &Job{Kind: KindBackup, To: path, Containers: []string{"other"}} })
		e.stop()
		if v := versionsIn(b.Dir); !v.Unfinished || v.Job != KindBackup {
			t.Errorf("%+v", v)
		}
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.unchanged(t, e)
		if _, err := os.Stat(path + partial); err == nil {
			t.Error("the half of it is left")
		}
	})
	swapped := func(t *testing.T, j Job) (*bench, *engineFake) {
		b, e, path := saved(t)
		e.stop()
		e.fresh, e.freshConf = "the containers", `{"debug":true}`
		if _, err := e.sh(nil, swapIn); err != nil {
			t.Fatal(err)
		}
		j.Kind, j.To, j.Containers = KindRestore, path, []string{"other"}
		_ = b.mark(func(m *marker) { m.Job = &j })
		return b, e
	}
	t.Run("a restore, before it was noted that the data changed places", func(t *testing.T) {
		b, e := swapped(t, Job{})
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.unchanged(t, e)
	})
	t.Run("a restore that was being undone", func(t *testing.T) {
		b, e := swapped(t, Job{Switched: time.Now(), Undoing: true})
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.unchanged(t, e)
	})
	t.Run("a restore, after", func(t *testing.T) {
		b, e := swapped(t, Job{Switched: time.Now()})
		if err := b.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		if diskOf(e) != "the containers" || !slices.Equal(e.up, []string{"web", "db"}) || versionsIn(b.Dir).Unfinished {
			t.Errorf("%q %+v", diskOf(e), e)
		}
	})
	t.Run("a restore that was worked on since, and does not start", func(t *testing.T) {
		b, e := swapped(t, Job{Switched: time.Now().Add(-time.Hour)})
		b.events().Add("started", nil)
		os.WriteFile(e.disk(), []byte("an hour's work"), 0o600)
		e.bad["29.10.2"] = errors.New("broken")
		if err := b.Resume(t.Context()); err == nil {
			t.Error("it works")
		}
		if diskOf(e) != "an hour's work" || !versionsIn(b.Dir).Unfinished {
			t.Errorf("%q", diskOf(e))
		}
	})
}

// Another backup is not begun on what one that was cut short left.
func TestBackupFinishesWhatWasCutShort(t *testing.T) {
	b, e, path := saved(t)
	_ = b.mark(func(m *marker) { m.Job = &Job{Kind: KindBackup, To: path, Containers: []string{"other"}} })
	e.stop()
	if err := b.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	b.unchanged(t, e)
}
