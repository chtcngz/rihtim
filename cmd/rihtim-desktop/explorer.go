package main

import (
	"context"
	"errors"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// The service explorers (internal/explorer): a PostgreSQL's, a Redis' or a Kafka's own UI, in a
// panel of the window (explorer.js). Their progress comes as explorer:status events.

// explorerEngine is the engine the tools run on: the active one, where it publishes ports on this
// computer's loopback.
func (a *App) explorerEngine() (explorer.Engine, error) {
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return nil, errors.New("Docker is not reachable")
	}
	if !docker.EngineIsLocal() {
		return nil, errors.New("service explorers run on a Docker engine on this computer only")
	}
	return cl, nil
}

// startExplorers makes the explorers' manager, has the container lists name each container's
// explorer, and removes the tools a crashed run left behind.
func (a *App) startExplorers(ctx context.Context) {
	m, err := explorer.NewManager(a.explorerEngine)
	if err != nil {
		runtime.LogErrorf(ctx, "service explorers unavailable: %v", err)
		return
	}
	m.OnStatus = func(s explorer.SessionInfo) { runtime.EventsEmit(ctx, "explorer:status", s) }
	a.explorers = m
	docker.SetExplorerDetector(m.Detect)
	go func() {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if n, err := m.CleanupOrphans(cctx); err == nil && n > 0 {
			runtime.LogInfof(ctx, "removed %d explorer container(s) left by an earlier run", n)
		}
	}()
}

// OpenExplorer opens the explorer of a running container. It answers at once; the session's
// progress, then its address, come as explorer:status events.
func (a *App) OpenExplorer(containerID string) (explorer.SessionInfo, error) {
	if a.explorers == nil {
		return explorer.SessionInfo{}, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	s, err := a.explorers.Open(ctx, containerID)
	status := "ok"
	if err != nil {
		status = "error"
	}
	a.recordAudit("explorer", shortID(containerID), status, 0, s.Type)
	return s, err
}

// CloseExplorer ends a session: its tool's container is stopped and removed.
func (a *App) CloseExplorer(id string) {
	if a.explorers != nil {
		go a.explorers.Close(id)
	}
}

// ExplorerSessions are the open sessions (the page loaded again finds them).
func (a *App) ExplorerSessions() []explorer.SessionInfo {
	if a.explorers == nil {
		return nil
	}
	return a.explorers.Sessions()
}
