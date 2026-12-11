package main

import (
	"context"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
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
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	defer func() {
		a.watcher.poke()
		if a.collector != nil {
			a.collector.TriggerNow()
		}
	}()
	return docker.ContainerAction(ctx, action, id)
}

func (a *App) DockerLogs(id string, tail int) (string, error) {
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return docker.Logs(ctx, id, tail)
}

func (a *App) DockerInspect(kind, id string) (string, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.Inspect(ctx, kind, id)
}

func (a *App) DockerRemoveImage(ref string, force bool) error {
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	return docker.RemoveImage(ctx, ref, force)
}

func (a *App) DockerRemoveVolume(name string) error {
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	return docker.RemoveVolume(ctx, name)
}

func (a *App) DockerRemoveNetwork(id string) error {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.RemoveNetwork(ctx, id)
}

// DockerPull pulls an image again as a task: the Activity view shows its progress.
func (a *App) DockerPull(ref string) (string, error) {
	return a.startTask("Pull "+ref, "", true, func(ctx context.Context, out *eventWriter) error {
		return docker.Pull(ctx, out, ref)
	})
}

// DockerPrune removes what nothing uses (docker.Prune's kinds) and returns docker's report.
func (a *App) DockerPrune(what string) (string, error) {
	ctx, cancel := a.withTimeout(10 * time.Minute)
	defer cancel()
	defer func() {
		a.watcher.poke()
		if a.collector != nil {
			a.collector.InvalidateDiskCache()
		}
	}()
	return docker.Prune(ctx, what)
}
