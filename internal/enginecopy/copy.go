// Package enginecopy copies images and the data in volumes from one Docker engine of this computer to
// another: from Docker Desktop to Rıhtım's own (internal/ownengine). It takes nothing away from the
// first. Containers are stopped there while their volumes are read, and started again afterwards.
package enginecopy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
)

var log = applog.For("enginecopy")

// What the target has of an image or a volume.
const (
	Missing = ""
	Same    = "same"  // the same image
	Other   = "other" // another one of that name
)

// Image is one of the source's, with all its names.
type Image struct {
	Names  []string `json:"names"`
	Size   int64    `json:"size"`
	Target string   `json:"target"`
}

// Volume is one of the source's.
type Volume struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	Size    int64  `json:"size"`
	Target  string `json:"target"` // Missing or Other: whether the data is the same is not looked at
	// The containers there that run and use it: they are stopped for it.
	Running []string `json:"running"`
	// Why it cannot be copied: NotLocal, or OnlyRuns with the container's name in Running.
	Skip string `json:"skip,omitempty"`
	// Its data is in a folder or on a server, not in Docker: only the volume itself is made.
	Outside bool `json:"outside,omitempty"`
}

const (
	NotLocal = "driver"  // a plugin keeps the data
	OnlyRuns = "removes" // a container that uses it is removed when it stops (docker run --rm)
)

// Plan is what there is to copy.
type Plan struct {
	Images  []Image  `json:"images"`
	Volumes []Volume `json:"volumes"`
	// Containers whose data is in a volume without a name: only that container finds it.
	Unnamed []string `json:"unnamed"`
	// Containers no Compose project makes again on the other engine.
	Handmade []string `json:"handmade"`
	// The room all images take together, layers they share once.
	Layers int64 `json:"layers"`
}

// Copier copies From to To.
type Copier struct {
	From, To *docker.Client
	// Journal is the file that tells, after a crash, what was stopped and what is half written.
	Journal string
	// Free is the room the target can grow by; nil: it is not looked at.
	Free func() (int64, error)
	// Show is told how far it is.
	Show func(Progress)
}

type container struct {
	ID      string
	Names   []string
	State   string
	Created int64
	Labels  map[string]string
	Mounts  []struct{ Type, Name string }
}

func (c container) name() string {
	if len(c.Names) == 0 {
		return c.ID[:min(12, len(c.ID))]
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func (c container) runs() bool {
	return c.State == "running" || c.State == "restarting" || c.State == "paused"
}

func (c container) uses(volume string) bool {
	return slices.ContainsFunc(c.Mounts, func(m struct{ Type, Name string }) bool { return m.Type == "volume" && m.Name == volume })
}

// containers are the engine's own, oldest first, without this package's.
func containers(ctx context.Context, cl *docker.Client) ([]container, error) {
	var all []container
	if err := cl.DoJSON(ctx, http.MethodGet, "/containers/json?all=1", nil, &all); err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(c container) bool { return c.Labels[helperLabel] != "" })
	slices.SortStableFunc(all, func(a, b container) int { return int(a.Created - b.Created) })
	return all, nil
}

type volume struct {
	Name, Driver string
	Labels       map[string]string
	Options      map[string]string
}

func volumes(ctx context.Context, cl *docker.Client) ([]volume, error) {
	var got struct{ Volumes []volume }
	err := cl.DoJSON(ctx, http.MethodGet, "/volumes", nil, &got)
	return got.Volumes, err
}

// layers identify an image: its ID is another one in each kind of store an engine can have.
func layers(ctx context.Context, cl *docker.Client, name string) (string, error) {
	var im struct {
		Architecture string
		RootFS       struct{ Layers []string }
		Config       json.RawMessage
	}
	if err := cl.DoJSON(ctx, http.MethodGet, "/images/"+name+"/json", nil, &im); err != nil {
		return "", err
	}
	var c struct {
		Cmd, Entrypoint, Env []string
		User, WorkingDir     string
	}
	_ = json.Unmarshal(im.Config, &c)
	return fmt.Sprintf("%s %q %q", im.Architecture, im.RootFS.Layers, fmt.Sprint(c)), nil
}

func missing(err error) bool {
	var refused *docker.APIError
	return errors.As(err, &refused) && refused.Status == http.StatusNotFound
}

// state tells what the target has under the image's names.
func (c *Copier) state(ctx context.Context, names []string) (string, error) {
	is, err := layers(ctx, c.From, names[0])
	if err != nil {
		return "", err
	}
	state := Same
	for _, n := range names {
		has, err := layers(ctx, c.To, n)
		switch {
		case missing(err):
			if state == Same {
				state = Missing
			}
		case err != nil:
			return "", err
		case has != is:
			state = Other
		}
	}
	return state, nil
}

// names are an image's, without the placeholders of one that has none.
func names(im docker.Image) []string {
	list := im.Tags
	if len(list) == 0 && !im.Dangling && im.Tag != "<none>" {
		list = []string{im.Repository + ":" + im.Tag}
	}
	return slices.DeleteFunc(slices.Clone(list), func(n string) bool { return docker.CheckRef(n) != nil || n == emptyImage })
}

// Plan looks at both engines.
func (c *Copier) Plan(ctx context.Context) (Plan, error) {
	p := Plan{Images: []Image{}, Volumes: []Volume{}, Unnamed: []string{}, Handmade: []string{}}
	usage, has, err := c.From.DiskUsageAPI(ctx)
	if err != nil {
		return p, err
	}
	for _, u := range usage {
		if u.Type == "Images" {
			p.Layers = u.Size
		}
	}
	var mu sync.Mutex
	var failed error
	var wg sync.WaitGroup
	few := make(chan struct{}, 8)
	for _, im := range has.Images {
		n := names(im)
		if len(n) == 0 {
			continue
		}
		wg.Go(func() {
			few <- struct{}{}
			defer func() { <-few }()
			state, err := c.state(ctx, n)
			mu.Lock()
			defer mu.Unlock()
			if missing(err) { // removed meanwhile
				return
			}
			failed = errors.Join(failed, err)
			p.Images = append(p.Images, Image{Names: n, Size: im.Size, Target: state})
		})
	}
	wg.Wait()
	if failed != nil {
		return p, failed
	}
	slices.SortFunc(p.Images, func(a, b Image) int { return strings.Compare(a.Names[0], b.Names[0]) })

	used, err := containers(ctx, c.From)
	if err != nil {
		return p, err
	}
	list, err := volumes(ctx, c.From)
	if err != nil {
		return p, err
	}
	there, err := volumes(ctx, c.To)
	if err != nil {
		return p, err
	}
	sizes, unnamed := map[string]docker.Volume{}, map[string]bool{}
	for _, v := range has.Volumes {
		sizes[v.Name] = v
	}
	for _, v := range list {
		if sizes[v.Name].Anonymous {
			unnamed[v.Name] = true
			continue
		}
		if strings.HasPrefix(v.Name, "buildx_buildkit_") { // a cache
			continue
		}
		out := Volume{Name: v.Name, Project: v.Labels[projectLabel], Size: sizes[v.Name].Size, Running: []string{}, Outside: len(v.Options) > 0}
		if v.Driver != "local" {
			out.Skip = NotLocal
		}
		if slices.ContainsFunc(there, func(t volume) bool { return t.Name == v.Name }) {
			out.Target = Other
		}
		for _, x := range used {
			if out.Outside || !x.runs() || !x.uses(v.Name) {
				continue
			}
			out.Running = append(out.Running, x.name())
			if once, err := removedAtItsEnd(ctx, c.From, x.ID); err != nil && !missing(err) {
				return p, err
			} else if once && out.Skip == "" {
				out.Skip = OnlyRuns
			}
		}
		p.Volumes = append(p.Volumes, out)
	}
	slices.SortFunc(p.Volumes, func(a, b Volume) int { return strings.Compare(a.Name, b.Name) })
	for _, x := range used {
		if slices.ContainsFunc(x.Mounts, func(m struct{ Type, Name string }) bool { return unnamed[m.Name] }) {
			p.Unnamed = append(p.Unnamed, x.name())
		}
		if x.Labels[projectLabel] == "" {
			p.Handmade = append(p.Handmade, x.name())
		}
	}
	return p, nil
}

const projectLabel = "com.docker.compose.project"

func removedAtItsEnd(ctx context.Context, cl *docker.Client, id string) (bool, error) {
	var x struct{ HostConfig struct{ AutoRemove bool } }
	err := cl.DoJSON(ctx, http.MethodGet, "/containers/"+id+"/json", nil, &x)
	return x.HostConfig.AutoRemove, err
}

// Wish is what to copy.
type Wish struct {
	Images  []string `json:"images"` // the first name of each
	Volumes []string `json:"volumes"`
}

// Item is one image or volume of a copying.
type Item struct {
	Kind  string `json:"kind"` // image | volume
	Name  string `json:"name"`
	State string `json:"state"` // todo | doing | done | failed
	Error string `json:"error,omitempty"`
}

// Progress is how far it is.
type Progress struct {
	Items []Item `json:"items"`
	// Of the item under way: the bytes that passed, and about how many there are.
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
	// Containers of the source that are stopped for it now.
	Stopped []string `json:"stopped"`
	Over    bool     `json:"over"`
}

// journal is what has to be put right after a crash.
type journal struct {
	Stopped []stopped `json:"stopped,omitempty"`
	Volume  string    `json:"volume,omitempty"` // on the target, not whole
}

type stopped struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (c *Copier) write(j journal) error {
	if len(j.Stopped) == 0 && j.Volume == "" {
		if err := os.Remove(c.Journal); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return files.Replace(c.Journal, data, 0o600)
}

func (c *Copier) read() (journal, error) {
	var j journal
	data, err := os.ReadFile(c.Journal)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &j)
	}
	return j, err
}

// Unfinished tells whether a copying was cut short, and Recover has something to put right.
func Unfinished(journal string) bool {
	_, err := os.Stat(journal)
	return err == nil
}

// Recover puts right what a copying that was cut short left: the volume that is not whole goes, and the
// containers that were stopped are started.
func (c *Copier) Recover(ctx context.Context) error {
	j, err := c.read()
	if err != nil {
		return err
	}
	return c.settle(ctx, &j)
}

// Abandon is Recover where the source is gone for good.
func (c *Copier) Abandon(ctx context.Context) error {
	j, err := c.read()
	if err != nil {
		return err
	}
	j.Stopped = nil
	return c.settle(ctx, &j)
}

func (c *Copier) settle(ctx context.Context, j *journal) error {
	var bad error
	if len(j.Stopped) > 0 {
		var left []stopped
		for _, s := range j.Stopped {
			err := c.From.DoJSON(ctx, http.MethodPost, "/containers/"+s.ID+"/start", nil, nil)
			if err != nil && !missing(err) {
				var refused *docker.APIError
				if !errors.As(err, &refused) { // the engine is away: tried again later
					left = append(left, s)
				}
				bad = errors.Join(bad, fmt.Errorf("the container %s was not started again: %w", s.Name, err))
			}
		}
		j.Stopped = left
	}
	if j.Volume != "" {
		if err := c.dropVolume(ctx, j.Volume); err != nil {
			bad = errors.Join(bad, err)
		} else {
			j.Volume = ""
		}
	}
	for _, cl := range []*docker.Client{c.From, c.To} {
		c.sweep(ctx, cl)
	}
	return errors.Join(bad, c.write(*j))
}

// sweep removes the helpers from an engine.
func (c *Copier) sweep(ctx context.Context, cl *docker.Client) {
	var left []container
	filter := url.QueryEscape(`{"label":["` + helperLabel + "=" + helperValue + `"]}`)
	if err := cl.DoJSON(ctx, http.MethodGet, "/containers/json?all=1&filters="+filter, nil, &left); err != nil {
		return
	}
	for _, x := range left {
		_ = removeContainer(ctx, cl, x.ID)
	}
	_ = cl.DoJSON(ctx, http.MethodDelete, "/images/"+emptyImage, nil, nil)
}

func (c *Copier) dropVolume(ctx context.Context, name string) error {
	// A helper that holds it goes first.
	c.sweep(ctx, c.To)
	err := c.To.DoJSON(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil, nil)
	if missing(err) {
		return nil
	}
	return err
}

// ErrSome is that not everything was copied; which and why is in the Progress.
var ErrSome = errors.New("not everything was copied")

const margin = 2 << 30

// standstill is how long nothing may pass before a copy is given up.
var standstill = 30 * time.Minute

// Copy copies what w names. An image or volume that fails does not keep the others from being copied.
func (c *Copier) Copy(ctx context.Context, w Wish) (err error) {
	if err := c.Recover(ctx); err != nil {
		return err
	}
	plan, err := c.Plan(ctx)
	if err != nil {
		return err
	}
	var images []Image
	var vols []Volume
	var need int64
	for _, n := range w.Images {
		i := slices.IndexFunc(plan.Images, func(im Image) bool { return im.Names[0] == n })
		if i < 0 {
			return fmt.Errorf("the image %s is no longer there", n)
		}
		images = append(images, plan.Images[i])
		if plan.Images[i].Target != Same {
			need += plan.Images[i].Size
		}
	}
	need = min(need, plan.Layers)
	for _, n := range w.Volumes {
		i := slices.IndexFunc(plan.Volumes, func(v Volume) bool { return v.Name == n })
		if i < 0 {
			return fmt.Errorf("the volume %s is no longer there", n)
		}
		vols = append(vols, plan.Volumes[i])
		need += plan.Volumes[i].Size
	}
	if c.Free != nil {
		if free, err := c.Free(); err == nil && free < need+margin {
			return fmt.Errorf("%.1f GB is free on the disk, and about %.1f GB is needed", float64(free)/(1<<30), float64(need+margin)/(1<<30))
		}
	}

	s := &showing{show: c.Show}
	for _, im := range images {
		s.p.Items = append(s.p.Items, Item{Kind: "image", Name: im.Names[0], State: "todo"})
	}
	for _, v := range vols {
		s.p.Items = append(s.p.Items, Item{Kind: "volume", Name: v.Name, State: "todo"})
	}
	var j journal
	defer func() {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		err = errors.Join(err, c.settle(clean, &j))
		s.change(func(p *Progress) { p.Over, p.Stopped = true, nil })
	}()

	some := false
	// each does one item; what ends it all is given back.
	each := func(i int, total int64, do func(ctx context.Context, count *counter) error) error {
		s.change(func(p *Progress) { p.Items[i].State, p.Done, p.Total = "doing", 0, total })
		moving, count := s.counting(ctx)
		err := do(moving, count)
		if cause := context.Cause(moving); err != nil && cause != nil {
			err = cause
		}
		count.stop()
		if ctx.Err() != nil {
			s.change(func(p *Progress) { p.Items[i].State = "todo" })
			return ctx.Err()
		}
		if err == nil {
			s.change(func(p *Progress) { p.Items[i].State = "done" })
			return nil
		}
		some = true
		log.Warn("not copied", "kind", s.p.Items[i].Kind, "name", s.p.Items[i].Name, "err", err)
		s.change(func(p *Progress) { p.Items[i].State, p.Items[i].Error = "failed", err.Error() })
		if full(err) || c.away(ctx) {
			return err
		}
		return nil
	}

	for i, im := range images {
		if err := each(i, im.Size, func(ctx context.Context, count *counter) error { return c.image(ctx, im, count) }); err != nil {
			return err
		}
	}
	if err := c.stop(ctx, vols, &j, s); err != nil {
		return err
	}
	for i, v := range vols {
		// Read once there and once here.
		if err := each(len(images)+i, 2*v.Size, func(ctx context.Context, count *counter) error { return c.volume(ctx, v, &j, count) }); err != nil {
			return err
		}
	}
	if some {
		return ErrSome
	}
	return nil
}

func full(err error) bool { return strings.Contains(err.Error(), "no space left on device") }

// away tells whether one of the engines no longer answers.
func (c *Copier) away(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, cl := range []*docker.Client{c.From, c.To} {
		if _, err := cl.InfoAPI(ctx); err != nil {
			return true
		}
	}
	return false
}

func (c *Copier) image(ctx context.Context, im Image, count *counter) error {
	if im.Target == Same {
		return nil
	}
	q := url.Values{"names": im.Names}
	resp, err := c.From.DoRaw(ctx, http.MethodGet, "/images/get?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := c.To.ImageLoad(ctx, count.reading(resp.Body)); err != nil {
		return err
	}
	state, err := c.state(ctx, im.Names)
	if err == nil && state != Same {
		err = errors.New("the image is not the same on the other engine")
	}
	return err
}

// stop stops the containers that use the volumes, all of them before the first is read: those of one
// project belong together.
func (c *Copier) stop(ctx context.Context, vols []Volume, j *journal, s *showing) error {
	all, err := containers(ctx, c.From)
	if err != nil {
		return err
	}
	var list []container
	for _, x := range all {
		if x.runs() && slices.ContainsFunc(vols, func(v Volume) bool { return !v.Outside && v.Skip == "" && x.uses(v.Name) }) {
			// Looked at now: it may have been started since the plan.
			if once, err := removedAtItsEnd(ctx, c.From, x.ID); err != nil || once {
				continue // its volume is refused below, as something uses it
			}
			list = append(list, x)
			j.Stopped = append(j.Stopped, stopped{x.ID, x.name()})
		}
	}
	if len(list) == 0 {
		return nil
	}
	if err := c.write(*j); err != nil {
		j.Stopped = nil
		return err
	}
	s.change(func(p *Progress) {
		for _, x := range list {
			p.Stopped = append(p.Stopped, x.name())
		}
	})
	errs := make([]error, len(list))
	var wg sync.WaitGroup
	for i, x := range list {
		wg.Go(func() {
			if err := c.From.DoJSON(ctx, http.MethodPost, "/containers/"+x.ID+"/stop", nil, nil); err != nil && !missing(err) {
				errs[i] = fmt.Errorf("the container %s was not stopped: %w", x.name(), err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (c *Copier) volume(ctx context.Context, v Volume, j *journal, count *counter) error {
	if v.Skip == NotLocal {
		return errors.New("its data is kept by a plugin of Docker, not by Docker itself")
	}
	list, err := volumes(ctx, c.From)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(x volume) bool { return x.Name == v.Name })
	if i < 0 {
		return errors.New("it is no longer there")
	}
	resting := func() error {
		all, err := containers(ctx, c.From)
		if err != nil || v.Outside {
			return err
		}
		for _, x := range all {
			if x.runs() && x.uses(v.Name) {
				return fmt.Errorf("the container %s uses it: stop it first", x.name())
			}
		}
		return nil
	}
	if err := resting(); err != nil {
		return err
	}
	if v.Target == Other {
		// Only a volume no container has can be replaced: Docker refuses the others.
		if err := c.To.DoJSON(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(v.Name), nil, nil); err != nil && !missing(err) {
			return err
		}
	}
	// One that came meanwhile is somebody's: making it again would give that one.
	there, err := volumes(ctx, c.To)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(there, func(x volume) bool { return x.Name == v.Name }) {
		return errors.New("the other engine has a volume of that name by now")
	}
	j.Volume = v.Name
	if err := c.write(*j); err != nil {
		j.Volume = ""
		return err
	}
	err = c.To.DoJSON(ctx, http.MethodPost, "/volumes/create", map[string]any{"Name": v.Name, "Driver": "local", "DriverOpts": list[i].Options, "Labels": list[i].Labels}, nil)
	if err == nil && !v.Outside {
		_, err = copyVolume(ctx, c.From, c.To, v.Name, count)
	}
	if err == nil {
		err = resting() // started by somebody meanwhile: what was read may not fit together
	}
	if err != nil {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if e := c.dropVolume(clean, v.Name); e != nil {
			return errors.Join(err, e)
		}
	}
	j.Volume = ""
	return errors.Join(err, c.write(*j))
}

// showing tells of the progress, not more often than an eye sees.
type showing struct {
	mu   sync.Mutex
	p    Progress
	show func(Progress)
}

func (s *showing) change(do func(*Progress)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	do(&s.p)
	p := s.p
	p.Items, p.Stopped = slices.Clone(p.Items), slices.Clone(p.Stopped)
	if s.show != nil {
		s.show(p)
	}
}

// counter counts the bytes of one item, and ends it where nothing passes anymore.
type counter struct {
	n    atomic.Int64
	end  chan struct{}
	over chan struct{}
	stop func()
}

// reading counts what is read of r.
func (c *counter) reading(r io.Reader) io.Reader { return io.TeeReader(r, c) }

func (c *counter) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

func (s *showing) counting(ctx context.Context) (context.Context, *counter) {
	ctx, cancel := context.WithCancelCause(ctx)
	c := &counter{end: make(chan struct{}), over: make(chan struct{})}
	c.stop = func() { close(c.end); <-c.over; cancel(nil) }
	go func() {
		defer close(c.over)
		t := time.NewTicker(300 * time.Millisecond)
		defer t.Stop()
		moved := time.Now()
		for was := int64(0); ; {
			select {
			case <-c.end:
				return
			case <-t.C:
			}
			if n := c.n.Load(); n != was {
				was, moved = n, time.Now()
				s.change(func(p *Progress) { p.Done, p.Total = n, max(p.Total, n) })
			} else if time.Since(moved) > standstill {
				cancel(errors.New("Docker has stopped answering"))
				return
			}
		}
	}()
	return ctx, c
}
