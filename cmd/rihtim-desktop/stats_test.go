package main

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestServiceStatsFromSnapshot(t *testing.T) {
	snap := docker.Snapshot{
		Containers: []docker.Container{
			{ID: "a", Project: "shop", Service: "api", State: "running"},
			{ID: "b", Project: "shop", Service: "db", State: "running"},
			{ID: "c", Project: "other", Service: "api", State: "running"},
			{ID: "d", Project: "shop", Service: "web", State: "exited"},
		},
		Stats: []docker.Stat{
			{ID: "a", CPU: 1.234, Memory: 50 * 1024 * 1024},
			{ID: "b", CPU: 0, Memory: 1536},
			{ID: "c", CPU: 99, Memory: 1},
		},
	}
	got := serviceStats(snap, "shop")
	if len(got) != 2 {
		t.Fatalf("want api and db, got %v", got)
	}
	if got["api"].CPU != "1.23%" || got["api"].Memory != "50.0MiB" {
		t.Errorf("api: %+v", got["api"])
	}
	if got["db"].CPU != "0.00%" || got["db"].Memory != "1.5KiB" {
		t.Errorf("db: %+v", got["db"])
	}
}

func TestBinaryBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0B", 1023: "1023B", 1024: "1.0KiB", 3 << 30: "3.0GiB"} {
		if got := binaryBytes(n); got != want {
			t.Errorf("binaryBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
