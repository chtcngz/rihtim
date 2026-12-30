package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/disk"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/enginecopy"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/ownengine"
)

// From Docker Desktop to Rıhtım's own engine, for somebody who wants to move: the engine is set up beside
// Docker Desktop, images and volumes are copied, Rıhtım is switched to it to try it. Docker Desktop keeps
// everything it has, and every other program goes on using it until the person removes it. The engine
// takes over then (afterDesktop).

const (
	copyTask    = "Copy to Rıhtım's Docker engine"
	commandTask = "Set up the docker command"
	// ownContext is the entry of Rıhtım's own engine among the Docker environments.
	ownContext = "rihtim-engine"
)

type engineCopy struct {
	mu   sync.Mutex
	last *enginecopy.Progress
	stop context.CancelFunc
	over chan struct{}
}

// CopyPlan is what there is to copy, and the room for it.
type CopyPlan struct {
	enginecopy.Plan
	Free int64 `json:"free"` // on the disk of the engine; 0: not known
}

// Of the computer; replaced in tests.
var copySystem = struct {
	from, to func() *docker.Client
	start    func(ctx context.Context) error // Rıhtım's own engine
	free     func() (int64, error)
	journal  func() string
	// What Docker Desktop took along or left behind.
	lacks    func() (bool, error)
	bring    func(ctx context.Context, log io.Writer) error
	leftover func() (bool, error)
	// How long it has to be away to count as removed: an update of it takes its files away for a while.
	gone time.Duration
}{
	gone: 4 * time.Minute,
	from: func() *docker.Client {
		return docker.NewClient(docker.DockerContext{ID: "desktop", Type: docker.ContextNpipe, Host: "npipe:////./pipe/docker_engine"})
	},
	to: func() *docker.Client {
		return docker.NewClient(docker.DockerContext{ID: ownContext, Type: docker.ContextNpipe, Host: ownengine.Host})
	},
	start: func(ctx context.Context) error { return ownengine.Start(ctx, version) },
	free: func() (int64, error) {
		u, err := disk.Usage(ownengine.Dir())
		if err != nil {
			return 0, err
		}
		return int64(u.Free), nil
	},
	journal: func() string { return filepath.Join(ownengine.Dir(), "copy.json") },
	lacks: func() (bool, error) {
		i, err := ownInstaller(func(ownengine.Setup) {}, io.Discard)
		return err == nil && i.LacksCommand(), err
	},
	bring: func(ctx context.Context, log io.Writer) error {
		i, err := ownInstaller(func(ownengine.Setup) {}, log)
		if err != nil {
			return err
		}
		return i.BringCommand(ctx)
	},
	leftover: func() (bool, error) {
		dir := os.Getenv("DOCKER_CONFIG")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return false, err
			}
			dir = filepath.Join(home, ".docker")
		}
		return ownengine.ClearLeftovers(dir, func(program string) bool { _, err := exec.LookPath(program); return err == nil })
	},
}

// SetUpOwnEngineBeside sets it up on a computer that has Docker Desktop, for whoever asks for it there.
func (a *App) SetUpOwnEngineBeside(anyway bool) (string, error) {
	if !ownSystem.windows {
		return "", errors.New("Rıhtım's own engine is for Windows")
	}
	if !ownSystem.desktop() {
		return a.SetUpOwnEngine(anyway)
	}
	return a.setUpOwn(anyway)
}

func usesOwnEngine(cl *docker.Client) bool {
	return cl != nil && strings.EqualFold(cl.EffectiveHost(), ownengine.Host)
}

// localClient leads to this computer's engine: the one of its usual address, or Rıhtım's own where the
// window is switched to that.
func localClient() *docker.Client {
	if cl := docker.DefaultManager().ActiveClient(); usesOwnEngine(cl) {
		return cl
	}
	return docker.DefaultManager().Client(docker.ContextLocal)
}

// UseOwnEngine switches Rıhtım to its own engine, or back to Docker Desktop.
func (a *App) UseOwnEngine(on bool) error {
	if !on {
		_, err := a.SwitchDockerContext(docker.ContextLocal)
		return err
	}
	if !ownSystem.windows || !ownSystem.installed() {
		return errors.New("Rıhtım's own engine is not on this computer")
	}
	c, ok := a.contexts.Get(ownContext)
	if !ok || c.Host != ownengine.Host {
		if _, err := a.contexts.Upsert(docker.DockerContext{ID: ownContext, Name: i18n.T("Rıhtım's engine"), Type: docker.ContextNpipe, Host: ownengine.Host, Environment: "local"}); err != nil {
			return err
		}
	}
	_, err := a.SwitchDockerContext(ownContext)
	return err
}

// dropOwnContext goes back to the usual address, which leads to Rıhtım's own engine or to nothing now.
func (a *App) dropOwnContext() {
	if _, ok := a.contexts.Get(ownContext); ok {
		if err := a.contexts.Delete(ownContext); err != nil {
			dockerLog.Warn("the entry of Rıhtım's own engine stays", "err", err)
			return
		}
		emit(a.ctx, "docker:context", nil) // the window shows the engine it was switched to
	}
}

func (a *App) copier(show func(enginecopy.Progress)) (c *enginecopy.Copier, end func()) {
	from, to := copySystem.from(), copySystem.to()
	return &enginecopy.Copier{From: from, To: to, Journal: copySystem.journal(), Free: copySystem.free, Show: show},
		func() { _ = from.Close(); _ = to.Close() }
}

// ready tells whether both engines can be asked; Rıhtım's own is started.
func (a *App) copyReady(ctx context.Context, c *enginecopy.Copier) error {
	if !ownSystem.windows || !ownSystem.installed() {
		return errors.New("Rıhtım's own engine is not on this computer")
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	info, err := c.From.InfoAPI(short)
	if err != nil {
		return errors.New("Docker Desktop does not run: start it first")
	}
	if info.OSType == "windows" {
		return errors.New("Docker Desktop runs Windows containers now: switch it to Linux containers first")
	}
	if err := copySystem.start(ctx); err != nil {
		return err
	}
	to, err := c.To.InfoAPI(ctx)
	if err == nil && to.ID != "" && to.ID == info.ID {
		err = errors.New("both addresses lead to the same Docker")
	}
	return err
}

// EngineCopyPlan looks at what Docker Desktop has, and what of it is on Rıhtım's engine.
func (a *App) EngineCopyPlan() (CopyPlan, error) {
	ctx, cancel := a.withTimeout(5 * time.Minute)
	defer cancel()
	c, end := a.copier(nil)
	defer end()
	if err := a.copyReady(ctx, c); err != nil {
		return CopyPlan{}, inTongue(err)
	}
	p, err := c.Plan(ctx)
	if err != nil {
		return CopyPlan{}, inTongue(err)
	}
	free, _ := c.Free()
	return CopyPlan{p, free}, nil
}

func inTongue(err error) error { return errors.New(i18n.Error(err.Error())) }

// EngineCopyState is the copying that runs, or the last one of this window; nil: none.
func (a *App) EngineCopyState() *enginecopy.Progress {
	a.copying.mu.Lock()
	defer a.copying.mu.Unlock()
	return a.copying.last
}

// CopyToOwnEngine copies images and volumes from Docker Desktop, as a task.
func (a *App) CopyToOwnEngine(w enginecopy.Wish) (string, error) {
	if len(w.Images)+len(w.Volumes) == 0 {
		return "", errors.New("nothing is chosen")
	}
	return a.startTask(copyTask, engineTask, true, func(ctx context.Context, out *eventWriter) error {
		return a.copyEngine(ctx, func(ctx context.Context) error {
			said := map[string]string{}
			c, end := a.copier(func(p enginecopy.Progress) {
				for i, x := range p.Items {
					p.Items[i].Error = i18n.Error(x.Error)
					if key := x.Kind + x.Name; said[key] != x.State && x.State != "todo" {
						said[key] = x.State
						line := x.Name + ": " + i18n.T(x.State)
						if x.Error != "" {
							line += ": " + p.Items[i].Error
						}
						_, _ = io.WriteString(out, line+"\n")
					}
				}
				a.copying.mu.Lock()
				a.copying.last = &p
				a.copying.mu.Unlock()
				emit(a.ctx, "engine:copy", p)
			})
			defer end()
			if err := a.copyReady(ctx, c); err != nil {
				return err
			}
			return c.Copy(ctx, w)
		})
	})
}

// copyEngine runs do so that the app, when it is closed, can wait until everything is put right.
func (a *App) copyEngine(ctx context.Context, do func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	over := make(chan struct{})
	defer close(over)
	a.copying.mu.Lock()
	a.copying.last, a.copying.stop, a.copying.over = nil, cancel, over
	a.copying.mu.Unlock()
	return do(ctx)
}

// endEngineCopy stops a copying as the app is closed: the containers it stopped are started again. What
// takes longer is done at the next start.
func (a *App) endEngineCopy(wait time.Duration) {
	a.copying.mu.Lock()
	stop, over := a.copying.stop, a.copying.over
	a.copying.mu.Unlock()
	if stop == nil {
		return
	}
	stop()
	select {
	case <-over:
	case <-time.After(wait):
	}
}

// watchDesktop puts right what a copying that was cut short left, once both engines answer; and lets
// Rıhtım's own engine take over where Docker Desktop was removed.
func (a *App) watchDesktop(ctx context.Context, every time.Duration) {
	if !ownSystem.windows {
		return
	}
	since := time.Now().Add(copySystem.gone / -2)
	var next time.Time // no attempt before it
	for {
		if ownSystem.installed() && time.Now().After(next) {
			var err error
			if ownSystem.desktop() {
				since = time.Now()
				err = a.recoverCopy(ctx)
			} else if time.Since(since) >= copySystem.gone {
				err = a.afterDesktop(ctx)
			}
			if err != nil {
				dockerLog.Warn("what Docker Desktop left was not put right", "err", err)
				next = time.Now().Add(20 * every)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (a *App) recoverCopy(ctx context.Context) error {
	if !enginecopy.Unfinished(copySystem.journal()) || a.engineBusy() {
		return nil
	}
	c, end := a.copier(nil)
	defer end()
	short, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := c.From.InfoAPI(short); err != nil {
		return nil // Docker Desktop is not open: later
	}
	return a.engineWork(ctx, copyTask, func(ctx context.Context, _ io.Writer) error {
		c, end := a.copier(nil)
		defer end()
		if err := copySystem.start(ctx); err != nil {
			return err
		}
		return c.Recover(ctx)
	})
}

// engineWork does a task nobody asked for, and waits for its end.
func (a *App) engineWork(ctx context.Context, title string, do func(context.Context, io.Writer) error) error {
	done := make(chan error, 1)
	if _, err := a.startTask(title, engineTask, false, func(ctx context.Context, out *eventWriter) error {
		err := do(ctx, out)
		done <- err
		return err
	}); err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return nil
	}
}

func (a *App) engineBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.tasks {
		if t.Running && t.Service == engineTask {
			return true
		}
	}
	return false
}

// afterDesktop is done again and again where there is no Docker Desktop, and mostly finds nothing to do.
func (a *App) afterDesktop(ctx context.Context) error {
	if a.engineBusy() {
		return nil
	}
	if _, ok := a.contexts.Get(ownContext); ok {
		a.dropOwnContext()
	}
	// Its containers are gone with it, and what it had half copied is of no use.
	if enginecopy.Unfinished(copySystem.journal()) {
		c, end := a.copier(nil)
		err := c.Abandon(ctx)
		end()
		if err != nil {
			return err
		}
	}
	if changed, err := copySystem.leftover(); err != nil {
		return err
	} else if changed {
		dockerLog.Info("the docker command no longer looks for Docker Desktop")
	}
	if lacks, err := copySystem.lacks(); err != nil || !lacks {
		return err
	}
	return a.engineWork(ctx, commandTask, copySystem.bring)
}
