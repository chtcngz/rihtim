package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// --- a service's files and its part of rihtim.yaml ---------------------------------------------------

// ServiceFiles are the env files and bind-mounted files of a service (or of the gateway).
func (a *App) ServiceFiles(name string) (stack.ServiceFiles, error) {
	s, err := a.current()
	if err != nil {
		return stack.ServiceFiles{}, err
	}
	return s.Files(name)
}

func (a *App) ReadFile(path string) (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	return s.ReadFile(path)
}

// SaveFile saves a service's text file in place: a running container sees it at once; what reads
// it only at startup takes it on a restart.
func (a *App) SaveFile(path, content, root string) error {
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
	s, err := a.forSave(root)
	if err != nil {
		return err
	}
	if err := s.WriteFile(path, content); err != nil {
		return err
	}
	a.watcher.poke()
	return nil
}

// CheckText tells whether a text is valid for its file (name: yml, yaml, json, .env...; env: an
// env file whatever its name), without saving it: the editor checks as it is typed in.
func (a *App) CheckText(name, content string, env bool) error {
	return stack.CheckText(name, content, env)
}

// ReplaceFile asks for a file and copies it over a service's file (a new export.zip); false when
// the developer picked none.
func (a *App) ReplaceFile(path string) (bool, error) {
	s, err := a.current()
	if err != nil {
		return false, err
	}
	from, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{Title: i18n.T("The file to put in its place")})
	if err != nil || from == "" {
		return false, err
	}
	done, busy := a.beginChange()
	if busy != nil {
		return false, busy
	}
	defer done()
	if err := s.ReplaceFile(path, from); err != nil {
		return false, err
	}
	a.watcher.poke()
	return true, nil
}

// ServiceYAML is where the service is written: its compose file's entry, its rihtim.yaml entry.
func (a *App) ServiceYAML(name string) (stack.ServiceYAML, error) {
	s, err := a.current()
	if err != nil {
		return stack.ServiceYAML{}, err
	}
	return s.Entries(name)
}

// ServiceCompose is what docker compose gets for the service; it runs it, which takes a while.
func (a *App) ServiceCompose(name string) (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	y, err := s.YAML(name)
	return y.Compose, err
}

// CheckServiceYAML tells whether the workspace loads with the entry given (id: compose or rihtim),
// without saving it.
func (a *App) CheckServiceYAML(name, id, text string) error {
	s, err := a.current()
	if err != nil {
		return err
	}
	return s.SaveYAML(name, id, text, true)
}

// CheckServiceYAMLText tells whether a service's entry reads as YAML, its file's anchors in reach:
// the editor checks as it is typed in.
func (a *App) CheckServiceYAMLText(name, id, text string) error {
	s, err := a.current()
	if err != nil {
		return err
	}
	return s.CheckYAMLText(name, id, text)
}

// SaveServiceYAML puts the entry back into its file; the rest of the file stays as it is.
func (a *App) SaveServiceYAML(name, id, text, root string) error {
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
	s, err := a.forSave(root)
	if err != nil {
		return err
	}
	if err := s.SaveYAML(name, id, text, false); err != nil {
		return err
	}
	a.watcher.poke()
	return nil
}

// --- Traefik ---------------------------------------------------------------------------------------

// Trace follows a request through its route and middlewares: the path the service gets.
func (a *App) Trace(url string) (stack.Trace, error) {
	s, err := a.current()
	if err != nil {
		return stack.Trace{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()
	info, err := s.Traefik(ctx)
	if err != nil {
		return stack.Trace{}, err
	}
	return s.Trace(info, url)
}

// Traefik is what the running Traefik has: routers, entry points (with a dashboard port).
func (a *App) Traefik() (stack.TraefikInfo, error) {
	s, err := a.current()
	if err != nil {
		return stack.TraefikInfo{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()
	return s.Traefik(ctx)
}

// RecreateGateway applies the gateway's static configuration, ports and mounts: a new container.
func (a *App) RecreateGateway() (string, error) {
	name := "gateway"
	if s, err := a.current(); err == nil {
		if c, _, err := s.Load(); err == nil {
			name = c.GatewayName()
		}
	}
	return a.start("Apply the gateway's configuration", name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.RecreateGateway(ctx, out)
	})
}

// CreateFile makes an empty file for a service: in a mounted folder, mounted anew, or an env file.
func (a *App) CreateFile(name string, nf stack.NewFile) (string, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return "", busy
	}
	defer done()
	s, err := a.current()
	if err != nil {
		return "", err
	}
	path, err := s.CreateFile(name, nf)
	if err == nil {
		a.watcher.poke()
	}
	return path, err
}

// --- the workspaces folder -------------------------------------------------------------------------

type WorkspacesHome struct {
	Dir       string `json:"dir"`
	Default   string `json:"default"`
	IsDefault bool   `json:"isDefault"`
	// Under OneDrive, Dropbox...: the sync can lock or offload files a container mounts.
	Synced bool `json:"synced"`
}

// WorkspacesHome is the folder new workspaces are made in.
func (a *App) WorkspacesHome() WorkspacesHome {
	dir := workspaces.Home()
	return WorkspacesHome{Dir: dir, Default: workspaces.DefaultHome(), IsDefault: dir == workspaces.DefaultHome(), Synced: workspaces.Synced(dir)}
}

// ChooseWorkspacesHome asks for the folder new workspaces are made in; reset: back to the default.
func (a *App) ChooseWorkspacesHome(reset bool) (WorkspacesHome, error) {
	if reset {
		return a.WorkspacesHome(), workspaces.SetHome("")
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:                i18n.T("The folder new workspaces are made in"),
		DefaultDirectory:     dialogFolder(workspaces.Home()),
		CanCreateDirectories: true,
	})
	if err != nil || dir == "" {
		return a.WorkspacesHome(), err
	}
	if err := workspaces.SetHome(dir); err != nil {
		return a.WorkspacesHome(), err
	}
	return a.WorkspacesHome(), nil
}
