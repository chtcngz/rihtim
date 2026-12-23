package lab

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// mountWatch follows, from the engine's events, which containers mount the volumes under restore. A
// container that comes and goes between two looks at the engine is seen here only.
type mountWatch struct {
	d      engine
	image  string
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	seen    map[string]bool // names of the containers created since
	foreign string          // the first volume another container mounted
}

func (d engine) watchMounts(ctx context.Context, image string, volumes []string) (*mountWatch, error) {
	ctx, cancel := context.WithCancel(ctx)
	w := &mountWatch{d: d, image: image, cancel: cancel, done: make(chan struct{}), seen: map[string]bool{}}
	cmd := run.Command(ctx, "docker", "events", "--filter", "type=container", "--filter", "type=volume", "--filter", "event=create", "--filter", "event=mount", "--format", "{{json .}}")
	cmd.Env = d.env
	out, e := cmd.StdoutPipe()
	if e == nil {
		e = cmd.Start()
	}
	if e != nil {
		cancel()
		return nil, e
	}
	go func() {
		defer close(w.done)
		own := map[string]bool{}
		lines := bufio.NewScanner(out)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var ev struct {
				Type, Action string
				Actor        struct {
					ID         string
					Attributes map[string]string
				}
			}
			if json.Unmarshal(lines.Bytes(), &ev) != nil {
				break // a gap in what was seen: check refuses
			}
			name := ev.Actor.Attributes["name"]
			_, mine := helpers.Load(name)
			w.mu.Lock()
			switch {
			case ev.Type == "container" && ev.Action == "create":
				if mine {
					own[ev.Actor.ID], w.seen[name] = true, true
				}
			case ev.Type == "volume" && ev.Action == "mount" && w.foreign == "" && slices.Contains(volumes, ev.Actor.ID) && !own[ev.Actor.Attributes["container"]]:
				w.foreign = ev.Actor.ID
			}
			w.mu.Unlock()
		}
		cancel()
		_ = cmd.Wait()
	}()
	if e = w.check(ctx); e != nil {
		w.stop()
		return nil, e
	}
	return w, nil
}

func (w *mountWatch) stop() {
	w.cancel()
	<-w.done
}

// check fails when another container has mounted a volume so far. An empty container of our own marks
// "so far": once its event is in, so are all before it. Without it nothing is known, which fails too.
func (w *mountWatch) check(ctx context.Context) error {
	for range 5 { // the first ones may come before the engine has begun to tell
		mark := helperName()
		if _, e := w.d.query(ctx, "run", "--rm", "--name", mark, "--network=none", w.image, "true"); e != nil {
			return errors.Join(e, w.d.discard(mark))
		}
		for until := time.Now().Add(3 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			w.mu.Lock()
			seen, foreign := w.seen[mark], w.foreign
			w.mu.Unlock()
			if foreign != "" {
				return fmt.Errorf("another container used volume %s during the restore", foreign)
			}
			if seen {
				return nil
			}
			select {
			case <-w.done:
				return errors.New("cannot follow the engine's events")
			default:
			}
		}
	}
	return errors.New("cannot follow the engine's events")
}

// patience is how long an operation on so many bytes may take: a stuck engine ends it, a large volume
// does not. A restore reads or writes each byte some eight times.
func patience(bytes int64) time.Duration {
	return 30*time.Minute + time.Duration(bytes/(100<<20))*2*time.Minute
}

func (d engine) size(ctx context.Context, image string, volumes []string) (int64, error) {
	helper := helperName()
	args := []string{"run", "--rm", "--name", helper, "--network=none", "--read-only"}
	for i, n := range volumes {
		args = append(args, "--mount", fmt.Sprintf("type=volume,src=%s,dst=/v/%d,readonly,volume-nocopy", n, i))
	}
	out, e := d.query(ctx, append(args, image, "du", "-sk", "/v")...)
	if e != nil {
		return 0, errors.Join(e, d.discard(helper))
	}
	kib, e := strconv.ParseInt(strings.Fields(out + " x")[0], 10, 64)
	return kib << 10, e
}

// stamps identify, for each volume, its files with the change times the kernel keeps, to the
// nanosecond. No write leaves them as they were, and no program can set them back.
func (d engine) stamps(ctx context.Context, image string, volumes []string) (map[string]string, error) {
	const script = `set -o pipefail; cd /data && find . -exec stat -c '%n|%i|%s|%z' {} + | sort | sha256sum`
	stamps := map[string]string{}
	for _, n := range volumes {
		helper := helperName()
		out, e := d.query(ctx, "run", "--rm", "--name", helper, "--network=none", "--read-only", "--mount", "type=volume,src="+n+",dst=/data,readonly,volume-nocopy", image, "sh", "-ec", script)
		if e != nil {
			return nil, errors.Join(fmt.Errorf("cannot read the change times of volume %s: %w", n, e), d.discard(helper))
		}
		stamps[n] = out
	}
	return stamps, nil
}
