package main

import (
	"context"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
)

// What the window asks for as it opens is also what the app reads by itself at the same moment
// (the watcher's first status, the Docker check started at startup): the window waits for those
// reads rather than running a second docker command of its own.

// dockerFresh is how long a Docker check that passed answers for the next ones: Workspace() is asked
// after every save and switch, and losing Docker meanwhile is told by the collector and the watcher.
const dockerFresh = 3 * time.Second

// checkDocker is what a dockerCheck runs (tests replace it).
var checkDocker = stack.CheckDocker

// dockerCheck shares stack.CheckDocker among its callers: one check at a time, the ones that come
// meanwhile wait for it; a pass is reused for dockerFresh, a failure never (the banner's retry).
type dockerCheck struct {
	mu   sync.Mutex
	busy chan struct{}
	at   time.Time
	err  error
}

func (d *dockerCheck) check(ctx context.Context) error {
	d.mu.Lock()
	if d.busy == nil && d.err == nil && !d.at.IsZero() && time.Since(d.at) < dockerFresh {
		d.mu.Unlock()
		return nil
	}
	if d.busy == nil {
		done := make(chan struct{})
		d.busy = done
		if !d.at.IsZero() { // the first one is of somebody who opens Rıhtım; the others only look
			ctx = run.Look(ctx)
		}
		go func() {
			err := checkDocker(ctx)
			if run.Asleep(err) {
				err = nil // it opens when it is needed
			}
			d.mu.Lock()
			d.err, d.at, d.busy = err, time.Now(), nil
			d.mu.Unlock()
			close(done)
		}()
	}
	busy := d.busy
	d.mu.Unlock()
	<-busy
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// statusReads are the watcher's status reads in progress, by workspace root: Status() asked while
// one runs takes its result.
type statusReads struct {
	mu    sync.Mutex
	reads map[string]*statusRead
}

type statusRead struct {
	done     chan struct{}
	services []stack.ServiceStatus
	err      error
}

// read runs one status read for root that others may join.
func (r *statusReads) read(root string, fn func() ([]stack.ServiceStatus, error)) ([]stack.ServiceStatus, error) {
	sr := &statusRead{done: make(chan struct{})}
	r.mu.Lock()
	if r.reads == nil {
		r.reads = map[string]*statusRead{}
	}
	r.reads[root] = sr
	r.mu.Unlock()
	sr.services, sr.err = fn()
	r.mu.Lock()
	if r.reads[root] == sr {
		delete(r.reads, root)
	}
	r.mu.Unlock()
	close(sr.done)
	return sr.services, sr.err
}

// join waits for the read of root in progress, if there is one; ok is false when there is none.
func (r *statusReads) join(ctx context.Context, root string) (services []stack.ServiceStatus, err error, ok bool) {
	r.mu.Lock()
	sr := r.reads[root]
	r.mu.Unlock()
	if sr == nil {
		return nil, nil, false
	}
	select {
	case <-sr.done:
		return sr.services, sr.err, true
	case <-ctx.Done():
		return nil, nil, false
	}
}
