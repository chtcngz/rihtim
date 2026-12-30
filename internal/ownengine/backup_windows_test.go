package ownengine

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Everything in one file and back: over data that was changed since, and on another computer.
func TestE2EOwnEngineBackup(t *testing.T) {
	newHard(t, DockerVersion, engineFile).backups(1, 2000, false)
}

// The same with much data, and with the computer going off in the middle.
func TestHardBackup(t *testing.T) { newHard(t, DockerVersion, engineFile).backups(8, 60000, true) }

func (h *hard) backups(gb, files int, cuts bool) {
	ctx, path := h.Context(), filepath.Join(os.Getenv("LOCALAPPDATA"), "rihtim-backup-test", "docker.tar.zst")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.Fatal(err)
	}
	h.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(path)) })
	h.fill(gb, files)
	// Settings of its own, which a restore brings along.
	config, err := h.inside(ctx, nil, "cat "+daemonFile)
	if err != nil {
		h.Fatal(err)
	}
	labelled := strings.Replace(config, "{", `{"labels": ["from=backup"],`, 1)
	if _, err := h.inside(ctx, strings.NewReader(labelled), "cat >"+daemonFile); err != nil {
		h.Fatal(err)
	}
	if err := errors.Join(h.stop(ctx), h.start(ctx), h.again(ctx, []string{"hard-plain"})); err != nil {
		h.Fatal(err)
	}
	if cuts {
		h.cut("while a backup was made", updateTo{Job: KindBackup, Path: path}, func() bool {
			st, err := os.Stat(path + partial)
			return err == nil && st.Size() > 300<<20
		})
		h.note("Rıhtım is opened: %v", h.Resume(ctx))
		h.as(DockerVersion)
		if list, _ := os.ReadDir(filepath.Dir(path)); len(list) != 0 {
			h.Error("left:", list)
		}
	}
	if err := h.Backup(ctx, path); err != nil {
		h.Fatal(err)
	}
	st, _ := os.Stat(path)
	b, err := ReadBackup(path)
	h.note("backed up: %d MB of %d MB, %+v %v", st.Size()>>20, b.Data>>20, b, err)
	if b.Containers != 2 || b.Volumes != 2 || b.Images == 0 || len(b.Ran) != 2 {
		h.Errorf("%+v", b)
	}
	h.as(DockerVersion)

	// What is there now is another engine's.
	h.ok("rm", "-f", "hard-web", "hard-plain")
	h.ok("volume", "rm", "hard-data")
	h.ok("run", "-d", "--name", "other", "-v", "other:/data", hardAlpine, "sh", "-c", "echo other >/data/x; sleep 1000000")
	if _, err := h.inside(ctx, strings.NewReader(config), "cat >"+daemonFile); err != nil {
		h.Fatal(err)
	}
	other := func() {
		h.Helper()
		if got, err := h.docker(time.Minute, "exec", "other", "cat", "/data/x"); got != "other" {
			h.Errorf("what was there before is not back: %q %v", got, err)
		}
		if got, _ := h.inside(ctx, nil, "cat "+daemonFile); got != config {
			h.Errorf("daemon.json: %s", got)
		}
		if out, _ := h.inside(ctx, nil, "ls -d "+dockerNew+" "+dockerBefore+" "+daemonFile+".* 2>/dev/null; true"); out != "" {
			h.Errorf("left: %s", out)
		}
		if v := VersionsHere(); v.Unfinished {
			h.Errorf("%+v", v)
		}
	}
	// One whose Docker does not start: what is there comes back.
	bad := filepath.Join(filepath.Dir(path), "bad")
	withConfig(h, path, bad, `{"no-such-setting": true}`)
	err = h.Restore(ctx, bad)
	h.note("a backup Docker does not start with: %v", err)
	if err == nil {
		h.Fatal("it started")
	}
	_ = os.Remove(bad)
	other()
	if cuts {
		for what, at := range map[string]func() bool{
			"while the backup was unpacked": func() bool {
				if readMarker(h.marker()).Job == nil {
					return false
				}
				time.Sleep(10 * time.Second)
				return true
			},
		} {
			h.cut(what, updateTo{Job: KindRestore, Path: path}, at)
			h.note("Rıhtım is opened: %v", h.Resume(ctx))
			other()
		}
		h.cut("when the backup had just taken its place", updateTo{Job: KindRestore, Path: path}, func() bool {
			j := readMarker(h.marker()).Job
			return j != nil && !j.Switched.IsZero()
		})
		h.note("Rıhtım is opened: %v", h.Resume(ctx))
	} else if err := h.Restore(ctx, path); err != nil {
		h.Fatal(err)
	}
	restored := func() {
		h.Helper()
		h.as(DockerVersion)
		if out, err := h.docker(time.Minute, "inspect", "other"); err == nil {
			h.Error("what was there before is still there:", out)
		}
		if out := h.ok("info", "-f", "{{.Labels}}"); !strings.Contains(out, "from=backup") {
			h.Error("its daemon.json did not come along:", out)
		}
	}
	h.note("restored over what was there")
	restored()

	// Another computer: a new engine, with nothing in it.
	if err := Remove(ctx); err != nil {
		h.Fatal(err)
	}
	appVersion(h.T, "t1")
	if err := h.Installer.Run(ctx); err != nil {
		h.Fatal(err)
	}
	h.note("a new engine")
	if err := h.Restore(ctx, path); err != nil {
		h.Fatal(err)
	}
	h.note("restored on a new engine")
	restored()
}

// withConfig writes the backup at from once more, with another daemon.json in it.
func withConfig(h *hard, from, to, config string) {
	h.Helper()
	in, err := os.Open(from)
	if err != nil {
		h.Fatal(err)
	}
	defer in.Close()
	b, _, err := readBackup(in)
	if err != nil {
		h.Fatal(err)
	}
	at, _ := in.Seek(0, io.SeekCurrent)
	st, _ := in.Stat()
	b.Config = config
	head, _ := json.Marshal(b)
	out, err := os.Create(to)
	if err != nil {
		h.Fatal(err)
	}
	sum := sha256.New()
	w := io.MultiWriter(out, sum)
	_, err = w.Write(frame(headMagic, head))
	_, err2 := io.Copy(w, io.LimitReader(in, st.Size()-tailSize-at))
	_, err3 := out.Write(frame(tailMagic, sum.Sum(nil)))
	if err := errors.Join(err, err2, err3, out.Close()); err != nil {
		h.Fatal(err)
	}
}
