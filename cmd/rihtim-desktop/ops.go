package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/audit"
	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/guardrails"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// Contexts, live collector snapshots, guardrails, volume backups, audit log, and quick links.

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
	saved, err := a.contexts.Upsert(c)
	if err != nil {
		a.recordAudit("context_save", c.Name, "error", 0, err.Error())
		return saved, err
	}
	a.recordAudit("context_save", saved.Name, "ok", 0, saved.Host)
	return saved, nil
}

// DeleteDockerContext removes a user-defined Docker environment profile.
func (a *App) DeleteDockerContext(id string) error {
	name := id
	if c, ok := a.contexts.Get(id); ok {
		name = c.Name
	}
	err := a.contexts.Delete(id)
	if err != nil {
		a.recordAudit("context_delete", name, "error", 0, err.Error())
		return err
	}
	a.recordAudit("context_delete", name, "ok", 0, "")
	return nil
}

// SwitchDockerContext switches the active Docker environment.
func (a *App) SwitchDockerContext(id string) (docker.DockerContext, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return docker.DockerContext{}, busy
	}
	defer done()
	c, err := a.contexts.Switch(id)
	if err != nil {
		a.recordAudit("context_switch", id, "error", 0, err.Error())
		return c, err
	}
	a.recordAudit("context_switch", c.Name, "ok", 0, c.Host)
	return c, nil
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
		a.recordAudit("settings_apply", "guardrails", "ok", 0, fmt.Sprintf("autoPrune=%v crashAlert=%v", saved.AutoPrune.Enabled, saved.CrashAlert.Enabled))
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
	done, busy := a.beginChange()
	if busy != nil {
		return guardrails.AutoPruneResult{}, busy
	}
	defer done()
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
	done, busy := a.beginChange()
	if busy != nil {
		return nil, busy
	}
	defer done()
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	defer cancel()
	return a.backups.RunJob(ctx, id)
}

// dialogFolder is where a dialog for dir opens: dir, or the nearest folder above it that is there. Windows
// opens no dialog at all for a folder that does not exist.
func dialogFolder(dir string) string {
	for dir != "" {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir || up == "." {
			return ""
		}
		dir = up
	}
	return ""
}

// BackupVolumeNow opens a folder picker (when dir is empty) and writes an immediate tar.gz archive of volume.
// With stopContainers, the containers using it are stopped for the copy and started again after.
func (a *App) BackupVolumeNow(volume, dir string, stopContainers bool) (backup.BackupArtifact, error) {
	if dir == "" {
		_ = os.MkdirAll(backup.DefaultBackupDir(), 0o755)
		chosen, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
			Title:                i18n.F("Select folder for %s backup", volume),
			DefaultDirectory:     dialogFolder(backup.DefaultBackupDir()),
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
	done, busy := a.beginChange()
	if busy != nil {
		return backup.BackupArtifact{}, busy
	}
	defer done()
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	defer cancel()
	return a.backups.BackupVolumeNow(ctx, volume, dir, stopContainers)
}

// BackupArchives lists the local backups of volume, newest first, from the default backup folder and
// the folders of the schedules that back it up.
func (a *App) BackupArchives(volume string) []backup.BackupArtifact {
	return a.backups.Archives(volume, "")
}

// ChooseBackupArchive asks for a .tar.gz backup file to restore into volume ("" when cancelled).
func (a *App) ChooseBackupArchive(volume string) (string, error) {
	return openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            i18n.F("Backup to restore into %s", volume),
		DefaultDirectory: dialogFolder(backup.DefaultBackupDir()),
		Filters:          []runtime.FileFilter{{DisplayName: i18n.T("Volume backups (*.tar.gz)"), Pattern: "*.tar.gz;*.tgz"}},
	})
}

// RestoreVolume replaces the data of volume with the backup at source. The containers using the
// volume are stopped for it and started again after. With safetyBackup, the data the volume holds now
// is first saved to the "before-restore" folder of the default backup folder.
func (a *App) RestoreVolume(volume, source string, safetyBackup bool) (backup.RestoreResult, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return backup.RestoreResult{}, busy
	}
	defer done()
	opts := backup.RestoreOptions{}
	if safetyBackup {
		opts.SafetyBackupDir = backup.SafetyBackupDir()
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Minute)
	defer cancel()
	return a.backups.RestoreVolume(ctx, volume, source, opts)
}

// --- Audit Log -----------------------------------------------------------------------------------

// AuditLog returns recent persistent action entries filtered by action category and search text.
func (a *App) AuditLog(limit int, action, search string) []audit.Entry {
	if a.audit == nil {
		return []audit.Entry{}
	}
	return a.audit.List(limit, audit.Filter{Action: action, Search: search})
}

// ClearAuditLog removes all persisted audit log entries.
func (a *App) ClearAuditLog() error {
	if a.audit == nil {
		return nil
	}
	return a.audit.Clear()
}

// --- Quick Links / Routes ------------------------------------------------------------------------

// QuickLink is a clickable HTTP(S) route or exposed container port shown on the Docker Overview.
type QuickLink struct {
	Label   string `json:"label"`
	URL     string `json:"url"`
	Kind    string `json:"kind"` // route | dashboard | domain | port
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// Running: something answers it now. A stopped container's routes and ports are listed too,
	// dimmed, so the Overview shows where a project's pages are while it is down.
	Running bool `json:"running"`
}

var (
	traefikHostRe   = regexp.MustCompile("Host\\(`([^`]+)`\\)")
	traefikPrefixRe = regexp.MustCompile("PathPrefix\\(`([^`]+)`\\)")
)

// DockerQuickLinks aggregates active Traefik routes and published container ports into clickable URLs.
func (a *App) DockerQuickLinks() []QuickLink {
	hostAddr := "localhost"
	cl := a.contexts.ActiveClient()
	if cl != nil {
		hostAddr = cl.HostAddress()
	}

	links := []QuickLink{}
	seen := map[string]bool{}
	add := func(l QuickLink) {
		if l.URL == "" || seen[l.URL] {
			return
		}
		seen[l.URL] = true
		links = append(links, l)
	}

	// 1. Open workspace Traefik routes and dashboard.
	if s, err := a.current(); err == nil {
		hostAddr := hostAddr
		if cl != nil && cl.OverSSH() {
			hostAddr = "localhost" // its ports are brought here
		}
		wsProject := ""
		if c, _, err := s.Load(); err == nil {
			wsProject = c.Project
			if c.Gateway.DashboardPort > 0 {
				add(QuickLink{
					Label:   "Traefik Dashboard",
					URL:     fmt.Sprintf("http://%s:%d/dashboard/", hostAddr, c.Gateway.DashboardPort),
					Kind:    "dashboard",
					Project: c.Project,
					Service: "traefik",
					Detail:  fmt.Sprintf(":%d", c.Gateway.DashboardPort),
					Running: true,
				})
			}
		}
		ctx, cancel := context.WithTimeout(run.Look(a.ctx), 4*time.Second)
		ti, err := s.Traefik(ctx)
		cancel()
		if err == nil {
			for _, r := range ti.Routes {
				u := r.URL
				if hostAddr != "localhost" {
					u = strings.Replace(u, "://localhost", "://"+hostAddr, 1)
				}
				add(QuickLink{
					Label:   r.Service,
					URL:     u,
					Kind:    "route",
					Project: wsProject,
					Service: r.Service,
					Detail:  r.Route,
					Running: true,
				})
			}
		}
	}

	// 2. Running containers: Traefik router labels + published TCP ports.
	snap := a.collector.Latest()
	containers := snap.Containers
	if len(containers) == 0 {
		ctx, cancel := context.WithTimeout(run.Look(a.ctx), 5*time.Second)
		if cs, err := docker.Containers(ctx); err == nil {
			containers = cs
		}
		cancel()
	}

	// The running containers first: a URL a stopped one shares with a running one is the running one's.
	ordered := make([]docker.Container, 0, len(containers))
	for _, c := range containers {
		if strings.EqualFold(c.State, "running") {
			ordered = append(ordered, c)
		}
	}
	for _, c := range containers {
		if !strings.EqualFold(c.State, "running") {
			ordered = append(ordered, c)
		}
	}
	for _, c := range ordered {
		running := strings.EqualFold(c.State, "running")
		ports := c.Ports
		if !running && a.collector != nil {
			ports = a.collector.PublishedPorts(c.ID)
		}
		svcName := c.Service
		if svcName == "" {
			svcName = c.Name
		}

		// Inspect traefik.http.routers.*.rule labels if present.
		for k, v := range c.Labels {
			if !strings.HasPrefix(k, "traefik.http.routers.") || !strings.HasSuffix(k, ".rule") {
				continue
			}
			routerName := strings.TrimSuffix(strings.TrimPrefix(k, "traefik.http.routers."), ".rule")
			hm := traefikHostRe.FindStringSubmatch(v)
			if to := c.Labels["traefik.http.routers."+routerName+".service"]; strings.HasPrefix(to, config.GatewayService("")) && strings.HasSuffix(to, "@file") {
				// On the switch's container for another service, which has its link above.
				continue
			}
			pm := traefikPrefixRe.FindStringSubmatch(v)
			if hm != nil {
				scheme := "http"
				if tlsVal := c.Labels["traefik.http.routers."+routerName+".tls"]; tlsVal == "true" {
					scheme = "https"
				}
				p := "/"
				if pm != nil {
					p = pm[1]
				}
				add(QuickLink{
					Label:   svcName,
					URL:     fmt.Sprintf("%s://%s%s", scheme, hm[1], p),
					Kind:    "route",
					Project: c.Project,
					Service: svcName,
					Detail:  v,
					Running: running,
				})
			}
		}

		for _, p := range ports {
			if p.Public <= 0 || (p.Protocol != "" && p.Protocol != "tcp") {
				continue
			}
			scheme := "http"
			if p.Public == 443 || p.Public == 8443 || p.Private == 443 {
				scheme = "https"
			}
			targetHost := hostAddr
			if p.Host == "127.0.0.1" && hostAddr == "localhost" || cl != nil && cl.Forwards(p.Public) {
				targetHost = "localhost"
			}
			add(QuickLink{
				Label:   svcName,
				URL:     fmt.Sprintf("%s://%s:%d", scheme, targetHost, p.Public),
				Kind:    "port",
				Project: c.Project,
				Service: svcName,
				Detail:  fmt.Sprintf("%d→%d/tcp", p.Public, p.Private),
				Running: running,
			})
		}
	}

	// 3. Local domains: a container's first name (the one its row shows).
	if di := a.DomainsState(); di.Listening {
		shown := map[string]bool{}
		for _, d := range a.collector.Latest().Domains {
			if shown[d.ID] {
				continue
			}
			shown[d.ID] = true
			label := d.Service
			if label == "" {
				label = d.Name
			}
			add(QuickLink{
				Label:   label,
				URL:     docker.DomainURL(d.Host, di.Port),
				Kind:    "domain",
				Project: d.Project,
				Service: d.Service,
				Detail:  d.Host,
				Running: true,
			})
		}
	}

	rank := map[string]int{"dashboard": 0, "route": 1, "domain": 2, "port": 3}
	sort.SliceStable(links, func(i, j int) bool {
		if rank[links[i].Kind] != rank[links[j].Kind] {
			return rank[links[i].Kind] < rank[links[j].Kind]
		}
		return links[i].Label < links[j].Label
	})
	return links
}
