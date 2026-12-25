package docker

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func TestDiskUsageNamesAndPaused(t *testing.T) {
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Images":[
			{"Id":"a","RepoTags":["localhost:5000/web:1","web:1"],"Size":10},
			{"Id":"b","RepoTags":null,"Size":5}],
			"Containers":[{"Id":"1","State":"running","SizeRw":1},{"Id":"2","State":"paused","SizeRw":2},{"Id":"3","State":"exited","SizeRw":4}]}`)
	}))
	u, o, err := DefaultManager().ActiveClient().DiskUsageAPI(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a, b := o.Images[0], o.Images[1]
	if a.Repository != "localhost:5000/web" || a.Tag != "1" || !reflect.DeepEqual(a.Tags, []string{"localhost:5000/web:1", "web:1"}) {
		t.Errorf("image with two names: %+v", a)
	}
	if !b.Dangling || b.Tags != nil {
		t.Errorf("image with none: %+v", b)
	}
	// A clean-up leaves a paused container.
	if u[1].Active != 2 || u[1].Reclaimable != 4 {
		t.Errorf("containers: %+v", u[1])
	}
}

// The engine refuses the whole list when a container goes while it is read: asked again, it has it.
func TestContainersWhileOneGoes(t *testing.T) {
	asked, always := 0, false
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if asked == 1 || always {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"No such container: 86f2"}`)
			return
		}
		io.WriteString(w, `[{"Id":"a","Names":["/web"],"State":"running"}]`)
	}))
	list, err := Containers(context.Background())
	if err != nil || len(list) != 1 || list[0].Name != "web" {
		t.Errorf("list = %+v, %v", list, err)
	}
	asked, always = 0, true
	if _, err := Containers(context.Background()); err == nil || asked > 5 {
		t.Errorf("an engine that always refuses: %v after %d", err, asked)
	}
}

// The same for the disk use: the layer of a container that is being removed is gone before the container.
func TestDiskUsageWhileAContainerGoes(t *testing.T) {
	defer func(d time.Duration) { dfAgain = d }(dfAgain)
	dfAgain = time.Millisecond
	asked, refusals, message := 0, 1, ""
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked++; asked <= refusals {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"message":"`+message+`"}`)
			return
		}
		io.WriteString(w, `{"Images":[{"Id":"a","RepoTags":["web:1"],"Size":10}]}`)
	}))
	for _, c := range []struct {
		message         string
		refusals, asked int
		ok              bool
	}{
		{"rw layer snapshot not found for container 86f2", 1, 2, true},
		{"No such container: 86f2", 2, 3, true},
		{"rw layer snapshot not found for container 86f2", 99, 4, false},
		{"disk is broken", 1, 1, false},
	} {
		asked, refusals, message = 0, c.refusals, c.message
		_, o, err := DefaultManager().ActiveClient().DiskUsageAPI(context.Background())
		if (err == nil) != c.ok || asked != c.asked || c.ok && len(o.Images) != 1 {
			t.Errorf("%q %d times: %v after %d, %+v", c.message, c.refusals, err, asked, o.Images)
		}
	}
}
