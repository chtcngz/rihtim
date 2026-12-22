package main

import (
	"os"
	"path"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// A container's files, as the Docker screen's file browser shows them.

// The biggest file the browser shows: a bigger one is downloaded.
const maxShownFile = 2 << 20

func (a *App) DockerContainerFS(id string) (docker.CInfo, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.ContainerFS(ctx, id)
}

func (a *App) DockerListDir(id, dir string) (docker.CDir, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.ListDir(ctx, id, dir)
}

func (a *App) DockerReadFile(id, p string) (docker.CFile, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.ReadFile(ctx, id, p, maxShownFile)
}

func (a *App) DockerWriteFile(id, p, content string) error {
	return a.fileOp("file_save", id, p, func() error {
		ctx, cancel := a.withTimeout(time.Minute)
		defer cancel()
		return docker.WriteFile(ctx, id, p, []byte(content))
	})
}

// DockerNewFile makes an empty file (folder: a folder) in a container.
func (a *App) DockerNewFile(id, p string, folder bool) error {
	action, create := "file_new", docker.NewFile
	if folder {
		action, create = "folder_new", docker.MakeDir
	}
	return a.fileOp(action, id, p, func() error {
		ctx, cancel := a.withTimeout(time.Minute)
		defer cancel()
		return create(ctx, id, p)
	})
}

func (a *App) DockerRemovePath(id, p string) error {
	return a.fileOp("file_remove", id, p, func() error {
		ctx, cancel := a.withTimeout(5 * time.Minute)
		defer cancel()
		return docker.RemovePath(ctx, id, p)
	})
}

// DockerUpload asks for files of this computer and puts them in folder dir of a container. It
// returns their names; none when the dialog was cancelled.
func (a *App) DockerUpload(id, dir string) ([]string, error) {
	from, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: i18n.F("Files to put in %s", docker.CPath(dir))})
	if err != nil || len(from) == 0 {
		return nil, err
	}
	var names []string
	for _, f := range from {
		name := path.Base(strings.ReplaceAll(f, `\`, "/"))
		err := a.fileOp("file_upload", id, path.Join(docker.CPath(dir), name), func() error {
			ctx, cancel := a.withTimeout(30 * time.Minute)
			defer cancel()
			return docker.CopyIn(ctx, id, dir, f)
		})
		if err != nil {
			return names, err
		}
		names = append(names, name)
	}
	return names, nil
}

// DockerDownload asks where to save a file of a container, or a folder as a .tar of it, and saves
// it there. It returns where; "" when the dialog was cancelled.
func (a *App) DockerDownload(id, p string) (string, error) {
	ctx, cancel := a.withTimeout(30 * time.Minute)
	defer cancel()
	p = docker.CPath(p)
	dir, err := docker.IsDir(ctx, id, p)
	if err != nil {
		return "", err
	}
	name := path.Base(p)
	if p == "/" {
		name = "root"
	}
	if dir {
		name += ".tar"
	}
	to, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: i18n.F("Save %s", p), DefaultFilename: name})
	if err != nil || to == "" {
		return "", err
	}
	f, err := os.Create(to)
	if err != nil {
		return "", err
	}
	_, err = docker.CopyOut(ctx, id, p, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(to)
		return "", err
	}
	return to, nil
}

// fileOp does a change to a container's files, and writes it down in the audit log.
func (a *App) fileOp(action, id, p string, do func() error) error {
	done, err := a.beginChange()
	if err != nil {
		return err
	}
	defer done()
	started := time.Now()
	err = do()
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit(action, shortID(id)+":"+docker.CPath(p), status, time.Since(started), detail)
	return err
}
