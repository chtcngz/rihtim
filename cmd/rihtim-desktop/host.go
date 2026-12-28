package main

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/host"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// HostSnapshot is this computer's CPU, memory, disks, network and (with processes) the processes
// using the most memory.
func (a *App) HostSnapshot(processes bool) (host.Snapshot, error) {
	ctx, cancel := context.WithTimeout(run.Look(a.ctx), 15*time.Second)
	defer cancel()
	s, err := host.Take(ctx, processes)
	host.MarkDockerData(s.Disks, dockerDataRoot(ctx))
	return s, err
}

// DiskHealth is what the disk warning on every screen reads: the computer's drives, Docker
// Desktop's disk images on them, and what Docker could free.
type DiskHealth struct {
	Disks       []host.Disk        `json:"disks"`
	Docker      []host.DockerImage `json:"docker"`
	DockerUsage []docker.Usage     `json:"dockerUsage"`
	DockerError string             `json:"dockerError"`
}

func (a *App) DiskHealth() DiskHealth {
	ctx, cancel := context.WithTimeout(run.Look(a.ctx), time.Minute)
	defer cancel()
	h := DiskHealth{Disks: host.Disks(ctx)}
	h.Docker = host.DockerImages(h.Disks)
	host.MarkDockerData(h.Disks, dockerDataRoot(ctx))
	usage, err := docker.DiskUsage(ctx)
	if err != nil && !run.Asleep(err) {
		h.DockerError = i18n.Error(err.Error())
	}
	h.DockerUsage = usage
	return h
}

var dataRoot struct {
	sync.Mutex
	root string
	at   time.Time
}

// dockerDataRoot is the engine's data root when it is a directory of this computer: a Linux engine
// on its socket here (rootless too), not Docker Desktop's VM. Asked again every few minutes.
func dockerDataRoot(ctx context.Context) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	dataRoot.Lock()
	defer dataRoot.Unlock()
	if !dataRoot.at.IsZero() && time.Since(dataRoot.at) < 5*time.Minute {
		return dataRoot.root
	}
	dataRoot.at = time.Now()
	dataRoot.root = ""
	if docker.Socket(ctx) == "" {
		return ""
	}
	if info, err := docker.GetInfo(ctx); err == nil && info.OS != "Docker Desktop" {
		dataRoot.root = info.RootDir
	}
	return dataRoot.root
}
