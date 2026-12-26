package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateWritesTheSwitchFiles(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	st, err := store.Update(func(st *State) {
		st.Pinned = Set(st.Pinned, "order-service", true)
		st.Pinned = Set(st.Pinned, "catalog-service", true)
		st.Pinned = Set(st.Pinned, "order-service", true)
		st.Stopped = Set(st.Stopped, "kafka", true)
		st.Refs = map[string]string{"order-service": "feature/x", "catalog-service": ""}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Pinned) != 2 || !st.IsPinned("order-service") || st.IsPinned("kafka") || !st.IsStopped("kafka") {
		t.Errorf("state %+v", st)
	}
	if _, set := st.Refs["catalog-service"]; set {
		t.Error("an empty ref is dropped")
	}
	pinned, _ := os.ReadFile(filepath.Join(root, Dir, SwitchDir, PinnedFile))
	if string(pinned) != "catalog-service\norder-service\n" {
		t.Errorf("pinned file %q", pinned)
	}
	again, err := NewStore(root).Load()
	if err != nil || again.Refs["order-service"] != "feature/x" {
		t.Errorf("reloaded %+v, %v", again, err)
	}
	if _, err := store.Update(func(st *State) { st.Stopped = Set(st.Stopped, "kafka", false) }); err != nil {
		t.Fatal(err)
	}
	stopped, _ := os.ReadFile(filepath.Join(root, Dir, SwitchDir, StoppedFile))
	if len(stopped) != 0 {
		t.Errorf("stopped file %q", stopped)
	}
}

func TestAnEmptiedFileIsAnEmptyState(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "blank": "\r\n", "zeros": strings.Repeat("\x00", 200)} {
		s := NewStore(t.TempDir())
		if _, err := s.Update(func(st *State) { st.Pinned = []string{"api"} }); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.path(), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if st, err := s.Load(); err != nil || len(st.Pinned) != 0 {
			t.Errorf("%s: %+v, %v", name, st, err)
		}
		if _, err := s.Update(func(st *State) { st.Stopped = []string{"db"} }); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if st, err := s.Load(); err != nil || !st.IsStopped("db") {
			t.Errorf("%s, written again: %+v, %v", name, st, err)
		}
	}
}

// What a person can still repair is not thrown away.
func TestABrokenFileIsAnErrorAndIsKept(t *testing.T) {
	s := NewStore(t.TempDir())
	if _, err := s.Update(func(st *State) {}); err != nil {
		t.Fatal(err)
	}
	const broken = `{"env": {"api": {"KEY": "value"}`
	if err := os.WriteFile(s.path(), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(func(st *State) { st.Pinned = []string{"api"} }); err == nil {
		t.Error("no error")
	}
	if data, _ := os.ReadFile(s.path()); string(data) != broken {
		t.Errorf("now %q", data)
	}
}

// Older versions marked every import "fresh", and its first start deleted the project's volumes. A
// workspace made by one and not started yet keeps them now.
func TestOldFreshMarkIgnored(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Dir, fileName), []byte(`{"fresh": true, "profiles": ["dev"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.Fresh || len(st.Profiles) != 1 {
		t.Errorf("an older version's mark: %+v", st)
	}
	if err := MarkFresh(root); err != nil {
		t.Fatal(err)
	}
	if st, err := NewStore(root).Load(); err != nil || !st.Fresh {
		t.Errorf("asked for now: %+v %v", st, err)
	}
}
