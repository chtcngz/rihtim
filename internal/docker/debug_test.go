package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestTopAndChanges(t *testing.T) {
	var many strings.Builder
	for i := 0; i < maxChanges+5; i++ {
		fmt.Fprintf(&many, `{"Path":"/f%06d","Kind":1},`, i)
	}
	scripted(t, answers{
		"GET /containers/c1/top":     {200, `{"Titles":["PID","CMD"],"Processes":[["1","nginx"]]}`},
		"GET /containers/c1/changes": {200, `[{"Path":"/etc","Kind":0},{"Path":"/a","Kind":1},{"Path":"/z","Kind":2}]`},
		"GET /containers/c2/changes": {200, `null`},
		"GET /containers/c3/changes": {200, "[" + strings.TrimSuffix(many.String(), ",") + "]"},
	})
	ctx := context.Background()
	if p, err := Top(ctx, "c1"); err != nil || !reflect.DeepEqual(p.Rows, [][]string{{"1", "nginx"}}) {
		t.Errorf("%+v %v", p, err)
	}
	c, err := ContainerChanges(ctx, "c1")
	if want := []FileChange{{"/a", "added"}, {"/etc", "changed"}, {"/z", "deleted"}}; err != nil || !reflect.DeepEqual(c.List, want) {
		t.Errorf("%+v %v", c, err)
	}
	if c, err := ContainerChanges(ctx, "c2"); err != nil || c.List == nil || c.Total != 0 {
		t.Errorf("nothing changed: %+v %v", c, err)
	}
	if c, _ := ContainerChanges(ctx, "c3"); len(c.List) != maxChanges || c.Total != maxChanges+5 {
		t.Errorf("%d of %d", len(c.List), c.Total)
	}
}

func TestStartDebug(t *testing.T) {
	got := scripted(t, answers{
		"GET /containers/web/json":           {200, `{"Id":"web1","Name":"/web","State":{"Running":true}}`},
		"GET /containers/off/json":           {200, `{"Id":"off1","Name":"/off","State":{"Running":false}}`},
		"GET /images/" + toolImage + "/json": {200, `{}`},
		"POST /containers/create":            {201, `{"Id":"h1"}`},
		"POST /containers/h1/start":          {204, ""},
	})
	id, err := StartDebug(context.Background(), "web")
	if err != nil || id != "h1" {
		t.Fatalf("%q %v", id, err)
	}
	var body map[string]any
	for _, a := range *got {
		if strings.HasPrefix(a.path, "/containers/create") {
			body = a.body
		}
	}
	host := body["HostConfig"].(map[string]any)
	if host["PidMode"] != "container:web1" || host["NetworkMode"] != "container:web1" || host["AutoRemove"] != true {
		t.Errorf("host %+v", host)
	}
	if body["Labels"].(map[string]any)[InternalLabel] != "true" {
		t.Error("the helper would be in the lists")
	}
	if _, err := StartDebug(context.Background(), "off"); err == nil || !strings.Contains(err.Error(), "does not run") {
		t.Errorf("a stopped one: %v", err)
	}
}

func TestOpenVolumeMakesNone(t *testing.T) {
	got := scripted(t, answers{"POST /containers/create": {201, `{"Id":"h1"}`}})
	if _, err := OpenVolume(context.Background(), "gone"); err == nil {
		t.Error("a volume that is not there was opened")
	}
	if len(*got) != 1 {
		t.Errorf("more was done than look for it: %+v", *got)
	}
}

func TestRemoveToolIsForTools(t *testing.T) {
	got := scripted(t, answers{
		"GET /containers/db/json": {200, `{"Id":"db1","Name":"/db","Config":{"Labels":{}}}`},
		"GET /containers/h1/json": {200, `{"Id":"h1","Config":{"Labels":{"` + InternalLabel + `":"true"}}}`},
		"DELETE /containers/h1":   {409, `{"message":"removal is already in progress"}`},
	})
	ctx := context.Background()
	if RemoveTool(ctx, "db") == nil {
		t.Error("a container of the user's was removed")
	}
	for _, a := range *got {
		if a.method == "DELETE" {
			t.Fatalf("%+v", a)
		}
	}
	if err := RemoveTool(ctx, "h1"); err != nil {
		t.Error(err)
	}
	if err := RemoveTool(ctx, "gone"); err != nil {
		t.Error(err)
	}
}

// The helper's image comes from where Rıhtım pulls from (the registry rules, strict mode), as the
// backups' and the log sizes' does; a refusal is not gone around.
func TestHelperImageThroughTheRegistries(t *testing.T) {
	var pulled bool
	useEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/images/create"):
			pulled = true
		case strings.Contains(r.URL.Path, "/volumes/"):
			io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"No such image"}`)
		}
	}))
	var asked string
	SetImageEnsurer(func(_ context.Context, _ *Client, image, _ string) error {
		asked = image
		return errors.New("Docker Hub: not tried (strict mode)")
	})
	t.Cleanup(func() { SetImageEnsurer(nil) })
	_, err := OpenVolume(context.Background(), "data")
	if err == nil || !strings.Contains(err.Error(), "strict mode") || asked != toolImage || pulled {
		t.Errorf("err = %v, asked for %q, pulled from Docker Hub: %v", err, asked, pulled)
	}
}
