package enginecopy

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func shop(e *engine) {
	e.images["web:1"], e.images["db:16"] = "layer-web", "layer-db"
	e.volumes["shop_db"] = &fakeVolume{driver: "local", labels: map[string]string{projectLabel: "shop"}, data: tarOf("rows", "log")}
	e.volumes["shop_files"] = &fakeVolume{driver: "local", data: tarOf("a")}
}

func (e *engine) data(volume string) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if v := e.volumes[volume]; v != nil {
		return v.data
	}
	return nil
}

func clean(t *testing.T, c *Copier, engines ...*engine) {
	t.Helper()
	if Unfinished(c.Journal) {
		data, _ := os.ReadFile(c.Journal)
		t.Errorf("the journal is still there: %s", data)
	}
	for _, e := range engines {
		e.mu.Lock()
		for _, x := range e.containers {
			if x.helper {
				t.Error("a helper container stayed behind")
			}
		}
		e.mu.Unlock()
	}
}

func TestPlan(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	to.images["db:16"], to.images["web:1"] = "layer-db", "layer-older"
	to.volumes["shop_files"] = &fakeVolume{driver: "local"}
	from.volumes[strings.Repeat("a", 64)] = &fakeVolume{driver: "local"}
	from.volumes["remote"] = &fakeVolume{driver: "rexray"}
	from.volumes["folder"] = &fakeVolume{driver: "local", options: map[string]string{"o": "bind"}}
	from.volumes["buildx_buildkit_x_state"] = &fakeVolume{driver: "local"}
	from.volumes["tmp"] = &fakeVolume{driver: "local"}
	from.add("db", "running", "shop_db")
	from.add("old", "exited", "shop_db").project = ""
	from.add("cache", "running", strings.Repeat("a", 64))
	from.add("once", "running", "tmp").once = true
	p, err := c.Plan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Images) != 2 || p.Images[0].Names[0] != "db:16" || p.Images[0].Target != Same || p.Images[1].Target != Other {
		t.Errorf("images: %+v", p.Images)
	}
	got := map[string]Volume{}
	for _, v := range p.Volumes {
		got[v.Name] = v
	}
	if len(got) != 5 {
		t.Errorf("volumes: %+v", p.Volumes)
	}
	if v := got["shop_db"]; v.Project != "shop" || v.Target != Missing || !slices.Equal(v.Running, []string{"db"}) || v.Skip != "" {
		t.Errorf("%+v", v)
	}
	if got["shop_files"].Target != Other || got["remote"].Skip != NotLocal || !got["folder"].Outside || got["tmp"].Skip != OnlyRuns {
		t.Errorf("%+v", got)
	}
	if !slices.Equal(p.Unnamed, []string{"cache"}) || !slices.Equal(p.Handmade, []string{"old"}) {
		t.Errorf("unnamed %v, handmade %v", p.Unnamed, p.Handmade)
	}
}

func TestCopy(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	from.add("db", "running", "shop_db")
	from.add("other", "running", "")
	var last Progress
	c.Show = func(p Progress) {
		last = p
		if slices.ContainsFunc(p.Items, func(i Item) bool { return i.Kind == "volume" && i.State == "doing" }) && from.state("db") != "exited" {
			t.Error("a volume is read while its container runs")
		}
	}
	if err := c.Copy(t.Context(), Wish{Images: []string{"web:1", "db:16"}, Volumes: []string{"shop_db", "shop_files"}}); err != nil {
		t.Fatal(err)
	}
	if to.images["web:1"] != "layer-web" || !bytes.Equal(to.data("shop_db"), from.data("shop_db")) || to.volumes["shop_db"].labels[projectLabel] != "shop" {
		t.Error("not everything is there")
	}
	if from.state("db") != "running" || from.did("other/stop") || !last.Over || len(last.Stopped) > 0 {
		t.Errorf("the container is %s; %+v", from.state("db"), last)
	}
	for _, i := range last.Items {
		if i.State != "done" {
			t.Errorf("%+v", i)
		}
	}
	clean(t, c, from, to)
}

// The target's own volume is replaced only where it is asked for by name, and never one a container has.
func TestReplace(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	to.volumes["shop_db"] = &fakeVolume{driver: "local", data: tarOf("older")}
	to.volumes["shop_files"] = &fakeVolume{driver: "local", data: tarOf("mine")}
	to.add("db", "exited", "shop_db")
	var last Progress
	c.Show = func(p Progress) { last = p }
	if err := c.Copy(t.Context(), Wish{Volumes: []string{"shop_db", "shop_files"}}); !errors.Is(err, ErrSome) {
		t.Fatal(err)
	}
	if !bytes.Equal(to.data("shop_db"), tarOf("older")) || !strings.Contains(last.Items[0].Error, "in use") {
		t.Errorf("%+v", last.Items)
	}
	if !bytes.Equal(to.data("shop_files"), tarOf("a")) {
		t.Error("the other was not replaced")
	}
	clean(t, c, from, to)
}

func TestWhatFailsIsNotLeftHalf(t *testing.T) {
	for name, set := range map[string]func(from, to *engine){
		"written otherwise": func(_, to *engine) { to.damage = func([]byte) []byte { return tarOf("rows") } },
		"refused": func(_, to *engine) {
			to.refuse = func(m, p string) string {
				if m == "PUT" {
					return "broken pipe"
				}
				return ""
			}
		},
		"started meanwhile": func(from, to *engine) {
			to.damage = func(b []byte) []byte {
				from.mu.Lock()
				defer from.mu.Unlock()
				from.containers[0].state = "running"
				return b
			}
		},
		"unreadable": func(from, _ *engine) { from.volumes["shop_db"].data = []byte("no archive") },
	} {
		t.Run(name, func(t *testing.T) {
			from, to, c := two(t)
			shop(from)
			from.add("db", "running", "shop_db")
			set(from, to)
			var last Progress
			c.Show = func(p Progress) { last = p }
			if err := c.Copy(t.Context(), Wish{Volumes: []string{"shop_db"}, Images: []string{"web:1"}}); !errors.Is(err, ErrSome) {
				t.Fatal(err)
			}
			if to.data("shop_db") != nil || last.Items[1].State != "failed" || last.Items[0].State != "done" || from.state("db") != "running" {
				t.Errorf("%+v, the container is %s", last.Items, from.state("db"))
			}
			clean(t, c, from, to)
		})
	}
}

// A full disk ends it all: the others would only fail too.
func TestFullDisk(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	to.refuse = func(m, p string) string {
		if m == "PUT" {
			return "write /data/rows: no space left on device"
		}
		return ""
	}
	err := c.Copy(t.Context(), Wish{Volumes: []string{"shop_db", "shop_files"}})
	if err == nil || errors.Is(err, ErrSome) || to.data("shop_files") != nil {
		t.Error(err)
	}
	clean(t, c, from, to)
	c.Free = func() (int64, error) { return margin, nil }
	to.log = nil
	if err := c.Copy(t.Context(), Wish{Volumes: []string{"shop_db"}}); err == nil || to.did("/volumes/create") {
		t.Errorf("begun without room: %v", err)
	}
}

func TestCancelled(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	from.add("db", "running", "shop_db")
	ctx, cancel := context.WithCancel(t.Context())
	to.damage = func(b []byte) []byte { cancel(); return b }
	if err := c.Copy(ctx, Wish{Volumes: []string{"shop_db", "shop_files"}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if from.state("db") != "running" || to.data("shop_db") != nil {
		t.Errorf("the container is %s", from.state("db"))
	}
	clean(t, c, from, to)
}

// The program went away in the middle: the containers and the half volume are put right afterwards.
func TestRecover(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	from.add("db", "exited", "shop_db")
	to.volumes["shop_db"] = &fakeVolume{driver: "local", data: tarOf("half")}
	to.volumes["mine"] = &fakeVolume{driver: "local"}
	to.add("helper", "created", "shop_db").helper = true
	if err := c.write(journal{Stopped: []stopped{{"db", "db"}, {"removed", "removed"}}, Volume: "shop_db"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if from.state("db") != "running" || to.volumes["shop_db"] != nil || to.volumes["mine"] == nil {
		t.Errorf("the container is %s, volumes %v", from.state("db"), to.volumes)
	}
	clean(t, c, from, to)

	// While the engine is away nothing is forgotten.
	c.write(journal{Stopped: []stopped{{"db", "db"}}})
	away := *c
	away.From = dead(t)
	if err := away.Recover(t.Context()); err == nil || !Unfinished(c.Journal) {
		t.Errorf("forgotten: %v", err)
	}
}

// The engine copied from was removed: nothing of it is waited for.
func TestAbandon(t *testing.T) {
	_, to, c := two(t)
	to.volumes["shop_db"] = &fakeVolume{driver: "local", data: tarOf("half")}
	c.From = dead(t)
	if err := c.write(journal{Stopped: []stopped{{"db", "db"}}, Volume: "shop_db"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Abandon(t.Context()); err != nil || Unfinished(c.Journal) || to.volumes["shop_db"] != nil {
		t.Errorf("%v, volumes %v", err, to.volumes)
	}
}

func TestContainerThatIsRemovedWhenItStops(t *testing.T) {
	from, to, c := two(t)
	shop(from)
	from.add("once", "running", "shop_db").once = true
	if err := c.Copy(t.Context(), Wish{Volumes: []string{"shop_db"}}); !errors.Is(err, ErrSome) {
		t.Fatal(err)
	}
	if from.did("once/stop") || to.data("shop_db") != nil {
		t.Error("it was stopped, or copied while it runs")
	}
}

// Nothing passes anymore: the copy is given up.
func TestStandstill(t *testing.T) {
	was := standstill
	standstill = 0
	defer func() { standstill = was }()
	s := &showing{}
	ctx, count := s.counting(t.Context())
	defer count.stop()
	<-ctx.Done()
	if err := context.Cause(ctx); !strings.Contains(err.Error(), "stopped answering") {
		t.Error(err)
	}
}

func dead(t *testing.T) *docker.Client {
	srv := httptest.NewServer(nil)
	srv.Close()
	return docker.NewClient(docker.DockerContext{ID: "dead", Type: docker.ContextTCP, Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://")})
}
