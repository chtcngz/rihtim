package enginecopy

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

// engine is as much of a Docker engine as a copying asks of one. A volume is its archive.
type engine struct {
	mu         sync.Mutex
	client     *docker.Client
	images     map[string]string // name -> its layer
	volumes    map[string]*fakeVolume
	containers []*fakeContainer
	log        []string
	// refuse answers a request before the engine does; "" lets it pass.
	refuse func(method, path string) string
	// damage changes what is written into a volume.
	damage func([]byte) []byte
	// started is told of a container's start.
	started func(name string)
}

type fakeVolume struct {
	driver  string
	labels  map[string]string
	options map[string]string
	data    []byte
}

type fakeContainer struct {
	id, name, state, project, volume string
	helper, once                     bool
}

func newEngine(t *testing.T) *engine {
	e := &engine{images: map[string]string{}, volumes: map[string]*fakeVolume{}}
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	e.client = docker.NewClient(docker.DockerContext{ID: t.Name(), Type: docker.ContextTCP, Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://")})
	t.Cleanup(func() { e.client.Close() })
	return e
}

func tarOf(names ...string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: "data/", Typeflag: tar.TypeDir, Mode: 0o700, Uid: 999, Gid: 999})
	for _, n := range names {
		w.WriteHeader(&tar.Header{Name: "data/" + n, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(n))})
		io.WriteString(w, n)
	}
	w.Close()
	return b.Bytes()
}

func (e *engine) add(id, state, volume string) *fakeContainer {
	c := &fakeContainer{id: id, name: id, state: state, volume: volume, project: "shop"}
	e.containers = append(e.containers, c)
	return c
}

func (e *engine) find(id string) (int, *fakeContainer) {
	for i, c := range e.containers {
		if c.id == id {
			return i, c
		}
	}
	return -1, nil
}

func (e *engine) state(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, c := e.find(id); c != nil {
		return c.state
	}
	return "gone"
}

func (e *engine) did(what string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Contains(strings.Join(e.log, "\n"), what)
}

func (e *engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	defer e.mu.Unlock()
	p := r.URL.Path
	e.log = append(e.log, r.Method+" "+p)
	no := func(code int, format string, args ...any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"message": fmt.Sprintf(format, args...)})
	}
	yes := func(v any) { json.NewEncoder(w).Encode(v) }
	if e.refuse != nil {
		if said := e.refuse(r.Method, p); said != "" {
			no(http.StatusInternalServerError, "%s", said)
			return
		}
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/info":
		yes(map[string]any{"ID": "x"})
	case p == "/system/df":
		var im, vol []any
		for n, l := range e.images {
			im = append(im, map[string]any{"Id": l, "RepoTags": []string{n}, "Size": 100})
		}
		for n, v := range e.volumes {
			vol = append(vol, map[string]any{"Name": n, "Labels": v.labels, "UsageData": map[string]any{"Size": len(v.data)}})
		}
		yes(map[string]any{"LayersSize": 100, "Images": im, "Volumes": vol})
	case p == "/images/create":
		yes(map[string]string{"status": "sha256:0"})
	case p == "/images/get":
		n := r.URL.Query().Get("names")
		fmt.Fprint(w, n+" "+e.images[n])
	case p == "/images/load":
		n, l, _ := strings.Cut(string(body), " ")
		e.images[n] = l
		yes(map[string]string{"stream": "Loaded image: " + n})
	case parts[0] == "images" && r.Method == http.MethodGet:
		l, ok := e.images[strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json")]
		if !ok {
			no(404, "No such image")
			return
		}
		yes(map[string]any{"Architecture": "amd64", "RootFS": map[string]any{"Layers": []string{l}}})
	case parts[0] == "images":
		yes([]any{})
	case p == "/volumes":
		out := []any{}
		for n, v := range e.volumes {
			out = append(out, map[string]any{"Name": n, "Driver": v.driver, "Labels": v.labels, "Options": v.options})
		}
		yes(map[string]any{"Volumes": out})
	case p == "/volumes/create":
		var v struct {
			Name       string
			DriverOpts map[string]string
			Labels     map[string]string
		}
		json.Unmarshal(body, &v)
		e.volumes[v.Name] = &fakeVolume{driver: "local", labels: v.Labels, options: v.DriverOpts}
		yes(v)
	case parts[0] == "volumes":
		n := parts[1]
		if e.volumes[n] == nil {
			no(404, "no such volume")
			return
		}
		for _, c := range e.containers {
			if c.volume == n {
				no(409, "volume is in use - [%s]", c.id)
				return
			}
		}
		delete(e.volumes, n)
	case p == "/containers/json":
		out := []any{}
		for _, c := range e.containers {
			if c.helper != strings.Contains(r.URL.RawQuery, "filters") {
				continue
			}
			labels := map[string]string{"com.docker.compose.project": c.project}
			if c.helper {
				labels = map[string]string{helperLabel: helperValue}
			}
			out = append(out, map[string]any{"Id": c.id, "Names": []string{"/" + c.name}, "State": c.state, "Labels": labels,
				"Mounts": []any{map[string]string{"Type": "volume", "Name": c.volume}}})
		}
		yes(out)
	case p == "/containers/create":
		var v struct {
			HostConfig struct{ Mounts []struct{ Source string } }
		}
		json.Unmarshal(body, &v)
		id := fmt.Sprintf("helper%d", len(e.log))
		e.containers = append(e.containers, &fakeContainer{id: id, state: "created", volume: v.HostConfig.Mounts[0].Source, helper: true})
		yes(map[string]string{"Id": id})
	case parts[0] == "containers":
		i, c := e.find(parts[1])
		if c == nil {
			no(404, "No such container")
			return
		}
		switch what := path.Base(p); {
		case r.Method == http.MethodDelete:
			e.containers = append(e.containers[:i], e.containers[i+1:]...)
		case what == "json":
			yes(map[string]any{"HostConfig": map[string]bool{"AutoRemove": c.once}})
		case what == "stop":
			c.state = "exited"
		case what == "start":
			c.state = "running"
			if e.started != nil {
				e.started(c.name)
			}
		case what == "archive" && r.Method == http.MethodGet:
			w.Write(e.volumes[c.volume].data)
		case what == "archive":
			if e.damage != nil {
				body = e.damage(body)
			}
			e.volumes[c.volume].data = body
		}
	default:
		no(404, "page not found")
	}
}

// two are a source and an empty target.
func two(t *testing.T) (from, to *engine, c *Copier) {
	from, to = newEngine(t), newEngine(t)
	return from, to, &Copier{From: from.client, To: to.client, Journal: filepath.Join(t.TempDir(), "copy.json")}
}
