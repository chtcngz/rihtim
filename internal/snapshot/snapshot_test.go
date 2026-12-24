package snapshot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/state"
)

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "-"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const settingsYAML = "project: %P\nservices:\n  db:\n    image: %I\n    env_files: [db.env]\nvolumes:\n  data: {}\n"

func yamlOf(project, image string) string {
	return strings.NewReplacer("%P", project, "%I", image).Replace(settingsYAML)
}

// workspace is a workspace of its own, with a settings folder of its own.
func workspace(t *testing.T, project string) (Store, string) {
	t.Helper()
	conf := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", conf)
	t.Setenv("APPDATA", conf)
	t.Setenv("HOME", conf)
	root := t.TempDir()
	put(t, filepath.Join(root, "rihtim.yaml"), yamlOf(project, "one"))
	put(t, filepath.Join(root, "db.env"), "A=1\n")
	s, err := For(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func load(t *testing.T, root string) *config.Config {
	t.Helper()
	c, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func take(t *testing.T, s Store, root string, data bool) Snapshot {
	t.Helper()
	m, err := s.Take(t.Context(), load(t, root), Options{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Without volumes a snapshot is of the settings alone, and needs no Docker.
func TestSettingsRestore(t *testing.T) {
	s, root := workspace(t, "p")
	t.Setenv("PATH", "")
	m := take(t, s, root, false)
	put(t, filepath.Join(root, "rihtim.yaml"), yamlOf("p", "two"))
	os.Remove(filepath.Join(root, "db.env"))
	put(t, filepath.Join(root, ".env"), "LATER=1\n")
	// It does not load without its env file; that is when a restore is wanted.
	c, err := s.Unread(root, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Restore(t.Context(), c, m.ID, RestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if get(t, filepath.Join(root, "rihtim.yaml")) != yamlOf("p", "one") || get(t, filepath.Join(root, "db.env")) != "A=1\n" {
		t.Error("the settings are not back")
	}
	if get(t, filepath.Join(root, ".env")) != "LATER=1\n" {
		t.Error("a file the snapshot does not have was touched")
	}
	// Not named by the settings any more, a file the restore replaces is saved all the same.
	put(t, filepath.Join(root, "rihtim.yaml"), strings.Replace(yamlOf("p", "three"), "    env_files: [db.env]\n", "", 1))
	put(t, filepath.Join(root, "db.env"), "A=3\n")
	if again, err := s.Restore(t.Context(), load(t, root), m.ID, RestoreOptions{}); err != nil {
		t.Fatal(err)
	} else if safe, err := s.Get(again.Safety); err != nil || safe.Files["db.env"] == "" {
		t.Error("the replaced file is not saved", err)
	}
	// The safety snapshot undoes it.
	if _, err = s.Restore(t.Context(), load(t, root), res.Safety, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if get(t, filepath.Join(root, "rihtim.yaml")) != yamlOf("p", "two") {
		t.Error("the safety snapshot is not what was there")
	}
	list, err := s.List()
	if err != nil || len(list) != 4 || !list[0].Safety || list[3].ID != m.ID {
		t.Error(list, err)
	}
	if err = Pending(root); err != nil {
		t.Error("left pending:", err)
	}
}

// A restored workspace that was marked new would lose its volumes on the next start.
func TestRestoreIsNotFresh(t *testing.T) {
	s, root := workspace(t, "p")
	if err := state.MarkFresh(root); err != nil {
		t.Fatal(err)
	}
	m := take(t, s, root, false)
	if _, err := state.NewStore(root).Update(func(st *state.State) { st.Fresh = false }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(t.Context(), load(t, root), m.ID, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if st, err := state.NewStore(root).Load(); err != nil || st.Fresh {
		t.Error("fresh again", err)
	}
}

func TestDamagedSnapshot(t *testing.T) {
	s, root := workspace(t, "p")
	m := take(t, s, root, false)
	put(t, filepath.Join(root, "rihtim.yaml"), yamlOf("p", "two"))
	put(t, filepath.Join(s.Folder(m.ID), filesDir, "db.env"), "A=2\n")
	if _, err := s.Restore(t.Context(), load(t, root), m.ID, RestoreOptions{}); err == nil {
		t.Error("restored a damaged file")
	}
	put(t, filepath.Join(s.Folder(m.ID), manifestName), "{}")
	if list, err := s.List(); err != nil || len(list) != 1 || !list[0].Broken {
		t.Error(list, err)
	}
	if get(t, filepath.Join(root, "rihtim.yaml")) != yamlOf("p", "two") {
		t.Error("the workspace was changed")
	}
	if err := s.Delete(m.ID); err != nil {
		t.Error("a damaged snapshot cannot be deleted:", err)
	}
	for _, id := range []string{"", "..", strings.Repeat("a", 63) + "/"} {
		if s.Delete(id) == nil {
			t.Errorf("deleted %q", id)
		}
	}
}

func TestOneAtATime(t *testing.T) {
	s, root := workspace(t, "p")
	release, err := s.lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(t.Context(), load(t, root), Options{}); !errors.As(err, new(busyError)) {
		t.Error("a second operation ran:", err)
	}
	release()
	take(t, s, root, false)
}

// The disk is not filled to its end, and nothing is left of the attempt.
func TestTakeStopsBeforeTheDiskIsFull(t *testing.T) {
	old := freeOn
	defer func() { freeOn = old }()
	freeOn = func(string) (int64, error) { return spare - 1, nil }
	f, err := os.Create(filepath.Join(t.TempDir(), "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := (&roomWriter{file: f}).Write([]byte("x")); err == nil {
		t.Error("wrote to a full disk")
	}
}

// restoreAndDie is the other process of the crash tests: it restores RIHTIM_CRASH_ID and ends at the
// point RIHTIM_CRASH_AT as a killed process does.
func TestMain(m *testing.M) {
	if at := os.Getenv("RIHTIM_CRASH_AT"); at != "" {
		reached = func(point string) {
			if point == at {
				os.Exit(42)
			}
		}
		root := os.Getenv("RIHTIM_CRASH_ROOT")
		s, err := For(root)
		if err == nil {
			if id := os.Getenv("RIHTIM_CRASH_ID"); id == "" {
				_, err = s.Recover(context.Background(), false, nil)
			} else if dest := os.Getenv("RIHTIM_CRASH_COPY"); dest != "" {
				err = s.CopyTo(context.Background(), id, dest, filepath.Base(dest), nil, nil)
			} else {
				var c *config.Config
				if c, err = config.Load(root); err == nil {
					_, err = s.Restore(context.Background(), c, id, RestoreOptions{})
				}
			}
		}
		if err != nil {
			os.Stderr.WriteString(err.Error())
		}
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func dieAt(t *testing.T, point, root, id string, env ...string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(append(os.Environ(), "RIHTIM_CRASH_AT="+point, "RIHTIM_CRASH_ROOT="+root, "RIHTIM_CRASH_ID="+id), env...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 42 {
		t.Fatalf("did not get to %q: %v %s", point, err, out)
	}
}

func TestSettingsCrash(t *testing.T) {
	for _, point := range []string{"file db.env", "file rihtim.yaml", "committed"} {
		t.Run(point, func(t *testing.T) {
			s, root := workspace(t, "p")
			m := take(t, s, root, false)
			file, env := filepath.Join(root, "rihtim.yaml"), filepath.Join(root, "db.env")
			put(t, file, yamlOf("p", "two"))
			put(t, env, "A=2\n")
			dieAt(t, point, root, m.ID)
			var pending *PendingError
			if err := Pending(root); !errors.As(err, &pending) || pending.Running {
				t.Fatal("the interruption is not told:", err)
			}
			if _, err := s.Restore(t.Context(), load(t, root), m.ID, RestoreOptions{}); !errors.As(err, &pending) {
				t.Error("restored over an interrupted restore:", err)
			}
			if _, err := s.Take(t.Context(), load(t, root), Options{}); !errors.As(err, &pending) {
				t.Error("took a snapshot of a half restored workspace:", err)
			}
			if err := s.Delete(pending.Safety); err == nil {
				t.Error("deleted the snapshot the recovery needs")
			}
			put(t, env, "A=edited\n") // by the developer, after the crash
			res, err := s.Recover(t.Context(), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			want, wantEnv := yamlOf("p", "two"), "A=2\n"
			if point == "committed" {
				want, wantEnv = yamlOf("p", "one"), "A=edited\n"
			} else if len(res.Kept) != 1 || get(t, res.Kept[0]) != "A=edited\n" {
				t.Error("the edit is lost:", res.Kept)
			}
			if get(t, file) != want || get(t, env) != wantEnv || res.Undone != (point != "committed") {
				t.Error("after the recovery:", get(t, file), get(t, env), res)
			}
			if err := Pending(root); err != nil {
				t.Error(err)
			}
		})
	}
}
