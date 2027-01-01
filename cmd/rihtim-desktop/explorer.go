package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/pull"
	"github.com/chtcngz/rihtim/internal/run"
)

// The service explorers (internal/explorer): a PostgreSQL, a Redis, a Kafka or a NATS in datacc, in a
// panel of the window (explorer.js). Their progress comes as explorer:status events.

// explorerEngine is the engine the tools run on: the active one, where it publishes ports on this
// computer's loopback.
func (a *App) explorerEngine() (explorer.Engine, error) {
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return nil, errors.New("Docker is not reachable")
	}
	if !cl.IsLocal() && !cl.OverSSH() { // over SSH the port is brought here
		return nil, fmt.Errorf("service UIs open only with a Docker engine on this computer; Rıhtım is connected to the one at %s", cl.HostAddress())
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
	m.OnStatus = func(s explorer.SessionInfo) { emit(ctx, "explorer:status", s) }
	m.OnPull = func(p explorer.PullStatus) { emit(ctx, "explorer:pull", p) }
	if a.pulls != nil {
		m.Pulls = a.pulls
	}
	m.KeepDir = explorer.DefaultKeepDir()
	m.CredsRoots = a.credsRoots
	m.OnSave = a.saveFromPanel
	a.explorers = m
	docker.SetExplorerDetector(m.Detect)
	go a.watchDatacc(ctx, m, time.Minute, time.Hour)
	go cleanupOrphans(ctx, m)
}

// cleanupOrphans removes the tools that a crashed run left on the engine in use.
func cleanupOrphans(ctx context.Context, m *explorer.Manager) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if n, err := m.CleanupOrphans(cctx); err == nil && n > 0 {
		runtime.LogInfof(ctx, "removed %d explorer container(s) left by an earlier run", n)
	}
}

// watchDatacc keeps datacc up to date: the manager asks the registry at most once a day, and again
// within the hour where it did not answer.
func (a *App) watchDatacc(ctx context.Context, m *explorer.Manager, first, every time.Duration) {
	for wait := first; ; wait = every {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if news, ok := m.AutoUpdate(run.Look(ctx)); ok {
			a.tellDatacc(ctx, news)
		}
	}
}

// tellDatacc tells of a datacc that updated itself, or of a version that is out and was not installed.
func (a *App) tellDatacc(ctx context.Context, news explorer.DataccNews) {
	if news.Installed {
		a.recordAudit("version", explorer.DataccImage(), "ok", 0, news.Version)
		a.notify("datacc-update", i18n.F("datacc was updated to %s", news.Version),
			i18n.T("The panels open now keep the version they opened with."))
	} else {
		a.notify("datacc-update", strings.TrimSpace(i18n.F("A new version of datacc is out: %s", news.Version)),
			i18n.T("Update it under Tools → Service UI Images."))
	}
	emit(ctx, "explorer:newversion", news)
}

// OpenExplorer opens the explorer of a running container. It answers at once; the session's
// progress, then its address, come as explorer:status events.
func (a *App) OpenExplorer(containerID string) (explorer.SessionInfo, error) {
	return a.openExplorer(containerID, func(ctx context.Context, m *explorer.Manager) (explorer.SessionInfo, error) {
		return m.Open(ctx, containerID, nil)
	})
}

// ExplorerAlive tells whether an open session's tool still runs; where it does not, the panel is opened anew.
func (a *App) ExplorerAlive(id string) bool {
	if a.explorers == nil {
		return false
	}
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	return a.explorers.Alive(ctx, id)
}

// OpenKafka opens a Kafka in datacc with the connection settings the developer typed (none:
// the container's own); with no container, the brokers at the addresses in them.
func (a *App) OpenKafka(containerID string, login explorer.Login) (explorer.SessionInfo, error) {
	return a.openExplorer(containerID, func(ctx context.Context, m *explorer.Manager) (explorer.SessionInfo, error) {
		if login == (explorer.Login{Mechanism: login.Mechanism}) {
			return m.OpenKafka(ctx, containerID, nil)
		}
		return m.OpenKafka(ctx, containerID, &login)
	})
}

// panelsOf are the kinds of panels that go when the workspace changes: with another one opened over it
// (before), all of its own. The Docker view shows the same containers, so a PostgreSQL's and a Redis' stay
// open on the way to it and back.
func panelsOf(before string) []string {
	kinds := []string{"kafka", "nats", "http"}
	if before != "" {
		kinds = append(kinds, "postgres", "redis")
	}
	return kinds
}

func (a *App) closePanels(kinds []string) {
	if a.explorers != nil {
		a.explorers.CloseTypes(kinds...)
	}
}

// saveFromPanel saves a file a panel's page gives, where the developer says. A file it takes the place
// of goes only once the new one is whole.
func (a *App) saveFromPanel(name string, file io.Reader) (err error) {
	defer func() {
		if err != nil && !errors.Is(err, explorer.ErrNotSaved) {
			emit(a.ctx, "explorer:savefailed", err.Error())
		}
	}()
	to, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: panelFileName(name)})
	if err != nil {
		return err
	}
	if to == "" {
		return explorer.ErrNotSaved
	}
	tmp, err := os.CreateTemp(filepath.Dir(to), ".rihtim-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, file)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}

// panelFileName is the name to propose for a page's file: a name alone, whatever the page gives.
func panelFileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	if name = strings.Trim(name, ". "); name == "" {
		return "file"
	}
	return name
}

func (a *App) openExplorer(containerID string, open func(context.Context, *explorer.Manager) (explorer.SessionInfo, error)) (explorer.SessionInfo, error) {
	if a.explorers == nil {
		return explorer.SessionInfo{}, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	s, err := open(ctx, a.explorers)
	a.recordAudit("explorer", shortID(containerID), auditStatus(err), 0, s.Type)
	return s, err
}

// ExplorerSiblings are the containers of the session's workspace that run a service of the kind given,
// the one its datacc is connected to (host) first: where a click on that kind in datacc leads. None: datacc
// shows it itself.
func (a *App) ExplorerSiblings(id, kind, host string) []string {
	if a.explorers == nil {
		return nil
	}
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	return a.explorers.Siblings(ctx, id, kind, host)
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

// DataccVersions are the versions of datacc to choose from (the Tools screen).
func (a *App) DataccVersions() (explorer.DataccVersions, error) {
	if a.explorers == nil {
		return explorer.DataccVersions{}, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(45 * time.Second)
	defer cancel()
	return a.explorers.Versions(ctx)
}

// UseDataccVersion makes a version of datacc the one opened from now on.
func (a *App) UseDataccVersion(version string) error {
	if a.explorers == nil {
		return errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(30 * time.Minute)
	defer cancel()
	err := a.explorers.UseVersion(ctx, version)
	a.recordAudit("version", explorer.DataccImage(), auditStatus(err), 0, version)
	return err
}

// ExplorerPullPlan is where a pull of the tools' image goes now (the Tools screen says it).
func (a *App) ExplorerPullPlan() (pull.Plan, error) {
	if a.explorers == nil {
		return pull.Plan{}, errors.New("service explorers are unavailable")
	}
	return a.explorers.Pulls.Plan(explorer.DataccImage()), nil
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

// LoadExplorerImageFile asks for an image archive (docker save's, compressed or not) and loads it as
// the tool's image. "" where the developer chose none.
func (a *App) LoadExplorerImageFile(image string) (string, error) {
	if a.explorers == nil {
		return "", errors.New("service explorers are unavailable")
	}
	path, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.F("The image archive of %s", image),
		Filters: archiveFilters(),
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
