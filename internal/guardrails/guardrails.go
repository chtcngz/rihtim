package guardrails

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

const recommendedDaemonSnippet = `{
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "10m",
    "max-file": "3"
  }
}`

// AutoPruneConfig configures periodic automatic cleanup of dangling images and build cache.
type AutoPruneConfig struct {
	Enabled             bool      `json:"enabled"`
	ThresholdGB         float64   `json:"thresholdGb"`
	IntervalMinutes     int       `json:"intervalMinutes"`
	PruneDanglingImages bool      `json:"pruneDanglingImages"`
	PruneBuildCache     bool      `json:"pruneBuildCache"`
	DryRun              bool      `json:"dryRun"`
	LastRun             time.Time `json:"lastRun,omitempty"`
	LastFreedBytes      int64     `json:"lastFreedBytes,omitempty"`
	LastError           string    `json:"lastError,omitempty"`
}

// CrashAlertConfig configures Docker /events crash monitoring and webhook delivery.
type CrashAlertConfig struct {
	Enabled         bool              `json:"enabled"`
	WebhookURL      string            `json:"webhookUrl"`
	Format          string            `json:"format"` // generic | slack | discord
	Headers         map[string]string `json:"headers,omitempty"`
	Groups          []string          `json:"groups"`
	Services        []string          `json:"services"`
	NotifyAll       bool              `json:"notifyAll"`
	CooldownSeconds int               `json:"cooldownSeconds"`
	LastSent        time.Time         `json:"lastSent,omitempty"`
	LastError       string            `json:"lastError,omitempty"`
}

// Config is the persisted production guardrails configuration.
type Config struct {
	LogRotationCheck   bool             `json:"logRotationCheck"`
	RecommendedMaxSize string           `json:"recommendedMaxSize"`
	RecommendedMaxFile string           `json:"recommendedMaxFile"`
	AutoPrune          AutoPruneConfig  `json:"autoPrune"`
	CrashAlert         CrashAlertConfig `json:"crashAlert"`
}

// AutoPruneResult reports the outcome of a single auto-prune evaluation or run.
type AutoPruneResult struct {
	Triggered   bool    `json:"triggered"`
	DryRun      bool    `json:"dryRun"`
	CandidateGB float64 `json:"candidateGb"`
	ThresholdGB float64 `json:"thresholdGb"`
	FreedBytes  int64   `json:"freedBytes"`
	Detail      string  `json:"detail"`
}

// CrashEvent describes an unexpected container stop, OOM kill, or unhealthy transition.
type CrashEvent struct {
	Timestamp     time.Time `json:"timestamp"`
	ContextID     string    `json:"contextId"`
	ContextName   string    `json:"contextName"`
	Environment   string    `json:"environment"`
	ContainerID   string    `json:"containerId"`
	ContainerName string    `json:"containerName"`
	Project       string    `json:"project,omitempty"`
	Service       string    `json:"service,omitempty"`
	Group         string    `json:"group,omitempty"`
	Action        string    `json:"action"` // die | oom | unhealthy
	ExitCode      string    `json:"exitCode,omitempty"`
	Reason        string    `json:"reason"`
}

// Hooks connects guardrails to workspace group lookups, user-action suppression, audit logging, and notifications.
type Hooks struct {
	ResolveGroup func(service string) string
	// Daemon gives the daemon.json of the engine info is of (nil: it has none); known is false when it
	// is not known here what is in it.
	Daemon  func(info *docker.Info) (data []byte, known bool)
	OnAudit func(action, target, status, detail string)
	// OnNotify tells something to the developer. asked: they started it themselves (RunAutoPrune), and
	// who called it shows how it ended.
	OnNotify func(id, title, body string, asked bool)
}

// Manager runs log-rotation checks, auto-prune scheduling, and Docker /events crash webhook delivery.
type Manager struct {
	path      string
	ctxMgr    *docker.ContextManager
	collector *docker.StatsCollector

	mu          sync.RWMutex
	cfg         Config
	hooks       Hooks
	gate        func() (done func(), err error) // asked before a scheduled auto-prune (SetGate)
	userStopped map[string]time.Time
	cooldowns   map[string]time.Time
	httpClient  *http.Client

	evResetCh chan struct{}
	// alerts are the crash alerts being sent: each in its own goroutine, so that a slow webhook does
	// not hold up the event stream (and the events after it).
	alerts   sync.WaitGroup
	stopOnce sync.Once
	stopCh   chan struct{}
}

// DefaultConfigPath returns %APPDATA%\rihtim\guardrails.json (or OS user config equivalent).
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "guardrails.json")
}

// DefaultConfig returns sensible production defaults for guardrails.
func DefaultConfig() Config {
	return Config{
		LogRotationCheck:   true,
		RecommendedMaxSize: "10m",
		RecommendedMaxFile: "3",
		AutoPrune: AutoPruneConfig{
			Enabled:             false,
			ThresholdGB:         10,
			IntervalMinutes:     30,
			PruneDanglingImages: true,
			PruneBuildCache:     true,
		},
		CrashAlert: CrashAlertConfig{
			Enabled:         false,
			Format:          "generic",
			Groups:          []string{"core"},
			Services:        []string{},
			CooldownSeconds: 60,
		},
	}
}

// NewManager creates and loads a guardrails Manager backed by path.
func NewManager(path string, ctxMgr *docker.ContextManager, collector *docker.StatsCollector) *Manager {
	m := &Manager{
		path:        path,
		ctxMgr:      ctxMgr,
		collector:   collector,
		cfg:         DefaultConfig(),
		userStopped: map[string]time.Time{},
		cooldowns:   map[string]time.Time{},
		httpClient:  &http.Client{Timeout: 10 * time.Second},
		evResetCh:   make(chan struct{}, 1),
		stopCh:      make(chan struct{}),
	}
	m.load()
	return m
}

// SetHooks configures external callbacks for the manager.
func (m *Manager) SetHooks(h Hooks) {
	m.mu.Lock()
	m.hooks = h
	m.mu.Unlock()
}

// MarkUserAction suppresses crash alerts for id for a short grace period when the user intentionally stopped/restarted it.
func (m *Manager) MarkUserAction(id string) {
	if id == "" {
		return
	}
	m.mu.Lock()
	m.userStopped[id] = time.Now()
	if len(id) > 12 {
		m.userStopped[id[:12]] = time.Now()
	}
	m.mu.Unlock()
}

// UserStopped tells whether the user stopped the container from the app just now (MarkUserAction).
func (m *Manager) UserStopped(id string) bool { return m.isUserStopped(id) }

func (m *Manager) isUserStopped(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for k, ts := range m.userStopped {
		if now.Sub(ts) > 20*time.Second {
			delete(m.userStopped, k)
		}
	}
	if ts, ok := m.userStopped[id]; ok && now.Sub(ts) <= 20*time.Second {
		return true
	}
	if len(id) > 12 {
		if ts, ok := m.userStopped[id[:12]]; ok && now.Sub(ts) <= 20*time.Second {
			return true
		}
	}
	return false
}

func (m *Manager) load() {
	if m.path == "" {
		return
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return
	}
	m.mu.Lock()
	m.cfg = normalizeConfig(cfg)
	m.mu.Unlock()
}

func normalizeConfig(cfg Config) Config {
	if cfg.RecommendedMaxSize == "" {
		cfg.RecommendedMaxSize = "10m"
	}
	if cfg.RecommendedMaxFile == "" {
		cfg.RecommendedMaxFile = "3"
	}
	if cfg.AutoPrune.ThresholdGB <= 0 {
		cfg.AutoPrune.ThresholdGB = 10
	}
	if cfg.AutoPrune.IntervalMinutes <= 0 {
		cfg.AutoPrune.IntervalMinutes = 30
	}
	if cfg.CrashAlert.Format == "" {
		cfg.CrashAlert.Format = "generic"
	}
	if cfg.CrashAlert.CooldownSeconds <= 0 {
		cfg.CrashAlert.CooldownSeconds = 60
	}
	if cfg.CrashAlert.Groups == nil {
		cfg.CrashAlert.Groups = []string{}
	}
	if cfg.CrashAlert.Services == nil {
		cfg.CrashAlert.Services = []string{}
	}
	return cfg
}

func (m *Manager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.cfg, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(m.path, append(data, '\n'), 0o600)
}

// Config returns a copy of the current guardrails configuration.
func (m *Manager) Config() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// SaveConfig validates and persists a new guardrails configuration.
func (m *Manager) SaveConfig(cfg Config) (Config, error) {
	cfg = normalizeConfig(cfg)
	m.mu.Lock()
	// Preserve runtime status timestamps unless explicitly reset.
	if cfg.AutoPrune.LastRun.IsZero() {
		cfg.AutoPrune.LastRun = m.cfg.AutoPrune.LastRun
		cfg.AutoPrune.LastFreedBytes = m.cfg.AutoPrune.LastFreedBytes
		cfg.AutoPrune.LastError = m.cfg.AutoPrune.LastError
	}
	if cfg.CrashAlert.LastSent.IsZero() {
		cfg.CrashAlert.LastSent = m.cfg.CrashAlert.LastSent
		cfg.CrashAlert.LastError = m.cfg.CrashAlert.LastError
	}
	m.cfg = cfg
	err := m.saveLocked()
	m.mu.Unlock()
	return cfg, err
}

// NotifyContextChanged restarts the Docker /events stream against the newly active context.
func (m *Manager) NotifyContextChanged() {
	select {
	case m.evResetCh <- struct{}{}:
	default:
	}
}

// Start launches background Auto-Prune and Docker /events listener loops.
func (m *Manager) Start(ctx context.Context) {
	go m.runAutoPruneLoop(ctx)
	go m.runEventListenerLoop(ctx)
}

// Stop stops background loops.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
}

// CheckLogRotation evaluates whether log rotation (max-size / max-file) is configured on the engine/containers.
func (m *Manager) CheckLogRotation(ctx context.Context, cl *docker.Client, inspects []docker.ContainerInspectSummary, info *docker.Info) docker.LogRotationStatus {
	st := docker.LogRotationStatus{
		Configured:         true,
		Driver:             "json-file",
		RecommendedSnippet: recommendedDaemonSnippet,
	}
	if info != nil && info.LoggingDriver != "" {
		st.Driver = info.LoggingDriver
	}

	m.mu.RLock()
	daemonFn := m.hooks.Daemon
	enabled := m.cfg.LogRotationCheck
	m.mu.RUnlock()
	if !enabled {
		return st
	}

	daemonConfigured, known := false, true
	isLocal := cl == nil || cl.Context().Type == docker.ContextLocal || cl.Context().Type == docker.ContextUnix || cl.Context().Type == docker.ContextNpipe
	if isLocal && daemonFn != nil {
		var data []byte
		if data, known = daemonFn(info); known {
			if len(data) > 0 {
				var doc map[string]any
				if json.Unmarshal(data, &doc) == nil && doc != nil {
					if drv, ok := doc["log-driver"].(string); ok && drv != "" {
						st.Driver = drv
					}
					if opts, ok := doc["log-opts"].(map[string]any); ok {
						if ms, ok := opts["max-size"].(string); ok && strings.TrimSpace(ms) != "" {
							st.MaxSize = strings.TrimSpace(ms)
						}
						if mf, ok := opts["max-file"].(string); ok && strings.TrimSpace(mf) != "" {
							st.MaxFile = strings.TrimSpace(mf)
						}
					}
					if st.MaxSize != "" || (st.Driver != "" && st.Driver != "json-file" && st.Driver != "local") {
						daemonConfigured = true
					}
				}
			}
		}
	}

	unbounded := 0
	runningInspects := 0
	for _, ins := range inspects {
		if !ins.Running {
			continue
		}
		runningInspects++
		drv := ins.LogDriver
		if drv == "" {
			drv = st.Driver
		}
		if drv != "" && drv != "json-file" {
			// Drivers like "local" (has default 20m x 5 rotation), "journald", "syslog", "none" don't grow unboundedly like json-file.
			continue
		}
		ms := strings.TrimSpace(ins.LogOpts["max-size"])
		mf := strings.TrimSpace(ins.LogOpts["max-file"])
		if ms == "" {
			unbounded++
		} else if st.MaxSize == "" {
			st.MaxSize = ms
			st.MaxFile = mf
		}
	}

	st.UnboundedContainers = unbounded
	switch {
	case daemonConfigured && unbounded == 0:
		st.Configured = true
	case runningInspects > 0 && unbounded == 0:
		st.Configured = true
	case !known && unbounded == 0: // nothing to warn of that is known
		st.Configured = true
	case daemonConfigured && unbounded > 0:
		st.Configured = false
		st.Warning = i18n.F("%d running container(s) created before log rotation lack max-size/max-file limits.", unbounded)
	case !isLocal && runningInspects == 0:
		// Remote engine with no running containers: cannot inspect daemon.json directly.
		st.Configured = st.Driver != "json-file"
		if !st.Configured {
			st.Warning = i18n.T("Remote daemon log-opts cannot be verified without running containers; ensure /etc/docker/daemon.json sets max-size & max-file.")
		}
	default:
		st.Configured = false
		if unbounded > 0 {
			st.Warning = i18n.F("No log rotation (max-size / max-file) configured; %d running container(s) can fill disk.", unbounded)
		} else {
			st.Warning = i18n.T("daemon.json has no log-opts max-size / max-file configured for json-file logs.")
		}
	}
	return st
}

// --- Auto-Prune ----------------------------------------------------------------------------------

func (m *Manager) runAutoPruneLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.autoPruneIfDue(ctx)
		}
	}
}

// SetGate installs what a scheduled auto-prune asks first: refused, it is tried again at the next
// tick; let through, it calls done at its end. Runs asked for by hand are not gated here.
func (m *Manager) SetGate(gate func() (done func(), err error)) {
	m.mu.Lock()
	m.gate = gate
	m.mu.Unlock()
}

// Gate asks what SetGate installed; without one everything goes through.
func (m *Manager) Gate() (done func(), err error) {
	m.mu.RLock()
	gate := m.gate
	m.mu.RUnlock()
	if gate == nil {
		return func() {}, nil
	}
	return gate()
}

func (m *Manager) autoPruneIfDue(ctx context.Context) {
	cfg := m.Config()
	if !cfg.AutoPrune.Enabled {
		return
	}
	interval := time.Duration(cfg.AutoPrune.IntervalMinutes) * time.Minute
	if !cfg.AutoPrune.LastRun.IsZero() && time.Since(cfg.AutoPrune.LastRun) < interval {
		return
	}
	done, err := m.Gate()
	if err != nil {
		return
	}
	defer done()
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	_, _ = m.runAutoPrune(runCtx, false, false)
}

// RunAutoPrune checks dangling images + build cache reclaimable space against the configured threshold and prunes if exceeded.
func (m *Manager) RunAutoPrune(ctx context.Context, force bool) (AutoPruneResult, error) {
	return m.runAutoPrune(ctx, force, true)
}

func (m *Manager) runAutoPrune(ctx context.Context, force, asked bool) (AutoPruneResult, error) {
	cfg := m.Config()
	res := AutoPruneResult{
		DryRun:      cfg.AutoPrune.DryRun,
		ThresholdGB: cfg.AutoPrune.ThresholdGB,
	}
	cl := m.ctxMgr.ActiveClient()
	if cl == nil {
		return res, errors.New("no active docker client")
	}

	_, obj, err := cl.DiskUsageAPI(ctx)
	if err != nil {
		m.recordAutoPruneOutcome(0, err)
		return res, err
	}

	var candidate int64
	if cfg.AutoPrune.PruneDanglingImages {
		for _, im := range obj.Images {
			if im.Dangling && im.Containers == 0 {
				candidate += im.Unique
			}
		}
	}
	if cfg.AutoPrune.PruneBuildCache {
		candidate += obj.BuildCache.Reclaimable
	}
	res.CandidateGB = float64(candidate) / 1e9

	thresholdBytes := int64(cfg.AutoPrune.ThresholdGB * 1e9)
	if !force && candidate < thresholdBytes {
		res.Detail = i18n.F("%.2f GB reclaimable (below %.1f GB threshold)", res.CandidateGB, cfg.AutoPrune.ThresholdGB)
		m.recordAutoPruneOutcome(0, nil)
		return res, nil
	}
	if candidate == 0 {
		res.Detail = i18n.T("Nothing reclaimable in dangling images or build cache")
		m.recordAutoPruneOutcome(0, nil)
		return res, nil
	}

	res.Triggered = true
	if cfg.AutoPrune.DryRun {
		res.Detail = i18n.F("Dry run: would prune %.2f GB", res.CandidateGB)
		m.recordAutoPruneOutcome(0, nil)
		return res, nil
	}

	var freed int64
	if cfg.AutoPrune.PruneDanglingImages {
		n, err := cl.PruneAPI(ctx, "images")
		if err != nil {
			m.recordAutoPruneOutcome(freed, err)
			return res, err
		}
		freed += n
	}
	if cfg.AutoPrune.PruneBuildCache {
		n, err := cl.PruneAPI(ctx, "build-cache")
		if err != nil {
			m.recordAutoPruneOutcome(freed, err)
			return res, err
		}
		freed += n
	}

	res.FreedBytes = freed
	res.Detail = i18n.F("Auto-pruned %s (candidate %.2f GB)", docker.FormatBytes(freed), res.CandidateGB)
	m.recordAutoPruneOutcome(freed, nil)

	if m.collector != nil {
		m.collector.InvalidateDiskCache()
	}
	m.mu.RLock()
	onAudit := m.hooks.OnAudit
	onNotify := m.hooks.OnNotify
	m.mu.RUnlock()
	if onAudit != nil {
		onAudit("auto_prune", cl.Context().Name, "ok", res.Detail)
	}
	if onNotify != nil && freed > 0 {
		onNotify("auto-prune-"+fmt.Sprint(time.Now().Unix()), i18n.F("Auto-prune freed %s", docker.FormatBytes(freed)), res.Detail, asked)
	}
	return res, nil
}

func (m *Manager) recordAutoPruneOutcome(freed int64, err error) {
	m.mu.Lock()
	m.cfg.AutoPrune.LastRun = time.Now()
	m.cfg.AutoPrune.LastFreedBytes = freed
	if err != nil {
		m.cfg.AutoPrune.LastError = err.Error()
	} else {
		m.cfg.AutoPrune.LastError = ""
	}
	_ = m.saveLocked()
	m.mu.Unlock()
}

// --- Docker /events Crash Listener & Webhook -----------------------------------------------------

func (m *Manager) runEventListenerLoop(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		default:
		}

		// Drain any pending reset signal before connecting.
		select {
		case <-m.evResetCh:
		default:
		}

		evCtx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-m.evResetCh:
				cancel()
			case <-evCtx.Done():
			case <-m.stopCh:
				cancel()
			}
		}()

		err := m.streamEventsOnce(run.Look(evCtx))
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			backoff = 2 * time.Second
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-m.evResetCh:
			backoff = 2 * time.Second
		case <-time.After(backoff):
			if backoff < 30*time.Second && !run.Asleep(err) { // that one may be opened any moment
				backoff *= 2
			}
		}
	}
}

func (m *Manager) streamEventsOnce(ctx context.Context) error {
	cl := m.ctxMgr.ActiveClient()
	if cl == nil {
		return errors.New("no active docker client")
	}
	rc, err := cl.EventsStream(ctx, map[string][]string{
		"type":  {"container"},
		"event": {"die", "oom", "health_status"},
	})
	if err != nil {
		return err
	}
	defer rc.Close()

	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Action string `json:"Action"`
			Status string `json:"status"`
			Actor  struct {
				ID         string            `json:"ID"`
				Attributes map[string]string `json:"Attributes"`
			} `json:"Actor"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		m.handleDockerEvent(ctx, cl.Context(), ev.Action, ev.Actor.ID, ev.Actor.Attributes)
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}

func (m *Manager) handleDockerEvent(ctx context.Context, actCtx docker.DockerContext, action, containerID string, attrs map[string]string) {
	exitCode := attrs["exitCode"]
	var kind, reason string
	switch {
	case action == "oom":
		kind = "oom"
		reason = i18n.T("Container killed by OOM (out of memory)")
	case action == "die":
		if exitCode == "0" || m.isUserStopped(containerID) {
			return
		}
		kind = "die"
		if exitCode != "" {
			reason = i18n.F("Container exited unexpectedly with code %s", exitCode)
		} else {
			reason = i18n.T("Container stopped unexpectedly")
		}
	case strings.HasPrefix(action, "health_status: unhealthy"):
		kind = "unhealthy"
		reason = i18n.T("Container healthcheck became unhealthy")
	default:
		return
	}

	name := attrs["name"]
	if name == "" {
		name = containerID
	}
	service := attrs["com.docker.compose.service"]
	project := attrs["com.docker.compose.project"]
	group := attrs["rihtim.group"]
	if group == "" {
		group = attrs["com.docker.compose.group"]
	}
	if group == "" {
		m.mu.RLock()
		resolveGroup := m.hooks.ResolveGroup
		m.mu.RUnlock()
		if resolveGroup != nil && service != "" {
			group = resolveGroup(service)
		}
	}

	cfg := m.Config().CrashAlert
	if !cfg.Enabled || cfg.WebhookURL == "" {
		return
	}
	if !matchesCrashRule(cfg, group, service, name) {
		return
	}

	coolKey := containerID + ":" + kind
	m.mu.Lock()
	if last, ok := m.cooldowns[coolKey]; ok && time.Since(last) < time.Duration(cfg.CooldownSeconds)*time.Second {
		m.mu.Unlock()
		return
	}
	m.cooldowns[coolKey] = time.Now()
	m.mu.Unlock()

	ce := CrashEvent{
		Timestamp:     time.Now(),
		ContextID:     actCtx.ID,
		ContextName:   actCtx.Name,
		Environment:   actCtx.Environment,
		ContainerID:   containerID,
		ContainerName: name,
		Project:       project,
		Service:       service,
		Group:         group,
		Action:        kind,
		ExitCode:      exitCode,
		Reason:        reason,
	}

	m.alerts.Add(1)
	go func() {
		defer m.alerts.Done()
		// Not the stream's context: a stream that ends (context switch) does not cut the alert short.
		sendCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		m.deliverCrashAlert(sendCtx, cfg, ce, name, kind, containerID, reason)
	}()
}

// deliverCrashAlert sends the webhook, notes its outcome and tells the app (audit, notification).
func (m *Manager) deliverCrashAlert(ctx context.Context, cfg CrashAlertConfig, ce CrashEvent, name, kind, containerID, reason string) {
	err := m.SendWebhook(ctx, cfg, ce)
	m.mu.Lock()
	m.cfg.CrashAlert.LastSent = time.Now()
	if err != nil {
		m.cfg.CrashAlert.LastError = err.Error()
	} else {
		m.cfg.CrashAlert.LastError = ""
	}
	_ = m.saveLocked()
	onAudit := m.hooks.OnAudit
	onNotify := m.hooks.OnNotify
	m.mu.Unlock()

	if onAudit != nil {
		status := "ok"
		detail := reason
		if err != nil {
			status = "error"
			detail = i18n.F("%s (webhook failed: %v)", reason, err)
		}
		onAudit("crash_alert", name, status, detail)
	}
	if onNotify != nil {
		onNotify("crash-"+containerID, name+" ("+crashKind(kind)+")", reason, false)
	}
}

// crashKind is what happened, as a notice's title says it.
func crashKind(kind string) string {
	switch kind {
	case "oom":
		return i18n.T("out of memory")
	case "die":
		return i18n.T("crashed")
	case "unhealthy":
		return i18n.T("unhealthy")
	}
	return kind
}

func matchesCrashRule(cfg CrashAlertConfig, group, service, name string) bool {
	if cfg.NotifyAll {
		return true
	}
	for _, g := range cfg.Groups {
		if g != "" && strings.EqualFold(strings.TrimSpace(g), strings.TrimSpace(group)) {
			return true
		}
	}
	for _, s := range cfg.Services {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if strings.EqualFold(s, service) || strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

// TestWebhook sends a synthetic crash event to verify webhook URL, headers, and formatting.
func (m *Manager) TestWebhook(ctx context.Context, cfg CrashAlertConfig) error {
	act := m.ctxMgr.Active()
	return m.SendWebhook(ctx, cfg, CrashEvent{
		Timestamp:     time.Now(),
		ContextID:     act.ID,
		ContextName:   act.Name,
		Environment:   act.Environment,
		ContainerID:   "test-00000000",
		ContainerName: "rihtim-test-alert",
		Group:         "core",
		Action:        "die",
		ExitCode:      "137",
		Reason:        i18n.T("Test crash alert from Rıhtım"),
	})
}

// SendWebhook posts a CrashEvent to cfg.WebhookURL formatted as generic JSON, Slack, or Discord.
func (m *Manager) SendWebhook(ctx context.Context, cfg CrashAlertConfig, ev CrashEvent) error {
	if strings.TrimSpace(cfg.WebhookURL) == "" {
		return errors.New("webhook URL is required")
	}
	var body []byte
	var err error
	text := fmt.Sprintf("[Rıhtım · %s] %s (%s): %s", ev.ContextName, ev.ContainerName, strings.ToUpper(ev.Action), ev.Reason)
	switch strings.ToLower(cfg.Format) {
	case "slack":
		body, err = json.Marshal(map[string]any{"text": text})
	case "discord":
		body, err = json.Marshal(map[string]any{"content": text})
	default:
		body, err = json.Marshal(ev)
	}
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %s", resp.Status)
	}
	return nil
}
