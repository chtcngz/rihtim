package docker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A tool closed while the engine still creates its container: the engine
// finishes the create, so the container must be removed and not forgotten.
func TestRunHelperClosedWhileCreating(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	removed := make(chan string, 1)
	var once sync.Once
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch {
		case r.URL.Path == "/containers/create":
			cancel()
			time.Sleep(100 * time.Millisecond)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"late"}`)
		case r.Method == http.MethodDelete:
			once.Do(func() { removed <- r.URL.Path })
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	if id, err := DefaultManager().ActiveClient().RunHelper(ctx, HelperSpec{Name: "tool", Image: "tool", Port: "8080", Network: "n"}); err == nil {
		t.Fatalf("a closed tool was started: %s", id)
	}
	select {
	case path := <-removed:
		if path != "/containers/late" {
			t.Fatal(path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the container was left behind")
	}
}

// Versions up to 0.37 remove, when they start, every container labelled com.rihtim.internal=true,
// the tools of another running Rıhtım too. This version's tools must not match, and must still be
// left out of those versions' lists (rihtim.helper with any value).
func TestHelpersSurviveAnOlderRihtim(t *testing.T) {
	var created struct {
		Labels     map[string]string
		HostConfig struct {
			Memory, NanoCpus int64
			ExtraHosts       []string
		}
	}
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/create" {
			_ = json.NewDecoder(r.Body).Decode(&created)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"tool"}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	spec := HelperSpec{Name: "tool", Image: "tool", Port: "8080", Network: "n", Memory: 1 << 20, NanoCPUs: 5, ExtraHosts: []string{"a:host-gateway"}, Labels: map[string]string{"owner": "me"}}
	if _, err := DefaultManager().ActiveClient().RunHelper(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	if created.Labels[InternalLabel] != "" || created.Labels[HelperLabel] == "" || created.Labels["owner"] != "me" || !isInternal(created.Labels) {
		t.Fatalf("labels %v", created.Labels)
	}
	if h := created.HostConfig; h.Memory != 1<<20 || h.NanoCpus != 5 || !slices.Equal(h.ExtraHosts, []string{"a:host-gateway"}) {
		t.Fatalf("%+v", h)
	}
}

// What a crashed run left is found under this version's label and the earlier ones'; the log-size
// helpers, of another life, are not.
func TestInternalContainersOfEveryVersion(t *testing.T) {
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var f map[string][]string
		_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f)
		switch strings.Join(f["label"], ",") {
		case "rihtim.helper=explorer":
			_, _ = io.WriteString(w, `[{"Id":"new"}]`)
		case "com.rihtim.internal=true":
			_, _ = io.WriteString(w, `[{"Id":"old"}]`)
		default:
			_, _ = io.WriteString(w, `[{"Id":"wrong"}]`)
		}
	}))
	ids, err := DefaultManager().ActiveClient().InternalContainers(context.Background())
	if err != nil || !slices.Equal(ids, []string{"new", "old"}) {
		t.Fatalf("%v %v", ids, err)
	}
}

func TestImageTagsOfOneRepository(t *testing.T) {
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f := r.URL.Query().Get("filters"); f != `{"reference":["r/agent"]}` {
			t.Errorf("filters %s", f)
		}
		_, _ = io.WriteString(w, `[{"RepoTags":["r/agent:1","other/name:2"]},{"RepoTags":null},{"RepoTags":["r/agent:3"]}]`)
	}))
	tags, err := DefaultManager().ActiveClient().ImageTags(context.Background(), "r/agent")
	if err != nil || !slices.Equal(tags, []string{"r/agent:1", "r/agent:3"}) {
		t.Fatalf("%v %v", tags, err)
	}
}
