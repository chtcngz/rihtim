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
		st.Pinned = Set(st.Pinned, "train-service", true)
		st.Pinned = Set(st.Pinned, "device-service", true)
		st.Pinned = Set(st.Pinned, "train-service", true)
		st.Stopped = Set(st.Stopped, "kafka", true)
		st.Refs = map[string]string{"train-service": "feature/x", "device-service": ""}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Pinned) != 2 || !st.IsPinned("train-service") || st.IsPinned("kafka") || !st.IsStopped("kafka") {
		t.Errorf("state %+v", st)
	}
	if _, set := st.Refs["device-service"]; set {
		t.Error("an empty ref is dropped")
	}
	pinned, _ := os.ReadFile(filepath.Join(root, Dir, SwitchDir, PinnedFile))
	if string(pinned) != "device-service\ntrain-service\n" {
		t.Errorf("pinned file %q", pinned)
	}
	again, err := NewStore(root).Load()
	if err != nil || again.Refs["train-service"] != "feature/x" {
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
