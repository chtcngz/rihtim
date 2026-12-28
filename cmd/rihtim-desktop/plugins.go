package main

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/run"
)

// Extensions: the catalog's services every workspace can use (AKHQ, RedisInsight…), run in the
// common project. An extension follows the open workspace: when another one opens, starts or stops,
// it is connected to that workspace's Kafka or Redis and restarted (plugins.Manager.Sync), as a task in Activity.

// extWorkspace is the open workspace as the extensions see it (nil: none, or it does not load).
func (a *App) extWorkspace() *plugins.Workspace {
	s, err := a.current()
	if err != nil {
		return nil
	}
	c, _, err := s.Load()
	if err != nil {
		return nil
	}
	return plugins.WorkspaceOf(s.Root, c)
}

func extTitle(id, what string) string {
	for _, p := range plugins.Catalog() {
		if p.ID == id {
			return p.Name + ": " + what
		}
	}
	return id + ": " + what
}

// Extensions lists the catalog with each extension's state and connections.
func (a *App) Extensions() []plugins.Status {
	list := a.plugins.List(a.ctx, a.extWorkspace())
	for i := range list {
		list[i].Description = i18n.T(list[i].Description)
	}
	return list
}

// ExtensionHealth asks the running extension whether it reaches each of its connections, as it
// answers itself: AKHQ its Kafka ("connected · 3 topics"), RedisInsight its Redis ("· 7 keys").
func (a *App) ExtensionHealth(id string) []plugins.Health {
	return a.plugins.Health(a.ctx, id, a.extWorkspace())
}

func (a *App) extTask(id, what string, op func(ctx context.Context, ws *plugins.Workspace, out *eventWriter) error) (string, error) {
	// Something changed: a follow that failed may be tried again.
	extFollow.Lock()
	extFollow.failed = ""
	extFollow.Unlock()
	return a.startTask(extTitle(id, what), "ext:"+id, false, func(ctx context.Context, out *eventWriter) error {
		return op(ctx, a.extWorkspace(), out)
	})
}

func (a *App) InstallExtension(id string) (string, error) {
	return a.extTask(id, "install", func(ctx context.Context, ws *plugins.Workspace, out *eventWriter) error {
		return a.plugins.Install(ctx, id, ws, out)
	})
}

func (a *App) UninstallExtension(id string) (string, error) {
	return a.extTask(id, "uninstall", func(ctx context.Context, _ *plugins.Workspace, out *eventWriter) error {
		return a.plugins.Uninstall(ctx, id, out)
	})
}

// SetExtensionRunning starts the extension, or stops it and keeps it stopped.
func (a *App) SetExtensionRunning(id string, on bool) (string, error) {
	what := "start"
	if !on {
		what = "stop"
	}
	return a.extTask(id, what, func(ctx context.Context, ws *plugins.Workspace, out *eventWriter) error {
		return a.plugins.SetStopped(ctx, id, !on, ws, out)
	})
}

// SetExtensionWorkspaceKafka gives the open workspace's Kafka (or Redis, for RedisInsight) by hand
// (nil, or no address: the one found is used again), then connects to it.
func (a *App) SetExtensionWorkspaceKafka(id string, c *plugins.Connection) (string, error) {
	ws := a.extWorkspace()
	if ws == nil {
		return "", fmt.Errorf("no workspace is open")
	}
	if err := a.plugins.SetWorkspaceConnection(id, ws.Root, c); err != nil {
		return "", err
	}
	return a.extTask(id, "connect to "+ws.Project, func(ctx context.Context, ws *plugins.Workspace, out *eventWriter) error {
		return a.plugins.Sync(ctx, ws, out)
	})
}

// SetExtensionManual replaces the connections added by hand (brokers, Redis servers), then connects
// to them.
func (a *App) SetExtensionManual(id string, conns []plugins.Connection) (string, error) {
	if err := a.plugins.SetManual(id, conns); err != nil {
		return "", err
	}
	return a.extTask(id, "update the connections added by hand", func(ctx context.Context, ws *plugins.Workspace, out *eventWriter) error {
		return a.plugins.Sync(ctx, ws, out)
	})
}

// SetExtensionPort moves the extension to another port on this machine. A port held is refused
// before anything changes; one the container still cannot have is given back, as the card says.
func (a *App) SetExtensionPort(id string, port int) (string, error) {
	if err := a.plugins.CheckPort(a.ctx, id, port); err != nil {
		return "", err
	}
	return a.extTask(id, fmt.Sprintf("move to port %d", port), func(ctx context.Context, ws *plugins.Workspace, out *eventWriter) error {
		return a.plugins.SetPort(ctx, id, port, ws, out)
	})
}

// CheckExtensionPort tells, while the port is typed, whether the extension can have it, and a
// free port near it when not.
func (a *App) CheckExtensionPort(id string, port int) plugins.PortCheck {
	return a.plugins.ProbePort(a.ctx, id, port)
}

// extFollow keeps one follow at a time, and what the last failed one tried: it is not tried again
// on its own until something changes.
var extFollow struct {
	sync.Mutex
	running bool
	failed  string
}

// followExtensions connects the extensions to the open workspace when they are not: after another
// workspace is opened, and after each task (the stack started, stopped…).
func (a *App) followExtensions() {
	// In Docker's own view they stay with the workspace that was left: it keeps running.
	if a.plugins == nil || a.ctx == nil || a.dockerView() {
		return
	}
	extFollow.Lock()
	if extFollow.running {
		extFollow.Unlock()
		return
	}
	extFollow.running = true
	extFollow.Unlock()
	defer func() {
		extFollow.Lock()
		extFollow.running = false
		extFollow.Unlock()
	}()

	ws := a.extWorkspace()
	why := a.plugins.Pending(run.Look(a.ctx), ws)
	if why == "" {
		return
	}
	key := why
	if ws != nil {
		key = ws.Root + "|" + why
	}
	extFollow.Lock()
	again := extFollow.failed == key
	extFollow.Unlock()
	if again {
		return
	}
	title := "Extensions: follow the workspace"
	if ws != nil {
		title = "Extensions: connect to " + ws.Project
	}
	done := make(chan error, 1)
	_, err := a.startTask(title, "extensions", false, func(ctx context.Context, out *eventWriter) error {
		fmt.Fprintln(out, why)
		err := a.plugins.Sync(ctx, ws, out)
		done <- err
		return err
	})
	if err != nil {
		return
	}
	err = <-done
	extFollow.Lock()
	if err != nil {
		extFollow.failed = key
	} else {
		extFollow.failed = ""
	}
	extFollow.Unlock()
}

// isExtensionTask: a task of the extensions, after which they are not followed again.
func isExtensionTask(service string) bool {
	return service == "extensions" || strings.HasPrefix(service, "ext:")
}
