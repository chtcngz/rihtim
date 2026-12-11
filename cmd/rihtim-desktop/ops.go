package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/guardrails"
)

// Contexts, live collector snapshots, guardrails, and volume backup operations bound to the frontend.

// DockerContexts returns all saved Docker environments (local, SSH, TLS, socket).
func (a *App) DockerContexts() []docker.DockerContext {
	return a.contexts.List()
}

// ActiveDockerContext returns the currently selected Docker environment.
func (a *App) ActiveDockerContext() docker.DockerContext {
	return a.contexts.Active()
}

// SaveDockerContext creates or updates a Docker environment profile.
func (a *App) SaveDockerContext(c docker.DockerContext) (docker.DockerContext, error) {
	return a.contexts.Upsert(c)
}

// DeleteDockerContext removes a user-defined Docker environment profile.
func (a *App) DeleteDockerContext(id string) error {
	return a.contexts.Delete(id)
}

// SwitchDockerContext switches the active Docker environment.
func (a *App) SwitchDockerContext(id string) (docker.DockerContext, error) {
	return a.contexts.Switch(id)
}

// TestDockerContext tests connectivity and latency to a Docker environment without saving it.
func (a *App) TestDockerContext(c docker.DockerContext) docker.ContextTestResult {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	cl := docker.NewClient(c)
	defer cl.Close()
	return cl.Ping(ctx)
}

// DockerSnapshot returns the latest cached collector snapshot (or triggers an initial read if empty).
func (a *App) DockerSnapshot() docker.Snapshot {
	snap := a.collector.Latest()
	if snap.Timestamp.IsZero() {
		a.collector.TriggerNow()
		snap = a.collector.Latest()
	}
	return snap
}

// RefreshDockerSnapshot invalidates disk caches and asks the collector for an immediate refresh.
func (a *App) RefreshDockerSnapshot() {
	a.collector.InvalidateDiskCache()
}

// --- Guardrails ----------------------------------------------------------------------------------

// GuardrailsConfig returns the current production guardrails settings.
func (a *App) GuardrailsConfig() guardrails.Config {
	return a.guardrails.Config()
}

// SaveGuardrailsConfig updates and persists production guardrails settings.
func (a *App) SaveGuardrailsConfig(cfg guardrails.Config) (guardrails.Config, error) {
	saved, err := a.guardrails.SaveConfig(cfg)
	if err == nil {
		a.collector.TriggerNow()
	}
	return saved, err
}

// TestCrashWebhook sends a test alert to the configured webhook URL.
func (a *App) TestCrashWebhook(cfg guardrails.CrashAlertConfig) error {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	return a.guardrails.TestWebhook(ctx, cfg)
}

// RunAutoPruneNow evaluates or forces an auto-prune pass immediately.
func (a *App) RunAutoPruneNow(force bool) (guardrails.AutoPruneResult, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	defer cancel()
	return a.guardrails.RunAutoPrune(ctx, force)
}

// LogRotationStatus evaluates daemon and container log-rotation configuration.
func (a *App) LogRotationStatus() docker.LogRotationStatus {
	snap := a.collector.Latest()
	if snap.LogRotation != nil {
		return *snap.LogRotation
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	cl := a.contexts.ActiveClient()
	var info *docker.Info
	if cl != nil {
		if i, err := cl.InfoAPI(ctx); err == nil {
			info = &i
		}
	}
	return a.guardrails.CheckLogRotation(ctx, cl, nil, info)
}

// --- Volume Backups ------------------------------------------------------------------------------

// BackupJobs lists configured scheduled volume backup jobs.
func (a *App) BackupJobs() []backup.BackupJob {
	return a.backups.List()
}

// SaveBackupJob creates or updates a scheduled backup job.
func (a *App) SaveBackupJob(job backup.BackupJob) (backup.BackupJob, error) {
	return a.backups.Save(job)
}

// DeleteBackupJob deletes a scheduled backup job.
func (a *App) DeleteBackupJob(id string) error {
	return a.backups.Delete(id)
}

// RunBackupJobNow executes a saved backup job immediately.
func (a *App) RunBackupJobNow(id string) ([]backup.BackupArtifact, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	defer cancel()
	return a.backups.RunJob(ctx, id)
}

// BackupVolumeNow opens a folder picker (when dir is empty) and writes an immediate tar.gz archive of volume.
func (a *App) BackupVolumeNow(volume, dir string) (backup.BackupArtifact, error) {
	if dir == "" {
		chosen, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
			Title:                "Select folder for " + volume + " backup",
			DefaultDirectory:     backup.DefaultBackupDir(),
			CanCreateDirectories: true,
		})
		if err != nil {
			return backup.BackupArtifact{}, err
		}
		if chosen == "" {
			return backup.BackupArtifact{}, nil
		}
		dir = chosen
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	defer cancel()
	return a.backups.BackupVolumeNow(ctx, volume, dir)
}
