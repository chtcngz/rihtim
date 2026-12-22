package audit

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAuditLoggerPersistenceAndFiltering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l := NewLogger(path)

	l.Record(Entry{Action: "start_all", Target: "dm-dev", Status: "ok", ContextID: "local", ContextName: "Local Engine"})
	l.Record(Entry{Action: "prune", Target: "images", Status: "ok", Detail: "Freed 2.5GB", ContextID: "prod", ContextName: "Prod VM"})
	l.Record(Entry{Action: "restart", Target: "api", Status: "error", Detail: "timeout", ContextID: "local", ContextName: "Local Engine"})

	// Reload from disk.
	l2 := NewLogger(path)
	all := l2.List(10, Filter{})
	if len(all) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(all))
	}
	// Newest first.
	if all[0].Action != "restart" || all[2].Action != "start_all" {
		t.Fatalf("unexpected order: %+v", all)
	}

	// Category filter & search.
	prunes := l2.List(10, Filter{Action: "prune"})
	if len(prunes) != 1 || prunes[0].Target != "images" {
		t.Fatalf("prune filter: %+v", prunes)
	}
	errs := l2.List(10, Filter{Search: "timeout"})
	if len(errs) != 1 || errs[0].Target != "api" {
		t.Fatalf("search filter: %+v", errs)
	}

	if err := l2.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if got := l2.List(10, Filter{}); len(got) != 0 {
		t.Fatalf("expected empty after Clear, got %d", len(got))
	}
	_ = time.Now()
}

func TestContainerCategory(t *testing.T) {
	for action, want := range map[string]bool{
		"run": true, "push": true, "tag": true, "image_save": true, "image_load": true,
		"network_create": true, "network_connect": true, "login": false, "builder": false, "prune": false,
	} {
		if got := matchesActionCategory(action, "container"); got != want {
			t.Errorf("%s in the container category: %v, want %v", action, got, want)
		}
	}
}
