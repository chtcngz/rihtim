package main

import (
	"context"
	"errors"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/i18n"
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
	m.OnPull = func(p explorer.PullStatus) { runtime.EventsEmit(ctx, "explorer:pull", p) }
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
	return a.openExplorer(containerID, nil, false)
}

// OpenExplorerWithLogin opens it again with a login the developer typed, where the panel asked
// for one (phase login).
func (a *App) OpenExplorerWithLogin(containerID string, login explorer.Login) (explorer.SessionInfo, error) {
	return a.openExplorer(containerID, &login, false)
}

func (a *App) closeKafkaAgents() {
	if a.explorers != nil {
		a.explorers.CloseKafkaAgents()
	}
}

func (a *App) OpenKafka(containerID string, login explorer.Login) (explorer.SessionInfo, error) {
	if login == (explorer.Login{}) || login == (explorer.Login{Mechanism: login.Mechanism}) {
		return a.openExplorer(containerID, nil, true)
	}
	return a.openExplorer(containerID, &login, true)
}

func (a *App) openExplorer(containerID string, login *explorer.Login, native bool) (explorer.SessionInfo, error) {
	if a.explorers == nil {
		return explorer.SessionInfo{}, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	open := a.explorers.Open
	if native {
		open = a.explorers.OpenKafka
	}
	s, err := open(ctx, containerID, login)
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

// ExplorerImages are the tools' images and whether the engine has them (the Tools screen).
func (a *App) ExplorerImages() ([]explorer.ToolImage, error) {
	if a.explorers == nil {
		return nil, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return a.explorers.ToolImages(ctx)
}

// PullExplorerImage downloads a tool's image (an engine that is online).
func (a *App) PullExplorerImage(image string) error {
	if a.explorers == nil {
		return errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(30 * time.Minute)
	defer cancel()
	err := a.explorers.PullImage(ctx, image)
	a.recordAudit("pull", image, auditStatus(err), 0, "service explorer image")
	return err
}

// ExplorerPullSources are where the tools' images are pulled from: the registry chosen, those docker
// login signed in to, else Docker Hub.
func (a *App) ExplorerPullSources() (explorer.PullSources, error) {
	if a.explorers == nil {
		return explorer.PullSources{}, errors.New("service explorers are unavailable")
	}
	return a.explorers.Sources(), nil
}

// SetExplorerRegistry chooses the registry (and path) the tools' images are pulled through; ""
// for the ones docker login signed in to.
func (a *App) SetExplorerRegistry(registry string) (explorer.PullSources, error) {
	if a.explorers == nil {
		return explorer.PullSources{}, errors.New("service explorers are unavailable")
	}
	a.explorers.SetRegistry(registry)
	return a.explorers.Sources(), nil
}

// CheckExplorerImageUpdates asks the registry whether newer images of the tools are there.
func (a *App) CheckExplorerImageUpdates() ([]explorer.ToolUpdate, error) {
	if a.explorers == nil {
		return nil, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(45 * time.Second)
	defer cancel()
	return a.explorers.CheckUpdates(ctx)
}

// LoadExplorerImageFile asks for an image archive (docker save's .tar or .tar.gz) and loads it as
// the tool's image. "" where the developer chose none.
func (a *App) LoadExplorerImageFile(image string) (string, error) {
	if a.explorers == nil {
		return "", errors.New("service explorers are unavailable")
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.F("The image archive of %s", image),
		Filters: []runtime.FileFilter{{DisplayName: i18n.T("Image archives (*.tar.gz, *.tgz, *.tar)"), Pattern: "*.tar.gz;*.tgz;*.tar"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	ctx, cancel := a.withTimeout(30 * time.Minute)
	defer cancel()
	ref, err := a.explorers.LoadImageFile(ctx, image, path)
	a.recordAudit("load", image, auditStatus(err), 0, path)
	return ref, err
}

// RemoveExplorerImage removes a tool's image from the engine.
func (a *App) RemoveExplorerImage(image string) error {
	if a.explorers == nil {
		return errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	err := a.explorers.RemoveImage(ctx, image)
	a.recordAudit("remove", image, auditStatus(err), 0, "service explorer image")
	return err
}

func auditStatus(err error) string {
	if err != nil {
		return "error"
	}
	return "ok"
}
