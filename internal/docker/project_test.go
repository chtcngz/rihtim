package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
)

func TestRemoveProject(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	containers := []map[string]any{
		{"Id": "a1", "Names": []string{"/shop-api-1"}, "State": "running", "Labels": map[string]string{"com.docker.compose.project": "shop"}},
		{"Id": "a2", "Names": []string{"/shop-db-1"}, "State": "exited", "Labels": map[string]string{"com.docker.compose.project": "shop"}},
		{"Id": "a3", "Names": []string{"/shop-gone-1"}, "State": "exited", "Labels": map[string]string{"com.docker.compose.project": "shop"}},
		{"Id": "b1", "Names": []string{"/other-web-1"}, "State": "running", "Labels": map[string]string{"com.docker.compose.project": "other"}},
	}
	networks := []map[string]any{
		{"Id": "n1", "Name": "shop_default", "Labels": map[string]string{"com.docker.compose.project": "shop"}},
		{"Id": "n2", "Name": "other_default", "Labels": map[string]string{"com.docker.compose.project": "other"}},
		{"Id": "n3", "Name": "bridge"},
	}
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/containers/json":
			_ = json.NewEncoder(w).Encode(containers)
		case r.URL.Path == "/networks" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(networks)
		case r.URL.Path == "/containers/a3" && r.Method == http.MethodDelete:
			// Gone in the meantime: removed all the same.
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No such container: a3"}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	var marked []string
	res, err := RemoveProject(context.Background(), "shop", func(id string) { marked = append(marked, id) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Containers, " ") != "shop-api-1 shop-db-1 shop-gone-1" || strings.Join(res.Networks, " ") != "shop_default" {
		t.Errorf("removed %+v", res)
	}
	if strings.Join(marked, " ") != "a1 a2 a3" {
		t.Errorf("told %v", marked)
	}
	sort.Strings(calls)
	want := "DELETE /containers/a1 DELETE /containers/a2 DELETE /containers/a3 DELETE /networks/n1 GET /containers/json GET /networks POST /containers/a1/stop"
	if got := strings.Join(calls, " "); got != want {
		t.Errorf("calls\n got %s\nwant %s", got, want)
	}

	if _, err := RemoveProject(context.Background(), "", nil); err == nil {
		t.Error("no project")
	}
}

func TestRemoveProjectKeepsTheNetworksOfWhatStays(t *testing.T) {
	var deleted []string
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json":
			_, _ = w.Write([]byte(`[{"Id":"a1","Names":["/shop-api-1"],"State":"exited","Labels":{"com.docker.compose.project":"shop"}}]`))
		case r.Method == http.MethodDelete && r.URL.Path == "/containers/a1":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"removal of container a1 is already in progress"}`))
		case r.Method == http.MethodDelete:
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = w.Write([]byte(`[{"Id":"n1","Name":"shop_default","Labels":{"com.docker.compose.project":"shop"}}]`))
		}
	}))
	res, err := RemoveProject(context.Background(), "shop", nil)
	if err == nil || !strings.Contains(err.Error(), "shop-api-1: removal of container a1 is already in progress") {
		t.Errorf("error %v", err)
	}
	if len(res.Containers) != 0 || len(deleted) != 0 {
		t.Errorf("removed %+v %v", res, deleted)
	}
}
