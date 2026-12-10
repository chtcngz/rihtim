package main

import (
	"context"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/host"
)

// HostSnapshot is this computer's CPU, memory, disks, network and (with processes) the processes
// using the most memory.
func (a *App) HostSnapshot(processes bool) (host.Snapshot, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	return host.Take(ctx, processes)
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
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	h := DiskHealth{Disks: host.Disks(ctx)}
	h.Docker = host.DockerImages(h.Disks)
	usage, err := docker.DiskUsage(ctx)
	if err != nil {
		h.DockerError = err.Error()
	}
	h.DockerUsage = usage
	return h
}
