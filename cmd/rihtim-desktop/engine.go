package main

import (
	"context"
	"errors"
	"path/filepath"
	goruntime "runtime"
	"time"

	"github.com/shirou/gopsutil/v4/mem"

	"github.com/chtcngz/rihtim/internal/desktop"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// The Docker screen's Settings: what Docker Desktop has in its own settings window, and stopping
// and starting it.

// One at a time: the service name of these tasks (no service can be called this).
const engineTask = "docker engine"

// Replaced in tests: they are not to touch this computer's Docker.
var engineManager = func() *desktop.Manager {
	memory := 0
	if v, err := mem.VirtualMemory(); err == nil {
		memory = int(v.Total >> 20)
	}
	return desktop.Open(filepath.Dir(workspaces.Path()), goruntime.NumCPU(), memory)
}

func (a *App) DockerSettings() (desktop.Settings, error) {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return engineManager().Read(desktop.Distros(ctx))
}

// CheckDockerSettings tells what is wrong with a change before anything is stopped for it.
func (a *App) CheckDockerSettings(c desktop.Change) error {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return engineManager().Check(c, desktop.Distros(ctx))
}

// ApplyDockerSettings changes the settings as a task: Docker stops for it and starts again.
func (a *App) ApplyDockerSettings(c desktop.Change) (string, error) {
	return a.engine("Change Docker's settings", func(ctx context.Context, m *desktop.Manager, out *eventWriter) error {
		return m.Apply(ctx, c, desktop.Distros(ctx), out)
	})
}

// DockerEngine starts, stops or restarts Docker; a restart can start the containers running now again.
func (a *App) DockerEngine(action string, startAgain bool) (string, error) {
	switch action {
	case "start":
		return a.engine("Start Docker", func(ctx context.Context, m *desktop.Manager, out *eventWriter) error { return m.Start(ctx, out) })
	case "stop":
		return a.engine("Stop Docker", func(ctx context.Context, m *desktop.Manager, out *eventWriter) error { return m.Stop(ctx, out) })
	case "restart":
		return a.engine("Restart Docker", func(ctx context.Context, m *desktop.Manager, out *eventWriter) error {
			return m.Restart(ctx, startAgain, out)
		})
	}
	return "", errors.New("start, stop or restart")
}

func (a *App) engine(title string, op func(ctx context.Context, m *desktop.Manager, out *eventWriter) error) (string, error) {
	m := engineManager()
	if m.Kind == "none" {
		return "", errors.New("neither Docker Desktop nor Docker Engine was found on this computer")
	}
	return a.startTask(title, engineTask, true, func(ctx context.Context, out *eventWriter) error {
		defer a.watcher.poke()
		return op(ctx, m, out)
	})
}
