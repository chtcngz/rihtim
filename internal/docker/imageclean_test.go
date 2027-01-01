package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRemoveUnusedImages(t *testing.T) {
	var removed []string
	size, cache := 100, 5
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if r.URL.RawQuery != "" {
				t.Errorf("forced: %s", r.URL)
			}
			ref := strings.TrimPrefix(r.URL.Path, "/images/")
			removed = append(removed, ref)
			switch ref {
			case "late:1":
				w.WriteHeader(http.StatusConflict)
				io.WriteString(w, `{"message":"container 12 is using its referenced image"}`)
			case "two@sha256:d2":
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"message":"No such image"}`)
			default:
				size -= 10
				cache += 4 // built here: some of it stays in the build cache
			}
			return
		}
		fmt.Fprintf(w, `{"LayersSize":%d,"BuildCache":[{"Size":%d},{"Size":50,"Shared":true}],"Images":[
			{"Id":"two","RepoTags":["two:1","reg:5000/two:2"],"RepoDigests":["two@sha256:d2"],"Size":10},
			{"Id":"none","RepoTags":null,"RepoDigests":["<none>@<none>"],"Size":10},
			{"Id":"digest","RepoTags":null,"RepoDigests":["pinned@sha256:d1"],"Size":10},
			{"Id":"used","RepoTags":["used:1"],"Size":10,"Containers":1},
			{"Id":"late","RepoTags":["late:1"],"Size":10},
			{"Id":"notpicked","RepoTags":["stay:1"],"Size":10}]}`, size, cache)
	}))
	res, err := RemoveUnusedImages(context.Background(), []string{"two", "none", "digest", "used", "late", "gone", "two"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"two:1", "reg:5000/two:2", "two@sha256:d2", "none", "pinned@sha256:d1", "late:1"}; !reflect.DeepEqual(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	if res.Removed != 3 || res.Freed != 24 || res.InCache != 16 {
		t.Errorf("removed %d, freed %d, %d in the cache", res.Removed, res.Freed, res.InCache)
	}
	if len(res.Kept) != 2 || res.Kept[0].Name != "used:1" || !res.Kept[0].InUse || res.Kept[1].Name != "late:1" || !strings.Contains(res.Kept[1].Reason, "is using") {
		t.Errorf("kept %+v", res.Kept)
	}
}

func TestRemoveUnusedImagesEngineDown(t *testing.T) {
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			t.Error("removed without a list")
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	if _, err := RemoveUnusedImages(context.Background(), []string{"a"}); err == nil {
		t.Error("no error")
	}
}

// The CLI, where the engine's API does not answer, has a row for each name.
func TestImageRefsOfCLIRows(t *testing.T) {
	got := imageRefs([]Image{{ID: "a", Repository: "web", Tag: "1"}, {ID: "a", Repository: "web", Tag: "2"}})
	if !reflect.DeepEqual(got, []string{"web:1", "web:2"}) {
		t.Errorf("%v", got)
	}
	if got := imageRefs([]Image{{ID: "a", Repository: "<none>", Tag: "<none>", Dangling: true}}); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("%v", got)
	}
}

// On a real engine: a picked image goes with both its names and an untagged one goes, one a stopped
// container uses stays though picked, and so does one that was not picked.
func TestE2ERemoveUnusedImages(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := engineClient(ctx)
	if err != nil || c.DoJSON(ctx, "GET", "/info", nil, nil) != nil {
		t.Skip("no Docker engine")
	}
	base := fmt.Sprintf("rihtim-e2e-clean-%d", time.Now().UnixNano())
	docker := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", args...)
		cmd.Stdin = bytes.NewBufferString(stdin)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("docker %v: %v %s", args, err, stderr.String())
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		exec.Command("docker", "rm", "-f", base).Run()
		exec.Command("docker", "rmi", "-f", base+":go", base+":other", base+":used", base+":stay", base+":none").Run()
	})
	// Images of nothing but a label: no base image to pull.
	build := func(tag string) string {
		return docker("FROM scratch\nLABEL of="+base+"-"+tag+"\nCMD [\"/x\"]\n", "build", "-q", "-t", base+":"+tag, "-")
	}
	for _, tag := range []string{"go", "used", "stay", "none"} {
		build(tag)
	}
	docker("", "tag", base+":go", base+":other")
	docker("", "create", "--name", base, base+":used")
	// Built again: the first build is left without a name, where the image store keeps it at all.
	left := docker("", "image", "inspect", "-f", "{{.Id}}", base+":none")
	docker("FROM scratch\nLABEL of="+base+"-second\nCMD [\"/x\"]\n", "build", "-q", "-t", base+":none", "-")
	t.Cleanup(func() { exec.Command("docker", "rmi", left).Run() })

	has := func(tag string) bool { return exec.Command("docker", "image", "inspect", base+":"+tag).Run() == nil }
	var objects Objects
	var pick []string
	nameless := 0
	// Docker answers everybody who asks meanwhile with the one look at its disk that is under way, and
	// the other packages' tests ask too: it may have begun before the images were built, or between the two builds of "none".
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if objects, err = GetObjects(ctx); err != nil {
			t.Fatal(err)
		}
		there := map[string]bool{}
		for _, im := range objects.Images {
			if im.Repository == base && im.ID != left { // "none" on the first build: a look from before the second
				there[im.Tag] = true
			}
		}
		if there["used"] && there["none"] && (there["go"] || there["other"]) || time.Now().After(end) {
			break
		}
	}
	for _, im := range objects.Images {
		if im.ID == left {
			pick = append(pick, im.ID)
			nameless++
		} else if slices.Contains([]string{"go", "other", "used", "none"}, im.Tag) && im.Repository == base {
			pick = append(pick, im.ID)
		}
	}
	if len(pick) != 3+nameless {
		t.Fatalf("picked %v of %+v", pick, objects.Images)
	}
	res, err := RemoveUnusedImages(ctx, pick)
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 2+nameless || len(res.Kept) != 1 || !res.Kept[0].InUse {
		t.Errorf("%+v", res)
	}
	if exec.Command("docker", "image", "inspect", left).Run() == nil {
		t.Error("the untagged build is still there")
	}
	for tag, want := range map[string]bool{"go": false, "other": false, "none": false, "used": true, "stay": true} {
		if has(tag) != want {
			t.Errorf("%s there: %v, want %v", tag, !want, want)
		}
	}
}
