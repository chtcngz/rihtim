package snapshot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// mountWatch follows, from the engine's events, which containers mount volumes during a restore. One
// that comes and goes between two looks at the engine is seen here only.
type mountWatch struct {
	e      engine
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	seen    map[string]bool // the names of our own containers made since
	foreign []string        // the volumes others mounted
}

func (e engine) watchMounts(ctx context.Context) (*mountWatch, error) {
	ctx, cancel := context.WithCancel(ctx)
	w := &mountWatch{e: e, cancel: cancel, done: make(chan struct{}), seen: map[string]bool{}}
	cmd := run.Command(ctx, "docker", "events", "--filter", "type=container", "--filter", "type=volume", "--filter", "event=create", "--filter", "event=mount", "--format", "{{json .}}")
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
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
			case ev.Type == "container" && ev.Action == "create" && mine:
				own[ev.Actor.ID], w.seen[name] = true, true
			case ev.Type == "volume" && ev.Action == "mount" && !own[ev.Actor.Attributes["container"]]:
				w.foreign = append(w.foreign, ev.Actor.ID)
			}
			w.mu.Unlock()
		}
		cancel()
		_ = cmd.Wait()
	}()
	if err = w.check(ctx, nil); err != nil {
		w.stop()
		return nil, err
	}
	return w, nil
}

func (w *mountWatch) stop() {
	w.cancel()
	<-w.done
}

// check fails when another container has mounted one of the volumes so far. An empty container of our
// own marks "so far": once its event is in, so are all before it. Without it nothing is known, which
// fails too.
func (w *mountWatch) check(ctx context.Context, volumes []Volume) error {
	for range 5 { // the first ones may come before the engine has begun to tell
		mark := helperName()
		if _, err := query(ctx, "run", "--rm", "--name", mark, "--label", ownerLabel+"="+w.e.owner, "--network=none", HelperImage, "true"); err != nil {
			return errors.Join(err, discard(ctx, mark))
		}
		for until := time.Now().Add(3 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			w.mu.Lock()
			seen, foreign := w.seen[mark], slices.Clone(w.foreign)
			w.mu.Unlock()
			if seen {
				for _, v := range volumes {
					if slices.Contains(foreign, v.Name) {
						return errors.New(i18n.F("Another container used the volume %s during the restore", v.Name))
					}
				}
				return nil
			}
			select {
			case <-w.done:
				return errors.New(i18n.T("Docker's events cannot be followed"))
			default:
			}
		}
	}
	return errors.New(i18n.T("Docker's events cannot be followed"))
}
