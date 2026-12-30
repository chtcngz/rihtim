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

// A datacc that a killed Rıhtım left on the project's network does not keep the network, and a network
// that stays does not keep the volumes.
func TestPurgeProjectWithSomethingLeftOnItsNetworks(t *testing.T) {
	left := map[string]string{"n1": "helper", "n2": "stranger"}
	var deleted []string
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if i := strings.Index(r.URL.Path[1:], "/"); strings.HasPrefix(r.URL.Path, "/v1.") && i > 0 { // the docker command's
			r.URL.Path = r.URL.Path[i+1:]
		}
		id := strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/disconnect"), "/networks/")
		switch {
		case r.URL.Path == "/containers/json":
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/networks":
			_, _ = w.Write([]byte(`[{"Id":"n1","Name":"shop_default","Labels":{"com.docker.compose.project":"shop"}},{"Id":"n2","Name":"shop_inner","Labels":{"com.docker.compose.project":"shop"}}]`))
		case r.URL.Path == "/containers/helper/json":
			_, _ = w.Write([]byte(`{"Config":{"Labels":{"rihtim.helper":"explorer"}}}`))
		case r.URL.Path == "/containers/stranger/json":
			_, _ = w.Write([]byte(`{"Config":{}}`))
		case strings.HasSuffix(r.URL.Path, "/disconnect"):
			delete(left, id)
		case r.Method == http.MethodGet && left[id] != "":
			_, _ = w.Write([]byte(`{"Containers":{"` + left[id] + `":{}}}`))
		case r.Method == http.MethodDelete && left[id] != "":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"network has active endpoints"}`))
		case r.Method == http.MethodDelete:
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/volumes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Volumes":[{"Name":"shop_db","Labels":{"com.docker.compose.project":"shop"}}]}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	for _, kv := range DefaultManager().ActiveClient().CLIEnv() { // the docker command asks the same engine
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	res, err := PurgeProject(context.Background(), "shop", nil)
	if err == nil || !strings.Contains(err.Error(), "shop_inner") || strings.Contains(err.Error(), "shop_default") {
		t.Errorf("error %v", err)
	}
	if strings.Join(res.Networks, " ") != "shop_default" || strings.Join(res.Volumes, " ") != "shop_db" {
		t.Errorf("removed %+v, asked for %v: %v", res, deleted, err)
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
