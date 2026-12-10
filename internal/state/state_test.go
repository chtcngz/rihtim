package state

import (
	"os"
	"path/filepath"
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
