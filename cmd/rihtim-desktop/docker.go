package main

import (
	"context"
	"fmt"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The Docker screens: the whole engine, whatever the workspace (or none).

func (a *App) withTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, d)
}

func (a *App) DockerInfo() (docker.Info, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.GetInfo(ctx)
}

func (a *App) DockerDiskUsage() ([]docker.Usage, error) {
	ctx, cancel := a.withTimeout(60 * time.Second)
	defer cancel()
	return docker.DiskUsage(ctx)
}

func (a *App) DockerContainers() ([]docker.Container, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.Containers(ctx)
}

func (a *App) DockerStats() ([]docker.Stat, error) {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return docker.Stats(ctx)
}

func (a *App) DockerObjects() (docker.Objects, error) {
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	return docker.GetObjects(ctx)
}

func (a *App) DockerNetworks() ([]docker.Network, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.Networks(ctx)
}

func (a *App) DockerContainerAction(action, id string) error {
	if a.guardrails != nil && (action == "stop" || action == "restart" || action == "kill" || action == "remove") {
		a.guardrails.MarkUserAction(id)
	}
	started := time.Now()
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	defer func() {
		a.watcher.poke()
		if a.collector != nil {
			a.collector.TriggerNow()
		}
	}()
	err := docker.ContainerAction(ctx, action, id)
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit(action, shortID(id), status, time.Since(started), detail)
	return err
}

// DockerRemoveProject removes a compose project as docker compose down does: its containers (stopped
// first) with their anonymous volumes, then its networks. Named volumes and images are kept.
func (a *App) DockerRemoveProject(project string) (docker.ProjectRemoved, error) {
	started := time.Now()
	ctx, cancel := a.withTimeout(5 * time.Minute)
	defer cancel()
	defer func() {
		a.watcher.poke()
		if a.collector != nil {
			a.collector.TriggerNow()
		}
	}()
	res, err := docker.RemoveProject(ctx, project, func(id string) {
		if a.guardrails != nil {
			a.guardrails.MarkUserAction(id)
		}
	})
	status, detail := "ok", fmt.Sprintf("%d containers, %d networks", len(res.Containers), len(res.Networks))
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("remove", "project:"+project, status, time.Since(started), detail)
	return res, err
}

// DockerFollowLogs follows the log of a container, or of a compose project's containers together
// (project set), as dklogs:batch events until StopLogs(lid): the last tail lines, then the new ones.
// dklogs:end tells that it could not go on. The caller names it: its first lines can come before
// this returns.
func (a *App) DockerFollowLogs(lid, id, project string, tail int) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	// A page loaded again names its logs afresh.
	if old := a.logs[lid]; old != nil {
		old()
	}
	a.logs[lid] = cancel
	a.mu.Unlock()
	go func() {
		err := docker.FollowLogs(ctx, id, project, tail, func(b docker.LogBatch) {
			runtime.EventsEmit(a.ctx, "dklogs:batch", map[string]any{"id": lid, "lines": b.Lines, "sources": b.Sources})
		})
		a.mu.Lock()
		// Not another one under the same name.
		if ctx.Err() == nil {
			delete(a.logs, lid)
		}
		a.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			runtime.EventsEmit(a.ctx, "dklogs:end", map[string]string{"id": lid, "error": err.Error()})
		}
		cancel()
	}()
}

func (a *App) DockerInspect(kind, id string) (string, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.Inspect(ctx, kind, id)
}

func (a *App) DockerRemoveImage(ref string, force bool) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	err := docker.RemoveImage(ctx, ref, force)
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("remove", "image:"+ref, status, time.Since(started), detail)
	return err
}

func (a *App) DockerRemoveVolume(name string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	err := docker.RemoveVolume(ctx, name)
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("remove", "volume:"+name, status, time.Since(started), detail)
	return err
}

func (a *App) DockerRemoveNetwork(id string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	err := docker.RemoveNetwork(ctx, id)
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("remove", "network:"+shortID(id), status, time.Since(started), detail)
	return err
}

// DockerPull pulls an image again as a task: the Activity view shows its progress.
func (a *App) DockerPull(ref string) (string, error) {
	return a.startTask("Pull "+ref, "", true, func(ctx context.Context, out *eventWriter) error {
		return docker.Pull(ctx, out, ref)
	})
}

// DockerPrune removes what nothing uses (docker.Prune's kinds) and returns docker's report.
func (a *App) DockerPrune(what string) (string, error) {
	started := time.Now()
	ctx, cancel := a.withTimeout(10 * time.Minute)
	defer cancel()
	defer func() {
		a.watcher.poke()
		if a.collector != nil {
			a.collector.InvalidateDiskCache()
		}
	}()
	out, err := docker.Prune(ctx, what)
	if err != nil {
		a.recordAudit("prune", what, "error", time.Since(started), err.Error())
		return out, err
	}
	a.recordAudit("prune", what, "ok", time.Since(started), firstLine(out))
	return out, nil
}
