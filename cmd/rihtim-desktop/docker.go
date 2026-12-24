package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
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
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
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
	done, busy := a.beginChange()
	if busy != nil {
		return docker.ProjectRemoved{}, busy
	}
	defer done()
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
			emit(a.ctx, "dklogs:batch", map[string]any{"id": lid, "lines": b.Lines, "sources": b.Sources})
		})
		a.mu.Lock()
		// Not another one under the same name.
		if ctx.Err() == nil {
			delete(a.logs, lid)
		}
		a.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			emit(a.ctx, "dklogs:end", map[string]string{"id": lid, "error": i18n.Error(err.Error())})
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
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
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
		if a.pulls != nil {
			return a.pullImage(ctx, ref, "pull "+ref, out)
		}
		return docker.Pull(ctx, out, ref)
	})
}

// DockerPrune removes what nothing uses (docker.Prune's kinds) and returns docker's report.
func (a *App) DockerPrune(what string) (string, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return "", busy
	}
	defer done()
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

// DockerRemoveImages removes the images picked in the clean-up preview, those no container uses
// (docker.RemoveUnusedImages), and tells which stayed and why.
func (a *App) DockerRemoveImages(ids []string) (docker.ImageCleanup, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return docker.ImageCleanup{}, busy
	}
	defer done()
	started := time.Now()
	ctx, cancel := a.withTimeout(10 * time.Minute)
	defer cancel()
	defer func() {
		a.watcher.poke()
		if a.collector != nil {
			a.collector.InvalidateDiskCache()
		}
	}()
	res, err := docker.RemoveUnusedImages(ctx, ids)
	status, detail := "ok", fmt.Sprintf("Removed %d images, freed %s", res.Removed, docker.FormatBytes(res.Freed))
	if len(res.Kept) > 0 {
		detail += fmt.Sprintf(", %d kept", len(res.Kept))
	}
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("prune", "images-picked", status, time.Since(started), detail)
	return res, err
}

// DockerImageMeta inspects the images the containers run: when each was built, the digests it was
// pulled by.
func (a *App) DockerImageMeta(refs []string) map[string]docker.ImageMeta {
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return docker.ImageMetas(ctx, refs)
}

// imageUpdates keeps what the registries answered for a while: asking each time would be slow, and
// Docker Hub counts the requests.
var imageUpdates = struct {
	sync.Mutex
	m map[string]docker.ImageUpdate
}{m: map[string]docker.ImageUpdate{}}

const imageUpdateTTL = 6 * time.Hour

// DockerCheckImageUpdates asks the registries whether their tags name other images than the ones
// here. Answers younger than imageUpdateTTL are kept, unless force.
func (a *App) DockerCheckImageUpdates(refs []string, force bool) map[string]docker.ImageUpdate {
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	metas := docker.ImageMetas(ctx, refs)
	out := map[string]docker.ImageUpdate{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for ref, meta := range metas {
		imageUpdates.Lock()
		old, ok := imageUpdates.m[ref]
		imageUpdates.Unlock()
		if ok && !force && old.Error == "" {
			if t, err := time.Parse(time.RFC3339, old.Checked); err == nil && time.Since(t) < imageUpdateTTL && sameDigests(old, meta) {
				out[ref] = old
				continue
			}
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(ref string, meta docker.ImageMeta) {
			defer wg.Done()
			defer func() { <-sem }()
			u := docker.CheckImageUpdate(ctx, ref, meta)
			mu.Lock()
			out[ref] = u
			mu.Unlock()
			imageUpdates.Lock()
			imageUpdates.m[ref] = u
			imageUpdates.Unlock()
		}(ref, meta)
	}
	wg.Wait()
	return out
}

// sameDigests: a kept answer still holds while the image here is the one it was about (not pulled since).
func sameDigests(u docker.ImageUpdate, meta docker.ImageMeta) bool {
	if u.Built {
		return len(meta.RepoDigests) == 0
	}
	for _, d := range meta.RepoDigests {
		if strings.HasSuffix(d, "@"+u.Local) {
			return true
		}
	}
	return false
}
