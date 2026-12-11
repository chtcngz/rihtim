package main

import (
	"context"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Contexts, live collector snapshots, and infrastructure operations bound to the frontend.

// DockerContexts returns all saved Docker environments (local, SSH, TLS, socket).
func (a *App) DockerContexts() []docker.DockerContext {
	return a.contexts.List()
}

// ActiveDockerContext returns the currently selected Docker environment.
func (a *App) ActiveDockerContext() docker.DockerContext {
	return a.contexts.Active()
}

// SaveDockerContext creates or updates a Docker environment profile.
func (a *App) SaveDockerContext(c docker.DockerContext) (docker.DockerContext, error) {
	return a.contexts.Upsert(c)
}

// DeleteDockerContext removes a user-defined Docker environment profile.
func (a *App) DeleteDockerContext(id string) error {
	return a.contexts.Delete(id)
}

// SwitchDockerContext switches the active Docker environment.
func (a *App) SwitchDockerContext(id string) (docker.DockerContext, error) {
	return a.contexts.Switch(id)
}

// TestDockerContext tests connectivity and latency to a Docker environment without saving it.
func (a *App) TestDockerContext(c docker.DockerContext) docker.ContextTestResult {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	cl := docker.NewClient(c)
	defer cl.Close()
	return cl.Ping(ctx)
}

// DockerSnapshot returns the latest cached collector snapshot (or triggers an initial read if empty).
func (a *App) DockerSnapshot() docker.Snapshot {
	snap := a.collector.Latest()
	if snap.Timestamp.IsZero() {
		a.collector.TriggerNow()
		snap = a.collector.Latest()
	}
	return snap
}

// RefreshDockerSnapshot invalidates disk caches and asks the collector for an immediate refresh.
func (a *App) RefreshDockerSnapshot() {
	a.collector.InvalidateDiskCache()
}
