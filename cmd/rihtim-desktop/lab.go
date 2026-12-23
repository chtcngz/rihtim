package main

import (
	"context"
	"errors"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/lab"
)

type LabTarget struct {
	HTTPS                   bool
	Root, Revision, Service string
	Port                    int
}

func (a *App) labRead(root string) (lab.Model, *config.Config, error) {
	s, err := a.forSave(root)
	if err != nil {
		return lab.Model{}, nil, err
	}
	c, st, err := s.Load()
	if err != nil {
		return lab.Model{}, nil, errors.New("cannot load workspace configuration")
	}
	m, err := lab.Inspect(c, st)
	if err != nil {
		return lab.Model{}, nil, err
	}
	if now, e := a.current(); e != nil || now != s || m.Root != root {
		return lab.Model{}, nil, errors.New("workspace changed")
	}
	return m, c, nil
}

func (a *App) LabInspect(root string) (lab.Model, error) {
	m, _, err := a.labRead(root)
	return m, err
}

func (a *App) LabCompare(t LabTarget, other string, runtime bool) ([]lab.Variable, error) {
	s, err := a.forSave(t.Root)
	if err != nil {
		return nil, err
	}
	c, st, err := s.Load()
	if err != nil {
		return nil, errors.New("cannot load workspace")
	}
	m, err := lab.Inspect(c, st)
	if err != nil || m.Revision != t.Revision {
		return nil, errors.New("workspace changed")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()
	var rows []lab.Variable
	if runtime && other == "@report" {
		rows, err = lab.Report(ctx, c, st, t.Service)
	} else {
		rows, err = lab.Compare(ctx, c, st, t.Service, other, runtime)
	}
	if err != nil {
		return nil, err
	}
	if _, err = a.labCheck(t, false); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *App) labCheck(t LabTarget, port bool) (*config.Config, error) {
	m, c, err := a.labRead(t.Root)
	if err != nil {
		return nil, err
	}
	if t.Revision != m.Revision || (port && !m.Allows(t.Service, t.Port)) {
		return nil, errors.New("workspace or target changed, refresh tools")
	}
	return c, nil
}

func (a *App) LabDiscover(t LabTarget) (lab.Spec, error) {
	if _, err := a.labCheck(t, true); err != nil {
		return lab.Spec{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 12*time.Second)
	defer cancel()
	return lab.DiscoverWith(ctx, t.Port, t.HTTPS)
}
func (a *App) LabCall(t LabTarget, r lab.Request) (lab.Response, error) {
	if a.restoreBusy() || t.HTTPS != r.HTTPS {
		return lab.Response{}, errors.New("restore in progress or request scheme changed")
	}
	if _, err := a.labCheck(t, true); err != nil {
		return lab.Response{}, err
	}
	return lab.Call(a.ctx, t.Port, r)
}
func (a *App) LabStart(t LabTarget, f lab.Fault) (lab.Session, error) {
	if !a.labCapture.TryLock() {
		return lab.Session{}, errors.New("snapshot operation in progress")
	}
	defer a.labCapture.Unlock()
	c, err := a.labCheck(t, !f.Docker)
	if err != nil {
		return lab.Session{}, err
	}
	if f.Docker {
		s, err := a.labProxy.StartDocker(a.ctx, c, t.Service, t.Port, f)
		if err != nil {
			return lab.Session{}, err
		}
		if _, err = a.labCheck(t, false); err != nil {
			_ = a.LabStop(s.Address)
			return lab.Session{}, err
		}
		return s, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stack == nil || a.stack.Root != t.Root {
		return lab.Session{}, errors.New("workspace changed")
	}
	return a.labProxy.StartRouted(a.ctx, t.Root, t.Service, t.Port, f, func(proxy int) (string, error) {
		st, e := a.stack.Store.Load()
		if e != nil {
			return "", e
		}
		m, e := lab.Inspect(c, st)
		if e != nil || m.Revision != t.Revision {
			return "", errors.New("configuration changed")
		}
		return lab.RouteEnvironment(c, st, f.Source, t.Service, t.Port, proxy)
	})
}

func (a *App) labEnvPath(root, name string) string {
	s := a.labProxy.Current()
	if s.Root == root && s.Source == name {
		return s.File
	}
	return ""
}
func (a *App) LabSession() lab.Session { return a.labProxy.Current() }

func (a *App) LabObserve(t LabTarget) ([]lab.Observation, error) {
	c, err := a.labCheck(t, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	rows, err := lab.Observe(ctx, c, t.Service)
	if err != nil {
		return nil, err
	}
	if _, err = a.labCheck(t, false); err != nil {
		return nil, err
	}
	return rows, nil
}
func (a *App) LabStop(address string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.labProxy.Current().Address != address {
		return errors.New("test already ended or changed")
	}
	a.labProxy.Stop()
	return nil
}
func (a *App) LabSnapshots(t LabTarget) ([]lab.Snapshot, error) {
	c, err := a.labCheck(t, false)
	if err != nil {
		return nil, err
	}
	store, err := lab.NewArchiveStore(t.Root)
	if err != nil {
		return nil, err
	}
	return store.List(t.Root, c.Project)
}
func (a *App) LabCapture(t LabTarget, volumes bool) (lab.Snapshot, error) {
	if !a.labCapture.TryLock() {
		return lab.Snapshot{}, errors.New("snapshot already in progress")
	}
	defer a.labCapture.Unlock()
	c, err := a.labCheck(t, false)
	if err != nil {
		return lab.Snapshot{}, err
	}
	store, err := lab.NewArchiveStore(t.Root)
	if err != nil {
		return lab.Snapshot{}, err
	}
	ctx, cancel := context.WithCancel(a.ctx) // the operation sets its own limit, by size
	defer cancel()
	return store.Capture(ctx, c, volumes, func() error { _, err := a.labCheck(t, false); return err })
}
func (a *App) LabRestore(t LabTarget, id string) (string, error) {
	c, err := a.labCheck(t, false)
	if err != nil {
		return "", err
	}
	store, err := lab.NewArchiveStore(t.Root)
	if err != nil {
		return "", err
	}
	return store.Restore(t.Root, c.Project, id)
}

func (a *App) LabFork(t LabTarget, id string) (string, error) {
	if !a.labCapture.TryLock() {
		return "", errors.New("snapshot already in progress")
	}
	defer a.labCapture.Unlock()
	c, err := a.labCheck(t, false)
	if err != nil {
		return "", err
	}
	store, err := lab.NewArchiveStore(t.Root)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(a.ctx) // the operation sets its own limit, by size
	defer cancel()
	return store.Fork(ctx, t.Root, c.Project, id, func() error { _, err := a.labCheck(t, false); return err })
}

func (a *App) restoreBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.labRestoring
}

// beginChange is called by what changes the workspace's files, containers or volumes without being a
// task: refused during an in-place restore, which in turn waits for done.
func (a *App) beginChange() (done func(), err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.labRestoring {
		return nil, errors.New("restore in progress")
	}
	a.labChanges++
	return func() { a.mu.Lock(); a.labChanges--; a.mu.Unlock() }, nil
}

// gateSchedules holds the scheduled backups and auto-prune off during an in-place restore, and the
// restore off while one of them runs.
func (a *App) gateSchedules() {
	a.backups.SetGate(a.beginChange)
	a.guardrails.SetGate(a.beginChange)
}

func (a *App) LabInPlace(t LabTarget, id, confirm string) (string, error) {
	if !a.labCapture.TryLock() {
		return "", errors.New("snapshot already in progress")
	}
	defer a.labCapture.Unlock()
	c, e := a.labCheck(t, false)
	if e != nil {
		return "", e
	}
	store, e := lab.NewArchiveStore(t.Root)
	if e != nil {
		return "", e
	}
	a.mu.Lock()
	if a.labChanges > 0 {
		a.mu.Unlock()
		return "", errors.New("wait for the change under way to finish")
	}
	for _, job := range a.tasks {
		if job.Running {
			a.mu.Unlock()
			return "", errors.New("wait for active jobs to finish")
		}
	}
	if a.stack == nil || a.stack.Root != t.Root || a.labProxy.Current().Address != "" {
		a.mu.Unlock()
		return "", errors.New("workspace changed or chaos session active")
	}
	a.labRestoring = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.labRestoring = false; a.mu.Unlock() }()
	ctx, cancel := context.WithCancel(a.ctx) // the operation sets its own limit, by size
	defer cancel()
	return store.InPlace(ctx, c, id, confirm, func() error { _, err := a.labCheck(t, false); return err })
}

func (a *App) LabOnlineBackup(t LabTarget, kind string) (lab.LogicalBackup, error) {
	if !a.labCapture.TryLock() {
		return lab.LogicalBackup{}, errors.New("snapshot already in progress")
	}
	defer a.labCapture.Unlock()
	c, e := a.labCheck(t, false)
	if e != nil {
		return lab.LogicalBackup{}, e
	}
	store, e := lab.NewArchiveStore(t.Root)
	if e != nil {
		return lab.LogicalBackup{}, e
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Minute)
	defer cancel()
	return store.Live(ctx, c, t.Service, kind, func() error { _, err := a.labCheck(t, false); return err })
}
