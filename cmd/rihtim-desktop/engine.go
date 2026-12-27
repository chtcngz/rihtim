package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/mem"

	"github.com/chtcngz/rihtim/internal/desktop"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// The Docker screen's Settings: what Docker Desktop has in its own settings window, and stopping
// and starting it.

// One at a time: the service name of these tasks (no service can be called this).
const engineTask = "docker engine"

// Replaced in tests: they are not to touch this computer's Docker.
var engineManager = func() *desktop.Manager { return openEngine(localEngine()) }

func openEngine(c desktop.Connected) *desktop.Manager {
	memory := 0
	if v, err := mem.VirtualMemory(); err == nil {
		memory = int(v.Total >> 20)
	}
	return desktop.Open(filepath.Dir(workspaces.Path()), goruntime.NumCPU(), memory, c)
}

// localEngine is the engine this computer's connection leads to, whatever the window is switched to:
// Docker's settings and its Stop are that one's.
func localEngine() desktop.Connected {
	cl := docker.DefaultManager().Client(docker.ContextLocal)
	c := connectedTo(cl)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if info, err := cl.InfoAPI(ctx); err == nil {
		c.ID, c.OS = info.ID, info.OS
	}
	return c
}

func connectedTo(cl *docker.Client) desktop.Connected {
	return desktop.Connected{
		Host: cl.EffectiveHost(), Local: cl.IsLocal(), FromEnv: strings.TrimSpace(os.Getenv("DOCKER_HOST")) != "",
		Ask: func(ctx context.Context) (string, error) {
			info, err := cl.InfoAPI(ctx)
			return info.ID, err
		},
	}
}

// daemonPath is asked with every reading of the engine, so nothing is run or asked for it. The file of
// an engine in WSL is not one of this computer's.
func (a *App) daemonPath(info *docker.Info) string {
	if info == nil || info.OS == "" {
		return ""
	}
	c := connectedTo(docker.DefaultManager().Client(docker.ContextLocal))
	c.ID, c.OS = info.ID, info.OS
	m := openEngine(c)
	if m.Kind == "wsl" {
		return ""
	}
	return m.Paths.Daemon
}

// DockerNotes tells where two Dockers of this computer can be taken for each other.
func (a *App) DockerNotes() []desktop.Note {
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	c := localEngine()
	id := ""
	if c.ID != "" && !c.FromEnv { // with DOCKER_HOST both go there
		if out, err := run.Output(run.WithDocker(ctx, nil), "", "docker", "info", "--format", "{{.ID}}"); err == nil {
			id = strings.TrimSpace(out)
		}
	}
	return openEngine(c).Notes(c, id)
}

func (a *App) DockerSettings() (desktop.Settings, error) {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	s, err := engineManager().Read(ctx, desktop.Distros(ctx))
	if s.DistroError != "" {
		s.DistroError = i18n.Error(s.DistroError)
	}
	return s, err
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
	// The docker commands of the task go to the engine it stops and starts, not to the one the window
	// is switched to.
	env := docker.DefaultManager().Client(docker.ContextLocal).CLIEnv()
	return a.startTask(title, engineTask, true, func(ctx context.Context, out *eventWriter) error {
		defer a.watcher.poke()
		return op(run.WithDocker(ctx, env), m, out)
	})
}
