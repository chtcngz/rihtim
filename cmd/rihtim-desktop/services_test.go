package main

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func TestServiceCandidates(t *testing.T) {
	list := []docker.Container{
		{ID: "1", Name: "a-redis", State: "running", ExplorerType: "redis", Project: "other"},
		{ID: "2", Name: "z-redis", State: "running", ExplorerType: "redis", Project: "shop"},
		{ID: "3", Name: "old", State: "exited", ExplorerType: "redis", Project: "shop"},
		{ID: "4", Name: "kafka", State: "running", ExplorerType: "kafka", Project: "shop"},
		{ID: "5", Name: "plain", State: "running"},
	}
	got := serviceCandidates(list, "redis", "eng", "shop")
	if len(got) != 2 || got[0].ID != "2" || !got[0].Workspace || got[1].ID != "1" || got[1].Workspace || got[0].Engine != "eng" {
		t.Errorf("redis: %+v", got)
	}
	if got := serviceCandidates(list, "kafka", "eng", ""); len(got) != 1 || got[0].Workspace {
		t.Errorf("kafka: %+v", got)
	}
	if got := serviceCandidates(list, "", "eng", ""); got == nil || len(got) != 0 {
		t.Errorf("no kind: %+v", got)
	}
}
