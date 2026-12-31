package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/audit"
	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/browser"
	"github.com/chtcngz/rihtim/internal/bundle"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/guardrails"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/importer"
	"github.com/chtcngz/rihtim/internal/lab"
	"github.com/chtcngz/rihtim/internal/pet"
	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/pull"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/snapshot"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// App is what the frontend calls (window.go.main.App). Long operations return at once with a task
// id; their output and end arrive as events (task:output, task:done).
type App struct {
	// The tasks at work, until all that follows a task's end is done too (the activity log written).
	working sync.WaitGroup
	chaos   lab.Chaos
	spring  spring.Manager
	browser browser.Manager
	perf    perfWork
	// See daemon.
	wslDaemon wslDaemon
	own       ownSetup
	copying   engineCopy
	diag      diagnosis // diag.go
	ctx       context.Context

	mu    sync.Mutex
	stack *stack.Stack
	// The workspace left for Docker's own view (CloseWorkspace): its services that go down are still told.
	left     *stack.Stack
	settings Settings
	saving   sync.Mutex // one write of the settings file at a time (saveSettings)
	tasks    map[string]*task
	logs     map[string]context.CancelFunc
	aiShown  struct { // the question looked at before it is sent (AIPreview)
		id   string
		sent AISent
	}
	logEnd   logEnd
	nextID   int
	snaps    snapshotWork // snapshots.go; protected by mu
	changing int          // the changes under way outside the tasks (beginChange); protected by mu

	contexts   *docker.ContextManager
	collector  *docker.StatsCollector
	guardrails *guardrails.Manager
	backups    *backup.Manager
	audit      *audit.Logger
	watcher    *watcher
	tray       trayParts
	domains    domainServer
	plugins    *plugins.Manager
	explorers  *explorer.Manager
	pulls      *pull.Service
	// Shared with the window's first reads (startup.go).
	dockerOK dockerCheck
	statuses statusReads
	search   searchState
}

func NewApp() *App {
	ctxMgr := docker.DefaultManager()
	col := docker.NewStatsCollector(ctxMgr, 2500*time.Millisecond)
	return &App{
		tasks:      map[string]*task{},
		logs:       map[string]context.CancelFunc{},
		contexts:   ctxMgr,
		collector:  col,
		guardrails: guardrails.NewManager(guardrails.DefaultConfigPath(), ctxMgr, col),
		backups:    backup.NewManager(backup.DefaultConfigPath(), ctxMgr),
		audit:      audit.NewLogger(audit.DefaultPath()),
		plugins:    plugins.New(plugins.DefaultDir()),
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.diagStart()
	i18n.SetLang(startLanguage(a.settings.Language))
	// Asked by the window's first Workspace(): under way while the page loads.
	go a.dockerOK.check(ctx)
	go a.keepOwnEngine(ctx)
	go a.watchRoom(ctx, 15*time.Second)
	go a.watchDesktop(ctx, 15*time.Second)
	go a.watchDocker(ctx, 2*time.Minute, time.Hour)
	if err := runtime.InitializeNotifications(ctx); err != nil {
		runtime.LogWarningf(ctx, "notifications unavailable: %v", err)
	}
	a.startTray()
	run.SetExtraEnv(func() []string {
		if cl := a.contexts.ActiveClient(); cl != nil {
			return cl.CLIEnv()
		}
		return nil
	})
	a.guardrails.SetHooks(guardrails.Hooks{
		ResolveGroup: func(service string) string {
			s, err := a.current()
			if err != nil {
				return ""
			}
			c, _, err := s.Load()
			if err != nil {
				return ""
			}
			if svc := c.Service(service); svc != nil {
				return svc.Group
			}
			return ""
		},
		Daemon: a.daemon,
		OnAudit: func(action, target, status, detail string) {
			a.recordAudit(action, target, status, 0, detail)
			logRun("guardrails", action, target, status, detail)
		},
		OnNotify: a.tell,
	})
	a.backups.SetHooks(func(action, target, status, detail string) {
		a.recordAudit(action, target, status, 0, detail)
		logRun("backup", action, target, status, detail)
	}, a.tell)
	a.backups.SetProgressHook(func(p backup.RunProgress) {
		emit(ctx, "backup:progress", p)
	})
	a.collector.SetEnricher(func(eCtx context.Context, cl *docker.Client, inspects []docker.ContainerInspectSummary, info *docker.Info) ([]docker.SecurityFinding, *docker.LogRotationStatus) {
		rot := a.guardrails.CheckLogRotation(eCtx, cl, inspects, info)
		sec := docker.AuditContainerSecurity(inspects)
		return sec, &rot
	})
	// A scheduled backup or prune waits for a restore, and a restore for it.
	a.backups.SetGate(a.beginChange)
	a.guardrails.SetGate(a.beginChange)
	a.startPulls(ctx)
	a.startExplorers(ctx)
	a.contexts.OnChange(func(docker.DockerContext) {
		go a.chaos.Close()
		go a.spring.Close()
		go a.browser.Close()
		// The tools ran on the engine left: their sessions end with it.
		if a.explorers != nil {
			go func() {
				a.explorers.CloseAll()
				cleanupOrphans(a.ctx, a.explorers) // of the engine now in use
			}()
		}
		a.collector.ResetForContext()
		a.guardrails.NotifyContextChanged()
		a.watcher.poke()
		go a.followExtensions()
	})
	go a.collector.Start(ctx)
	a.startDomains()
	go a.guardrails.Start(ctx)
	go a.backups.Start(ctx)
	go a.forwardSnapshots(ctx)

	if root := a.initialWorkspace(); root != "" {
		_ = a.open(root)
	} else if a.settings.DockerView && a.settings.Workspace != "" {
		a.left, _ = stack.Open(a.settings.Workspace)
	}
	a.watcher = newWatcher(a)
	go a.watcher.run(ctx)
	go a.followServer(ctx)
	go a.bringHome(ctx)
	go a.followExtensions()
}

func (a *App) forwardSnapshots(ctx context.Context) {
	ch, unsub := a.collector.Subscribe()
	defer unsub()
	for {
		select {
		case <-ctx.Done():
			return
		case snap, ok := <-ch:
			if !ok {
				return
			}
			// Hidden in the tray, the window shows nothing: no 100+ KB of JSON for it each pass.
			// Leaving idle collects at once, and that snapshot is sent.
			if !a.collector.Idle() {
				emit(ctx, "docker:snapshot", snap)
			}
			a.trayDocker(snap)
		}
	}
}

func (a *App) shutdown(context.Context) {
	defer a.diagEnd()
	a.endEngineCopy(30 * time.Second)
	a.stopWatch()
	a.chaos.Close()
	a.spring.Close()
	a.browser.Close()
	closeAllHostTerminals()
	closeAllTerminals()
	closeAllTools()
	// The tools' containers are stopped (and so removed) before the engine's client is closed.
	if a.explorers != nil {
		a.explorers.Shutdown()
	}
	if icon := a.notificationIcon(); icon != nil {
		icon.quit()
	}
	if a.guardrails != nil {
		a.guardrails.Stop()
	}
	if a.backups != nil {
		a.backups.Stop()
	}
	if a.collector != nil {
		a.collector.Stop()
	}
	a.domains.stop()
	if a.contexts != nil {
		a.contexts.Close()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, cancel := range a.logs {
		cancel()
	}
	for _, t := range a.tasks {
		if t.cancel != nil {
			t.cancel()
		}
	}
}

// secondInstance: starting Rıhtım again brings its window back, hidden in the tray or not.
func (a *App) secondInstance(options.SecondInstanceData) {
	a.showWindow()
}

// The workspace last used, else the one around the program or the current directory, else the
// last one opened. None when the developer left for Docker's own view (CloseWorkspace).
func (a *App) initialWorkspace() string {
	if a.settings.DockerView {
		return ""
	}
	dirs := []string{a.settings.Workspace, os.Getenv("RIHTIM_HOME"), exeDir(), cwd()}
	for _, e := range workspaces.List() {
		dirs = append(dirs, e.Root)
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if root, err := stack.Find(dir); err == nil {
			return root
		}
	}
	return ""
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func cwd() string {
	wd, _ := os.Getwd()
	return wd
}

func (a *App) open(root string) error {
	if err := a.held(); err != nil {
		return err
	}
	s, err := stack.Open(root)
	if err != nil {
		return err
	}
	if err := a.engineFor(s); err != nil {
		return err
	}
	a.mu.Lock()
	before := ""
	if a.stack != nil {
		before = a.stack.Root
	}
	changed := before != s.Root
	s.KeepVolumesOnStart = true
	a.stack, a.left = s, nil
	a.settings.Workspace, a.settings.DockerView = s.Root, false
	a.mu.Unlock()
	if changed {
		a.closePanels(panelsOf(before))
		a.chaos.Close()
		a.spring.Close()
		a.browser.Close()
		lab.CleanChaos(s.Store.Dir())
		browser.Clean(filepath.Join(s.Store.Dir(), state.SwitchDir))
	}
	a.saveSettings()
	_ = workspaces.Add("", s.Root, true)
	windowTitle(a.ctx, "Rıhtım — "+s.Root)
	a.trayWorkspace(s.Root)
	a.learnWorkspace(s)
	// The extensions (AKHQ) connect to this workspace's Kafka.
	if a.watcher != nil {
		go a.followExtensions()
	}
	return nil
}

func (a *App) current() (*stack.Stack, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stack == nil {
		return nil, errors.New("no workspace is open: make or open one with New workspace")
	}
	return a.stack, nil
}

// forSave binds a write to the workspace that supplied the draft.
func (a *App) forSave(root string) (*stack.Stack, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	if root == "" || root != s.Root {
		return nil, errors.New("workspace changed, reopen the file before saving")
	}
	return s, nil
}

// --- workspace -----------------------------------------------------------------------------------

type WorkspaceInfo struct {
	Root       string `json:"root"`
	Project    string `json:"project"`
	GatewayURL string `json:"gatewayUrl"`
	// traefik, caddy or none; DashboardURL is Traefik's dashboard when it has one.
	GatewayKind  string `json:"gatewayKind"`
	DashboardURL string `json:"dashboardUrl"`
	Developer    string `json:"developer"`
	Version      string `json:"version"`
	// Why the workspace cannot be used: no workspace, or rihtim.yaml does not load.
	Error       string `json:"error"`
	DockerError string `json:"dockerError"`
	// A variant's base: its folder and project.
	Base          string `json:"base"`
	BaseProject   string `json:"baseProject"`
	Notifications bool   `json:"notifications"`
	// The icon in the notification area is there (Windows; Linux with a status area), and whether
	// closing the window hides it there.
	Tray       bool `json:"tray"`
	KeepInTray bool `json:"keepInTray"`
	// The project's compose files, relative to the workspace (a compose workspace).
	ComposeFiles []string `json:"composeFiles"`
	// rihtim.yaml defines the services itself (an older import) and the folder has a compose file:
	// imported again in place, docker compose reads the project as it is.
	Migratable bool `json:"migratable"`
	// A restore of a snapshot was interrupted: its recovery comes before anything else (snapshots.go).
	Interrupted bool `json:"interrupted"`
	// The project's own folder, where the workspace is linked to it (nothing of Rıhtım's is in it).
	Dir string `json:"dir"`
	// The server it runs on (onserver.go): its Docker environment and name; empty for this computer.
	Server     string `json:"server"`
	ServerName string `json:"serverName"`
}

func (a *App) Workspace() WorkspaceInfo {
	info := WorkspaceInfo{Version: version, Notifications: a.settings.Notifications, KeepInTray: a.keepInTray()}
	if icon := a.notificationIcon(); icon != nil {
		info.Tray = icon.ready()
	}
	s, err := a.current()
	if err != nil {
		info.Error = i18n.Error(err.Error())
		return info
	}
	info.Root = s.Root
	info.Interrupted = interrupted(s.Root)
	info.Dir = config.LinkedDir(s.Root)
	info.Server, info.ServerName = a.serverName(s)
	// Docker is asked while the configuration is read: neither waits for the other.
	dockerErr := make(chan error, 1)
	go func() { dockerErr <- a.dockerOK.check(a.ctx) }()
	c, _, err := s.Load()
	if err != nil {
		info.Error = i18n.Error(err.Error())
		// Without a docker command the project cannot be read: Docker is what is to be seen to.
		if errors.Is(err, config.ErrNoDocker) {
			if err := <-dockerErr; err != nil {
				info.DockerError = i18n.Error(err.Error())
			}
		}
		return info
	}
	info.Project = c.Project
	info.Base, info.BaseProject = c.Base, c.BaseProject
	if c.Gateway.Kind != config.NoGateway {
		info.GatewayURL = fmt.Sprintf("http://localhost:%d/", c.Gateway.Port)
	}
	info.GatewayKind = c.Gateway.Kind
	if c.Gateway.Kind != config.NoGateway && c.Gateway.DashboardPort > 0 {
		info.DashboardURL = fmt.Sprintf("http://localhost:%d/dashboard/", c.Gateway.DashboardPort)
	}
	info.Developer = c.Vars[config.DeveloperVar]
	for _, f := range c.ComposeFiles() {
		if rel, err := filepath.Rel(c.Root, f); err == nil {
			f = filepath.ToSlash(rel)
		}
		info.ComposeFiles = append(info.ComposeFiles, f)
	}
	info.Migratable = importer.Migratable(c)
	if err := <-dockerErr; err != nil {
		info.DockerError = i18n.Error(err.Error())
	}
	return info
}

// ChooseWorkspace asks for the folder with rihtim.yaml.
func (a *App) ChooseWorkspace() (WorkspaceInfo, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            i18n.T("A workspace: the folder with rihtim.yaml"),
		DefaultDirectory: dialogFolder(a.settings.Workspace),
	})
	if err != nil || dir == "" {
		return a.Workspace(), err
	}
	root, err := stack.Find(dir)
	if err != nil {
		return a.Workspace(), err
	}
	if err := a.open(root); err != nil {
		return a.Workspace(), err
	}
	a.watcher.poke()
	return a.Workspace(), nil
}

// SetAppearance keeps the theme for the window's own parts (the title bar, on Windows) and sets them now.
func (a *App) SetAppearance(theme string) {
	if theme != "light" && theme != "system" {
		theme = ""
	}
	a.mu.Lock()
	changed := a.settings.Theme != theme
	a.settings.Theme = theme
	a.mu.Unlock()
	if changed {
		a.saveSettings()
	}
	switch theme {
	case "light":
		runtime.WindowSetLightTheme(a.ctx)
	case "system":
		runtime.WindowSetSystemDefaultTheme(a.ctx)
	default:
		runtime.WindowSetDarkTheme(a.ctx)
	}
}

// SetPalette keeps the dark theme's colors for the next start (appearance.js).
func (a *App) SetPalette(name string) {
	if _, known := palettes[name]; !known {
		name = ""
	}
	a.mu.Lock()
	changed := a.settings.Palette != name
	a.settings.Palette = name
	a.mu.Unlock()
	if changed {
		a.saveSettings()
	}
}

// SetTextSize keeps the text size, and the code editors' and the logs' own over it (appearance.js).
func (a *App) SetTextSize(size, editorZoom, logZoom int) {
	a.mu.Lock()
	changed := a.settings.TextSize != size || a.settings.EditorZoom != editorZoom || a.settings.LogZoom != logZoom
	a.settings.TextSize, a.settings.EditorZoom, a.settings.LogZoom = size, editorZoom, logZoom
	a.mu.Unlock()
	if changed {
		a.saveSettings()
	}
}

// SetPet keeps the mascot's settings (pet.js), within what they can be.
func (a *App) SetPet(c pet.Config) {
	c = c.Within()
	a.mu.Lock()
	a.settings.Pet = &c
	a.mu.Unlock()
	a.saveSettings()
}

// SetKeymap keeps the keys changed in the keymap (keymap.js), all of them.
func (a *App) SetKeymap(keys map[string][]string) {
	a.mu.Lock()
	a.settings.Keymap = keys
	a.mu.Unlock()
	a.saveSettings()
}

// SetLanguage is the language picked in the window (App Settings › General, or the system's on the
// first run): the tray's menu, the notifications and the dialogs follow it.
func (a *App) SetLanguage(lang string) {
	lang = i18n.Normalize(lang)
	a.mu.Lock()
	changed := a.settings.Language != lang
	a.settings.Language = lang
	a.mu.Unlock()
	if changed {
		a.saveSettings()
	}
	if i18n.SetLang(lang) {
		a.trayRefresh()
	}
}

// startLanguage is the language before the window tells it: the one kept, else the system's.
func startLanguage(kept string) string {
	if kept != "" {
		return kept
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return i18n.English
}

func (a *App) SetNotifications(on bool) {
	a.mu.Lock()
	a.settings.Notifications = on
	a.mu.Unlock()
	a.saveSettings()
}

// --- status --------------------------------------------------------------------------------------

func (a *App) Status() ([]stack.ServiceStatus, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	// The watcher reads it every couple of seconds; one under way (at startup, always) answers this too.
	if services, err, ok := a.statuses.join(ctx, s.Root); ok {
		return services, err
	}
	return s.Status(ctx)
}

// Stats are the workspace's running services' CPU and memory, read from the collector's last pass:
// the collector already samples every running container, so no docker stats of its own.
func (a *App) Stats() (map[string]stack.Stats, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	c, _, err := s.Load()
	if err != nil {
		return nil, err
	}
	return serviceStats(a.collector.Latest(), c.Project), nil
}

// serviceStats picks a compose project's containers out of a snapshot, by service, formatted as the
// sidebar shows them. One container per service, as Status shows.
func serviceStats(snap docker.Snapshot, project string) map[string]stack.Stats {
	byID := make(map[string]docker.Stat, len(snap.Stats))
	for _, st := range snap.Stats {
		byID[st.ID] = st
	}
	result := map[string]stack.Stats{}
	for _, ct := range snap.Containers {
		if ct.Project != project || ct.Service == "" {
			continue
		}
		if _, seen := result[ct.Service]; seen {
			continue
		}
		st, ok := byID[ct.ID]
		if !ok {
			continue
		}
		result[ct.Service] = stack.Stats{CPU: fmt.Sprintf("%.2f%%", st.CPU), Memory: binaryBytes(st.Memory)}
	}
	return result
}

// binaryBytes writes n the way docker stats does: 12.3MiB.
func binaryBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// --- operations, as tasks ------------------------------------------------------------------------

type task struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Label   string    `json:"label"` // the title in the interface's language
	Service string    `json:"service"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	Error   string    `json:"error"`
	Running bool      `json:"running"`
	// Announced when it ends: a build takes long enough to look away.
	Notify bool `json:"notify"`
	// The workspace it works on ("": none), and whether it starts containers there: Stop ends such
	// a task first instead of waiting for it.
	Root   string `json:"root"`
	Starts bool   `json:"starts"`
	// What it said it will do (nil: nothing), for the Activity screen (livetask.js).
	Plan *stack.Plan `json:"plan"`

	cancel context.CancelFunc
	ended  chan struct{} // closed when it is over
	quiet  bool          // ended by Stop: its end is no failure to tell about
	out    *eventWriter
}

// Tasks are the operations of this session, the latest first, without their output.
func (a *App) Tasks() []task {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]task, 0, len(a.tasks))
	for _, t := range a.tasks {
		c := *t
		c.Label = i18n.Task(c.Title)
		c.Plan = t.out.planned()
		out = append(out, c)
	}
	sortTasks(out)
	return out
}

// TaskOutput is a task's output so far.
func (a *App) TaskOutput(id string) string {
	a.mu.Lock()
	t := a.tasks[id]
	a.mu.Unlock()
	if t == nil {
		return ""
	}
	return t.out.String()
}

func (a *App) CancelTask(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if t := a.tasks[id]; t != nil && t.cancel != nil {
		t.cancel()
	}
}

func (a *App) start(title, service string, notify bool, op func(ctx context.Context, s *stack.Stack, out *eventWriter) error) (string, error) {
	return a.startOn(title, service, notify, false, op)
}

// startOn is start; ending: what is being started under it (the service, or with "*" anything of
// the workspace) is cancelled first, where start would be refused. A start that hangs must not
// keep the developer from stopping it.
func (a *App) startOn(title, service string, notify, ending bool, op func(ctx context.Context, s *stack.Stack, out *eventWriter) error) (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	t := &task{Title: title, Service: service, Notify: notify, Root: s.Root, Starts: startsContainers(title)}
	return a.launch(t, ending, func(ctx context.Context, out *eventWriter) error { return op(ctx, s, out) })
}

// startsContainers: the workspace's task only starts containers, so ending it halfway loses nothing.
// One that deletes data (Reset …) is not among them.
func startsContainers(title string) bool {
	for _, verb := range []string{"Start ", "Restart ", "Recreate ", "Update ", "Turn on "} {
		if strings.HasPrefix(title, verb) {
			return true
		}
	}
	return false
}

// yields: t starts containers of the open workspace, and Stop may end it. a.mu is held.
func (a *App) yields(t *task) bool {
	return t.Running && t.Starts && a.stack != nil && t.Root == a.stack.Root
}

// startTask runs an operation that needs no workspace (the Docker screens') as a task.
func (a *App) startTask(title, service string, notify bool, op func(ctx context.Context, out *eventWriter) error) (string, error) {
	return a.launch(&task{Title: title, Service: service, Notify: notify}, false, op)
}

// launch runs t as a task; ending: as startOn's.
func (a *App) launch(t *task, ending bool, op func(ctx context.Context, out *eventWriter) error) (string, error) {
	service := t.Service
	a.mu.Lock()
	if a.snaps.holds != "" {
		defer a.mu.Unlock()
		return "", errors.New(i18n.T(a.snaps.holds))
	}
	var before []*task // cancelled, and waited for
	for _, r := range a.tasks {
		if !r.Running || service == "" {
			continue
		}
		if ending && a.yields(r) && (r.Service == service || service == "*") {
			before = append(before, r)
		} else if r.Service == service || r.Service == "*" {
			a.mu.Unlock()
			return "", fmt.Errorf("%s is busy: %s", service, r.Title)
		}
	}
	for _, r := range before {
		// Ended on purpose: no alert about it.
		r.Notify, r.quiet = false, true
		r.cancel()
	}
	return a.begin(t, before, op), nil
}

// begin starts t, which may start, once those before it have ended; a.mu is held, and let go of.
func (a *App) begin(t *task, before []*task, op func(ctx context.Context, out *eventWriter) error) string {
	a.nextID++
	id := fmt.Sprintf("t%d", a.nextID)
	ctx, cancel := context.WithCancel(a.ctx)
	t.ID, t.Label, t.Started, t.Running = id, i18n.Task(t.Title), time.Now(), true
	t.cancel, t.ended = cancel, make(chan struct{})
	t.out = newEventWriter(a.ctx, "task:output", id, 4<<20)
	a.tasks[id] = t
	started := *t
	a.mu.Unlock()

	emit(a.ctx, "task:start", started)
	taskLog.Info("begins", "task", id, "title", started.Title, "service", started.Service)
	a.trayRefresh()
	a.working.Add(1)
	go func() {
		defer a.working.Done()
		for _, r := range before {
			fmt.Fprintln(t.out, i18n.F("Ending first: %s", i18n.Task(r.Title)))
			<-r.ended
		}
		err := ctx.Err()
		if err == nil {
			err = op(ctx, t.out)
		}
		cancelled := ctx.Err() != nil
		t.out.Close()
		logTask(t, err, cancelled)
		cancel()
		a.mu.Lock()
		quit := a.snapshotEnded(t.ID, err)
		t.Running = false
		t.Ended = time.Now()
		if err != nil {
			t.Error = i18n.Error(err.Error())
			if cancelled {
				t.Error = "cancelled"
			}
		}
		close(t.ended)
		done := *t
		done.Plan = t.out.planned()
		// Keep running jobs and the latest 50 completed jobs per session.
		var completed []task
		for _, job := range a.tasks {
			if !job.Running {
				completed = append(completed, *job)
			}
		}
		if len(completed) > 50 {
			sortTasks(completed)
			for _, old := range completed[50:] {
				delete(a.tasks, old.ID)
			}
		}
		a.mu.Unlock()
		emit(a.ctx, "task:done", done)
		if quit {
			go a.trayQuit()
		}
		a.trayRefresh()
		a.auditTask(done)
		a.tellEnd(done)
		a.watcher.poke()
		if !isExtensionTask(done.Service) {
			go a.followExtensions()
		}
	}()
	return id
}

// tellEnd tells that a task is over. The window tells a failure itself, from task:done: a notice
// beside it would say it twice.
func (a *App) tellEnd(done task) {
	switch {
	case done.Error != "" && (done.Notify || !done.quiet):
		a.notifyOutside(done.ID, i18n.F("%s failed", i18n.Task(done.Title)), firstLine(i18n.Error(done.Error)))
	case done.Error == "" && done.Notify:
		a.notify(done.ID, i18n.F("%s finished", i18n.Task(done.Title)), i18n.F("Done in %s", done.Ended.Sub(done.Started).Round(time.Second)))
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func (a *App) recordAudit(action, target, status string, duration time.Duration, detail string) {
	if a.audit == nil {
		return
	}
	act := a.contexts.Active()
	entry := a.audit.Record(audit.Entry{
		ContextID:   act.ID,
		ContextName: act.Name,
		Action:      action,
		Target:      target,
		Status:      status,
		DurationMs:  duration.Milliseconds(),
		Detail:      detail,
	})
	if a.ctx != nil {
		emit(a.ctx, "audit:entry", entry)
	}
}

func (a *App) auditTask(t task) {
	action := auditActionFromTask(t.Title)
	if action == "" {
		return
	}
	target := t.Service
	if target == "" || target == "*" {
		if s, err := a.current(); err == nil {
			if c, _, err := s.Load(); err == nil && c.Project != "" {
				target = c.Project
			}
		}
	}
	status := "ok"
	detail := t.Title
	if t.Error != "" {
		status = "error"
		detail = firstLine(t.Error)
	}
	a.recordAudit(action, target, status, t.Ended.Sub(t.Started), detail)
}

func auditActionFromTask(title string) string {
	switch {
	case title == watchTitle:
		return "watch"
	case strings.Contains(title, " the builder "):
		return "builder"
	case strings.HasPrefix(title, "Run "):
		return "run"
	case title == titleTake, title == titleCopy:
		return "snapshot"
	case title == titleRestore, title == titleRecover:
		return "restore"
	case strings.HasPrefix(title, "Push "):
		return "push"
	case strings.HasPrefix(title, "Save "):
		return "image_save"
	case strings.HasPrefix(title, "Load "):
		return "image_load"
	case title == "Start the stack":
		return "start_all"
	case title == "Stop the stack":
		return "stop_all"
	case title == "Restart the stack":
		return "restart_all"
	case strings.HasPrefix(title, "Reset the stack"):
		return "reset"
	case strings.HasPrefix(title, "Reset ") && strings.HasSuffix(title, "(data deleted)"):
		return "reset_service"
	case title == "Update the built services":
		return "update_all"
	case strings.HasPrefix(title, "Update "):
		return "update"
	case strings.HasPrefix(title, "Start "):
		return "start"
	case strings.HasPrefix(title, "Stop "):
		return "stop"
	case strings.HasPrefix(title, "Restart "):
		return "restart"
	case strings.HasPrefix(title, "Recreate "):
		return "recreate"
	case strings.HasPrefix(title, "Replace the realms of "):
		return "realm_import"
	case strings.HasPrefix(title, "Pull "):
		return "pull"
	case strings.HasPrefix(title, "Turn on the profile "), strings.HasPrefix(title, "Turn off the profile "):
		return "profile"
	case strings.HasPrefix(title, "Turn on "):
		return "enable"
	case strings.HasPrefix(title, "Turn off "):
		return "disable"
	case title == "Change Docker's settings", title == "Move Docker's disk image", title == "Change Docker's shared folders":
		return "settings_apply"
	case title == "Start Docker" || title == "Stop Docker" || title == "Restart Docker":
		return "engine"
	default:
		return "task"
	}
}

func (a *App) Up() (string, error) {
	return a.start("Start the stack", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Up(ctx, out)
	})
}

func (a *App) Down() (string, error) {
	return a.startOn("Stop the stack", "*", false, true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Down(ctx, out)
	})
}

func (a *App) Reset() (string, error) {
	return a.start("Reset the stack (data deleted)", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Reset(ctx, out)
	})
}

// RestartPlan is what a restart with the data deleted would delete and keep: of the service name,
// of the whole stack when name is empty. The Restart dialog lists it before anything is deleted.
func (a *App) RestartPlan(name string) (stack.VolumePlan, error) {
	s, err := a.current()
	if err != nil {
		return stack.VolumePlan{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
	defer cancel()
	if name == "" {
		return s.StackVolumePlan(ctx)
	}
	return s.ServiceVolumePlan(ctx, name)
}

// RestartStack restarts the stack; wipe: its volumes are deleted first, so it starts afresh. With
// no volume to delete it is a plain restart, and is logged as one. backupFirst (with wipe): each
// volume it deletes is archived to backupDir (the default backup folder when empty) first, its
// containers stopped for the copy; when a backup fails nothing is deleted.
func (a *App) RestartStack(wipe, backupFirst bool, backupDir string) (string, error) {
	var vols []string
	if wipe {
		plan, err := a.RestartPlan("")
		switch {
		case err != nil && backupFirst:
			return "", fmt.Errorf("the volumes to back up could not be listed: %w", err)
		case err == nil && len(plan.Delete) == 0:
			wipe = false
		case err == nil:
			vols = plan.Delete
		}
	}
	backupFirst = wipe && backupFirst
	title := "Restart the stack"
	if backupFirst {
		title = "Reset the stack and start it (backed up, data deleted)"
	} else if wipe {
		title = "Reset the stack and start it (data deleted)"
	}
	return a.start(title, "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		if backupFirst {
			if err := a.backupBeforeDelete(ctx, out, vols, backupDir); err != nil {
				return err
			}
		}
		return s.RestartAll(ctx, out, wipe)
	})
}

// ResetService deletes a service's volumes and starts it again. With no volume of its own to
// delete it is a plain restart, and is logged as one: the Activity does not say data was deleted
// when none was. backupFirst: as RestartStack's.
func (a *App) ResetService(name string, backupFirst bool, backupDir string) (string, error) {
	plan, err := a.RestartPlan(name)
	if err != nil && backupFirst {
		return "", fmt.Errorf("the volumes to back up could not be listed: %w", err)
	}
	if err == nil && len(plan.Delete) == 0 {
		return a.Restart(name)
	}
	title := "Reset " + name + " (data deleted)"
	if backupFirst {
		title = "Reset " + name + " (backed up, data deleted)"
	}
	return a.start(title, name, true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		if backupFirst {
			if err := a.backupBeforeDelete(ctx, out, plan.Delete, backupDir); err != nil {
				return err
			}
		}
		return s.ResetService(ctx, out, name)
	})
}

// backupBeforeDelete archives each volume to dir (the default backup folder when empty), stopping
// the containers that use it for the copy, as "Back up now" does. The first failure stops it: the
// reset that follows does not run, so nothing is deleted without its backup.
func (a *App) backupBeforeDelete(ctx context.Context, out io.Writer, vols []string, dir string) error {
	if strings.TrimSpace(dir) == "" {
		dir = backup.DefaultBackupDir()
	}
	fmt.Fprintf(out, "Backing up %d volume(s) to %s before deleting them\n", len(vols), dir)
	for _, v := range vols {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprintf(out, "  %s…\n", v)
		art, err := a.backups.BackupVolumeNow(ctx, v, dir, true)
		if err != nil {
			return fmt.Errorf("backing up %s failed, so nothing was deleted: %w", v, err)
		}
		fmt.Fprintf(out, "  %s → %s (%s)\n", v, art.Location, docker.FormatBytes(art.Size))
	}
	fmt.Fprintln(out, "Backed up; deleting the data")
	return nil
}

// BackupFolder is where "back up first" writes, unless another folder is chosen.
func (a *App) BackupFolder() string {
	return backup.DefaultBackupDir()
}

// ChooseBackupFolder opens a folder picker starting at current; "" when it was cancelled.
func (a *App) ChooseBackupFolder(current string) (string, error) {
	if strings.TrimSpace(current) == "" {
		current = backup.DefaultBackupDir()
	}
	_ = os.MkdirAll(current, 0o755)
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:                i18n.T("Folder for the backups"),
		DefaultDirectory:     dialogFolder(current),
		CanCreateDirectories: true,
	})
}

func (a *App) UpdateAll() (string, error) {
	return a.start("Update the built services", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Update(ctx, out, "")
	})
}

func (a *App) Start(name string) (string, error) {
	return a.start("Start "+name, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Start(ctx, out, name)
	})
}

func (a *App) Stop(name string) (string, error) {
	return a.startOn("Stop "+name, name, false, true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Stop(ctx, out, name)
	})
}

func (a *App) Restart(name string) (string, error) {
	return a.start("Restart "+name, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Restart(ctx, out, name)
	})
}

// Recreate creates a service's container afresh, keeping its volumes.
func (a *App) Recreate(name string) (string, error) {
	return a.start("Recreate "+name, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Recreate(ctx, out, name)
	})
}

// ReplaceRealm imports a Keycloak service's realm files afresh, replacing the realms that exist,
// and starts it in a new container.
func (a *App) ReplaceRealm(name string) (string, error) {
	return a.start("Replace the realms of "+name, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.ReplaceRealm(ctx, out, name)
	})
}

// Facts: what each running container does not see yet, and which services import realms.
func (a *App) Facts() (stack.Facts, error) {
	s, err := a.current()
	if err != nil {
		return stack.Facts{}, err
	}
	return s.Facts(a.ctx), nil
}

// Update rebuilds (or pulls) a service and restarts it; ref, if given, is kept as its ref once
// it built.
func (a *App) Update(name, ref string) (string, error) {
	title := "Update " + name
	if ref != "" {
		title += " from " + ref
	}
	return a.start(title, name, true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		if err := s.Update(ctx, out, ref, name); err != nil {
			return err
		}
		// Kept only once it built: a mistyped ref is not left behind.
		if ref != "" {
			return s.SetRef(name, ref)
		}
		return nil
	})
}

func (a *App) Pin(name string, on bool) (string, error) {
	title := map[bool]string{true: "Keep " + name + " on my machine", false: "Hand " + name + " back to Docker"}[on]
	return a.start(title, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		if on {
			return s.Pin(ctx, out, name)
		}
		return s.Unpin(ctx, out, name)
	})
}

func (a *App) Enable(name string, on bool) (string, error) {
	title := map[bool]string{true: "Turn on " + name, false: "Turn off " + name}[on]
	return a.start(title, name, on, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Enable(ctx, out, name, on)
	})
}

// Profiles are the workspace's compose profiles.
func (a *App) Profiles() ([]stack.Profile, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	return s.Profiles()
}

// SetProfile turns a compose profile on or off: its services start, or leave the stack.
func (a *App) SetProfile(name string, on bool) (string, error) {
	title := map[bool]string{true: "Turn on the profile " + name, false: "Turn off the profile " + name}[on]
	return a.start(title, "*", on, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.SetProfile(ctx, out, name, on)
	})
}

// SetEnv changes container variables (null: back to rihtim.yaml's) and recreates the container.
func (a *App) SetEnv(name string, values map[string]*string) (string, error) {
	return a.start("Apply "+name+"'s environment", name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.SetEnv(ctx, out, name, values)
	})
}

// --- refs ----------------------------------------------------------------------------------------

func (a *App) Branches(name string) ([]string, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	return s.Branches(a.ctx, name)
}

func (a *App) SetRef(name, ref string) error {
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
	s, err := a.current()
	if err != nil {
		return err
	}
	defer a.watcher.poke()
	return s.SetRef(name, ref)
}

// --- environments --------------------------------------------------------------------------------

type EnvVar struct {
	Key        string `json:"key"`
	Value      string `json:"value"`
	Base       string `json:"base"`
	InBase     bool   `json:"inBase"`
	Overridden bool   `json:"overridden"`
	// Where its value comes from: an env file, or rihtim.yaml.
	Source string `json:"source"`
}

// DockerEnv is a service's container environment: rihtim.yaml's, with the developer's changes.
func (a *App) DockerEnv(name string) ([]EnvVar, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	c, st, err := s.Load()
	if err != nil {
		return nil, err
	}
	svc := c.Service(name)
	if svc == nil {
		return nil, fmt.Errorf("unknown service %s", name)
	}
	overrides := st.Env[svc.Name]
	var out []EnvVar
	for _, p := range svc.Env.With(overrides) {
		base, inBase := svc.Env.Get(p.Key)
		_, overridden := overrides[p.Key]
		source := svc.EnvSources[p.Key]
		if overridden {
			source = "yours (.rihtim/state.json)"
		}
		out = append(out, EnvVar{Key: p.Key, Value: p.Value, Base: base, InBase: inBase, Overridden: overridden, Source: source})
	}
	return out, nil
}

type HostEnv struct {
	Vars      []EnvVar `json:"vars"`
	Dotenv    string   `json:"dotenv"`
	IntelliJ  string   `json:"intellij"`
	LocalPort int      `json:"localPort"`
	Route     string   `json:"route"`
	File      string   `json:"file"`
}

// HostEnv is the environment for running the service on this machine, also written as a .env file.
func (a *App) HostEnv(name string) (HostEnv, error) {
	s, err := a.current()
	if err != nil {
		return HostEnv{}, err
	}
	svc, env, err := s.HostEnv(name)
	if err != nil {
		return HostEnv{}, err
	}
	file, err := s.WriteHostEnvFile(name)
	if err != nil {
		return HostEnv{}, err
	}
	out := HostEnv{
		Dotenv:    stack.FormatDotenv(env),
		IntelliJ:  stack.FormatIntelliJ(env),
		LocalPort: svc.LocalPort,
		Route:     svc.Route,
		File:      file,
	}
	for _, p := range env {
		out.Vars = append(out.Vars, EnvVar{Key: p.Key, Value: p.Value})
	}
	return out, nil
}

func (a *App) CopyText(text string) error {
	return runtime.ClipboardSetText(a.ctx, text)
}

// SaveText asks where to save text (logs, an environment) and saves it there.
func (a *App) SaveText(suggestedName, text string) (string, error) {
	path, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: suggestedName})
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, []byte(text), 0o644)
}

func (a *App) OpenURL(url string) {
	runtime.BrowserOpenURL(a.ctx, url)
}

// --- configuration -------------------------------------------------------------------------------

type ConfigFiles struct {
	Main    string `json:"rihtim"`
	Env     string `json:"env"`
	Example string `json:"example"`
	Root    string `json:"root"`
	// The config file's name: rihtim.yaml, or devenv.yaml in an older workspace.
	File string `json:"file"`
	// The services' env files, each with the services that read it.
	EnvFiles []EnvFile `json:"envFiles"`
	// Values the bundle this workspace came in was made without, not filled in yet.
	Unfilled []bundle.Need `json:"unfilled,omitempty"`
}

type EnvFile struct {
	Path     string   `json:"path"`
	Content  string   `json:"content"`
	Services []string `json:"services"`
	Missing  bool     `json:"missing"`
}

func (a *App) ReadConfig() (ConfigFiles, error) {
	s, err := a.current()
	if err != nil {
		return ConfigFiles{}, err
	}
	// A file that is there and cannot be read (another program holds it) must not look empty: saved
	// again from the editor, it would be.
	read := func(path string) (text string, missing bool, err error) {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return "", true, nil
		}
		return string(data), false, err
	}
	file := config.FileName
	if there := config.FileIn(s.Root); there != "" {
		file = filepath.Base(there)
	}
	out := ConfigFiles{Root: s.Root, File: file}
	dir := config.ProjectDir(s.Root)
	for path, into := range map[string]*string{filepath.Join(s.Root, file): &out.Main, filepath.Join(dir, config.EnvFile): &out.Env, filepath.Join(dir, config.EnvExample): &out.Example} {
		if *into, _, err = read(path); err != nil {
			return ConfigFiles{}, err
		}
	}
	out.Unfilled = bundle.Unfilled(s.Root)
	if c, _, err := s.Load(); err == nil {
		index := map[string]int{}
		for _, svc := range c.Services {
			for _, f := range svc.EnvFiles {
				i, ok := index[f]
				if !ok {
					text, missing, err := read(c.Abs(f))
					if err != nil {
						return ConfigFiles{}, err
					}
					i = len(out.EnvFiles)
					index[f] = i
					out.EnvFiles = append(out.EnvFiles, EnvFile{Path: f, Content: text, Missing: missing})
				}
				out.EnvFiles[i].Services = append(out.EnvFiles[i].Services, svc.Name)
			}
		}
	}
	return out, nil
}

// SaveEnvFile saves one of the services' env files; it applies on the next start or restart.
func (a *App) SaveEnvFile(path, content string, root string) error {
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
	s, err := a.forSave(root)
	if err != nil {
		return err
	}
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	for _, svc := range c.Services {
		for _, f := range svc.EnvFiles {
			if f == path {
				if _, err := config.ParseDotenv(strings.NewReader(content)); err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				defer a.watcher.poke()
				return files.Overwrite(c.Abs(f), []byte(content), 0o644)
			}
		}
	}
	return fmt.Errorf("%s is not an env file of a service", path)
}

// CheckConfig validates rihtim.yaml and .env as given, without saving them. What it returns loads but
// is left aside (the settings of a service the project does not have).
func (a *App) CheckConfig(rihtim, env string) ([]string, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	c, err := parseConfig(s.Root, rihtim, env)
	if err != nil {
		return nil, err
	}
	return c.Warnings, nil
}

// SaveConfig saves rihtim.yaml and .env once they are valid together. The stack takes them on the
// next operation; running containers are not touched.
func (a *App) SaveConfig(rihtim, env string, root string) error {
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
	s, err := a.forSave(root)
	if err != nil {
		return err
	}
	if _, err := parseConfig(s.Root, rihtim, env); err != nil {
		return err
	}
	for path, content := range map[string]string{config.FileIn(s.Root): rihtim, filepath.Join(config.ProjectDir(s.Root), config.EnvFile): env} {
		// Only what changed is written: no .env is made in a project that has none, and none is
		// touched for an edit of rihtim.yaml.
		if old, err := os.ReadFile(path); err == nil && string(old) == content || errors.Is(err, os.ErrNotExist) && content == "" {
			continue
		}
		// .env holds keys: readable by its owner only.
		perm := os.FileMode(0o644)
		if filepath.Base(path) == config.EnvFile {
			perm = 0o600
		}
		if err := files.Overwrite(path, []byte(content), perm); err != nil {
			return err
		}
	}
	a.watcher.poke()
	return nil
}

func parseConfig(root, rihtim, env string) (*config.Config, error) {
	dotenv, err := config.ParseDotenv(strings.NewReader(env))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", config.EnvFile, err)
	}
	if _, isVariant, err := config.ReadVariant([]byte(rihtim)); err != nil {
		return nil, err
	} else if isVariant {
		return config.ParseVariant(root, []byte(rihtim))
	}
	return config.Parse([]byte(rihtim), root, config.Vars(dotenv, os.Environ()))
}

// --- logs ----------------------------------------------------------------------------------------

// StartLogs streams a service's log as logs:output events until StopLogs, each line after Docker's
// timestamp (OlderLogs goes by it); logs:end tells that the stream ended by itself (the container
// stopped). The caller names it (id): a stopped container's log is over before this returns.
func (a *App) StartLogs(id, name string, tail int) error {
	s, err := a.current()
	if err != nil {
		return err
	}
	a.followLog(s, id, name, tail, stack.LogPlace{})
	return nil
}

// GoOnLogs streams the log that ended as after on, now named id, from its last line: its container
// was started again. It answers "on" then, "wait" when the container was not started since, and "new"
// when the service has another container, whose log StartLogs reads; with keep (somebody reads what is
// there) that one's lines follow too.
func (a *App) GoOnLogs(id, after, name string, keep bool) (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	end := a.logEnd
	a.mu.Unlock()
	if end.id != after {
		return "new", nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	switch s.LogNext(ctx, end.place) {
	case stack.LogWaits:
		return "wait", nil
	case stack.LogIsNew:
		if !keep {
			return "new", nil
		}
		if c, err := s.LogContainer(ctx, name); err != nil || c == "" || c == end.place.Container {
			return "wait", err
		}
	}
	a.followLog(s, id, name, 1000, end.place)
	return "on", nil
}

// logEnd is the last service log that ended by itself, and how far it was read (GoOnLogs).
type logEnd struct {
	id    string
	place stack.LogPlace
}

func (a *App) followLog(s *stack.Stack, id, name string, tail int, from stack.LogPlace) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.logs[id] = cancel
	a.mu.Unlock()
	go func() {
		out := newEventWriter(a.ctx, "logs:output", id, 0)
		out.max = maxLogBatch
		place, err := s.FollowLog(ctx, out, name, tail, from)
		out.Close()
		ended := ctx.Err() == nil
		a.mu.Lock()
		delete(a.logs, id)
		if ended {
			a.logEnd = logEnd{id, place}
		}
		a.mu.Unlock()
		cancel()
		if ended {
			msg := ""
			if err != nil {
				msg = i18n.Error(err.Error())
			}
			emit(a.ctx, "logs:end", map[string]string{"id": id, "error": msg})
		}
	}()
}

type LogPage struct {
	Lines []string `json:"lines"`
	// The log starts with them.
	Start bool `json:"start"`
}

// OlderLogs are up to count lines of a service's log from right before the one stamped before;
// newer is how many the caller has from that one on.
func (a *App) OlderLogs(name, before string, newer, count int) (LogPage, error) {
	s, err := a.current()
	if err != nil {
		return LogPage{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	lines, start, err := s.OlderLogs(ctx, name, before, newer, count)
	return LogPage{Lines: lines, Start: start}, err
}

// logContainer is the container a log view shows: the one named, or the service's.
func (a *App) logContainer(ctx context.Context, service, container string) (string, error) {
	if container != "" {
		return container, nil
	}
	s, err := a.current()
	if err != nil {
		return "", err
	}
	id, err := s.LogContainer(ctx, service)
	if err == nil && id == "" {
		err = errors.New("the service has no container")
	}
	return id, err
}

// SearchLog finds the lines of a service's log (or a container's) that match q, in the Go side: only
// they go to the window. Until it returns, StopLogs(id) stops it, and logs:search events tell how
// many lines it has read.
func (a *App) SearchLog(id, service, container string, q docker.LogQuery) (docker.LogMatches, error) {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	a.mu.Lock()
	a.logs[id] = cancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.logs, id)
		a.mu.Unlock()
	}()
	target, err := a.logContainer(ctx, service, container)
	if err != nil {
		return docker.LogMatches{}, err
	}
	return docker.SearchLog(ctx, target, q, func(read int) {
		emit(a.ctx, "logs:search", map[string]any{"id": id, "read": read})
	})
}

// LogAround is the part of a service's log (or a container's) around the line stamped at: up to
// before lines above it, and after from it on. Without at, the log's first lines.
func (a *App) LogAround(service, container, at string, before, after int) (docker.LogPart, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	target, err := a.logContainer(ctx, service, container)
	if err != nil {
		return docker.LogPart{}, err
	}
	return docker.LogAround(ctx, target, at, before, after)
}

func (a *App) StopLogs(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cancel := a.logs[id]; cancel != nil {
		cancel()
		delete(a.logs, id)
	}
}

// PageLeaves ends what the window's page reads all the time: the page is about to be loaded again,
// and the new one names its logs afresh. Without it each change of the language left one more
// docker logs running, read by nobody.
func (a *App) PageLeaves() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, cancel := range a.logs {
		cancel()
		delete(a.logs, id)
	}
}

// LogTail is the end of a service's log, up to count lines: of one that failed to start.
func (a *App) LogTail(name string, count int) ([]string, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := s.Logs(ctx, &out, stack.LogOptions{Tail: count, NoPrefix: true}, name); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return []string{}, nil
	}
	return strings.Split(text, "\n"), nil
}

// --- notifications -------------------------------------------------------------------------------

// notify tells something to the developer: always as a toast in the window, and as a system
// notification too only while the window is out of sight (hidden in the tray or minimised), so an
// open window does not tell the same thing twice.
func (a *App) notify(id, title, body string) {
	emit(a.ctx, "notice", map[string]string{"title": title, "body": body})
	windowLog.Info("notice", "title", title, "body", body)
	a.notifyOutside(id, title, body)
}

// tell is notify for the runs of the backups and the clean-up: one asked for in the window shows how
// it ended there by itself, and a notice beside it would say it twice.
func (a *App) tell(id, title, body string, asked bool) {
	if asked {
		a.notifyOutside(id, title, body)
		return
	}
	a.notify(id, title, body)
}

// notifyOutside is notify's system notification alone.
func (a *App) notifyOutside(id, title, body string) {
	a.mu.Lock()
	on := a.settings.Notifications
	a.mu.Unlock()
	if !on || !a.windowOutOfSight() {
		return
	}
	_ = runtime.SendNotification(a.ctx, runtime.NotificationOptions{ID: id, Title: title, Body: body})
}

// --- event writer --------------------------------------------------------------------------------

// eventWriter sends what is written to it as events, a batch every 100 ms: a build prints
// thousands of lines, and an event per line would flood the frontend. It keeps up to limit bytes
// for TaskOutput.
type eventWriter struct {
	ctx   context.Context
	event string
	id    string
	limit int

	// max are the most bytes a batch sends (0: no limit): of a log that writes faster, the oldest
	// lines of the moment are left out (cut), and a line in their place says how many.
	max int

	mu      sync.Mutex
	pending bytes.Buffer
	head    []byte // the batch's first line, before the ones left out
	skipped int    // lines left out of the batch
	kept    bytes.Buffer
	plan    *stack.Plan
	done    chan struct{}
	stopped chan struct{}
}

func newEventWriter(ctx context.Context, event, id string, limit int) *eventWriter {
	w := &eventWriter{ctx: ctx, event: event, id: id, limit: limit, done: make(chan struct{}), stopped: make(chan struct{})}
	go w.loop()
	return w
}

func (w *eventWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending.Write(p)
	if w.max > 0 && w.pending.Len() > w.max {
		w.cut()
	}
	if remaining := w.limit - w.kept.Len(); remaining > 0 {
		w.kept.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

// Plan tells the window what the task will do (stack.Planner).
func (w *eventWriter) Plan(p stack.Plan) {
	w.mu.Lock()
	if w.plan != nil {
		p = w.plan.Merge(p)
	}
	w.plan = &p
	w.mu.Unlock()
	emit(w.ctx, "task:plan", map[string]any{"id": w.id, "plan": p})
}

func (w *eventWriter) planned() *stack.Plan {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.plan
}

func (w *eventWriter) loop() {
	defer close(w.stopped)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			w.flush()
		case <-w.done:
			w.flush()
			return
		}
	}
}

// maxLogBatch are the most bytes of a service's log sent at a time (each 100 ms): some 2,000 lines,
// 20,000 a second. More would keep the app's window busy showing them.
const maxLogBatch = 256 << 10

// cut leaves out the oldest whole lines pending, down to half of max. The batch's first line stays:
// it can be the end of one the last batch began.
func (w *eventWriter) cut() {
	b := w.pending.Bytes()
	if w.head == nil {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return
		}
		w.head = append([]byte{}, b[:i+1]...)
		b = b[i+1:]
	}
	from := len(b) - w.max/2
	if from < 0 {
		from = 0
	}
	j := bytes.IndexByte(b[from:], '\n')
	if j < 0 {
		// One line past max: it waits for its end.
		rest := append([]byte{}, b...)
		w.pending.Reset()
		w.pending.Write(rest)
		return
	}
	upto := from + j + 1
	w.skipped += bytes.Count(b[:upto], []byte{'\n'})
	rest := append([]byte{}, b[upto:]...)
	w.pending.Reset()
	w.pending.Write(rest)
}

func (w *eventWriter) flush() {
	w.mu.Lock()
	text := string(w.head)
	if w.skipped > 0 {
		text += fmt.Sprintf("… %d lines left out: the log writes faster than they can be shown …\n", w.skipped)
	}
	text += w.pending.String()
	w.pending.Reset()
	w.head, w.skipped = nil, 0
	w.mu.Unlock()
	if text != "" {
		emit(w.ctx, w.event, map[string]string{"id": w.id, "text": text})
	}
}

func (w *eventWriter) Close() {
	select {
	case <-w.done:
	default:
		close(w.done)
	}
	<-w.stopped
}

func (w *eventWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.kept.String()
}

// --- settings ------------------------------------------------------------------------------------

type Settings struct {
	Workspace     string `json:"workspace"`
	Notifications bool   `json:"notifications"`
	// Docker's own view was chosen over the workspaces: the next start opens none.
	DockerView bool `json:"dockerView,omitempty"`
	// The Docker environment in use before a workspace on a server was opened (onserver.go).
	EngineBefore string `json:"engineBefore,omitempty"`
	// Closing the window hides it in the tray (where there is one); on unless turned off.
	KeepInTray bool `json:"keepInTray"`
	// The notification telling where the hidden window went was sent once.
	TrayHinted bool `json:"trayHinted,omitempty"`
	// Local domains (*.localhost for each running container): off, and their port (0: 7080).
	DomainsOff  bool `json:"domainsOff,omitempty"`
	DomainsPort int  `json:"domainsPort,omitempty"`
	// The window's theme (appearance.js): dark (""), light or system.
	Theme string `json:"theme,omitempty"`
	// The dark theme's colors (palettes in saved.go): "" is Rıhtım's own.
	Palette string `json:"palette,omitempty"`
	// The text size, px (0: the default), and the code editors' and the logs' own, px over it.
	TextSize   int `json:"textSize,omitempty"`
	EditorZoom int `json:"editorZoom,omitempty"`
	LogZoom    int `json:"logZoom,omitempty"`
	// The mascot that walks on the window, once something of it was changed.
	Pet *pet.Config `json:"pet,omitempty"`
	// The keys changed in the keymap (keymap.js), by action; an empty list is an action without a key.
	Keymap map[string][]string `json:"keymap,omitempty"`
	// The interface's language (i18n.js): en or tr; "" until the window tells it.
	Language string `json:"language,omitempty"`
	// Words the person wants left out of the log and the problem report (diag.go).
	HiddenWords []string `json:"hiddenWords,omitempty"`
	// The project's compose files, relative to the workspace (a compose workspace).
	ComposeFiles []string `json:"composeFiles"`
	// rihtim.yaml defines the services itself (an older import) and the folder has a compose file:
	// imported again in place, docker compose reads the project as it is.
	Migratable bool `json:"migratable"`
}

// --- workspaces: list, import, export --------------------------------------------------------------

// Workspaces are the workspaces this machine knows, the last opened first.
func (a *App) Workspaces() []workspaces.Entry {
	return workspaces.List()
}

// OpenWorkspace switches to a workspace.
func (a *App) OpenWorkspace(root string) (WorkspaceInfo, error) {
	found, err := stack.Find(root)
	if err != nil {
		return a.Workspace(), err
	}
	if err := a.open(found); err != nil {
		return a.Workspace(), err
	}
	a.watcher.poke()
	return a.Workspace(), nil
}

// CloseWorkspace leaves the open workspace for Docker's own view. Nothing of it is stopped: its
// containers and the tasks under way go on, and opening it again shows them as they are.
func (a *App) CloseWorkspace() (WorkspaceInfo, error) {
	if err := a.held(); err != nil {
		return a.Workspace(), err
	}
	a.mu.Lock()
	if a.stack != nil {
		a.left = a.stack
	}
	a.settings.DockerView = true
	a.mu.Unlock()
	a.leaveWorkspace()
	return a.Workspace(), nil
}

// dockerView: the developer left the workspaces for Docker's own view.
func (a *App) dockerView() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings.DockerView
}

// watched is the workspace whose services are watched: the open one or, away, the one left for
// Docker's own view.
func (a *App) watched() (s *stack.Stack, away bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stack != nil {
		return a.stack, false
	}
	return a.left, a.left != nil
}

// forget stops watching the workspace left, when it is root.
func (a *App) forget(root string) {
	a.mu.Lock()
	was := a.left != nil && samePath(a.left.Root, root)
	if was {
		a.left = nil
		a.settings.Workspace = ""
	}
	a.mu.Unlock()
	if was {
		a.saveSettings()
	}
}

func (a *App) RemoveWorkspace(root string) error {
	a.forget(root)
	return workspaces.Remove(root)
}

// PlanDeleteWorkspace tells what deleting a workspace takes away, deleting nothing: shown in the
// question asked first.
func (a *App) PlanDeleteWorkspace(root string) (WorkspaceDeletion, error) {
	d, err := workspaces.PlanDelete(root)
	if err != nil {
		return WorkspaceDeletion{Deletion: d}, err
	}
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	on, err := a.deletedOn(&d)
	if err != nil {
		return WorkspaceDeletion{Deletion: d}, err
	}
	plan := WorkspaceDeletion{Deletion: d, Open: a.isOpen(d.Root), Running: runningOf(ctx, d)}
	if on != nil {
		_, plan.ServerName = a.serverName(on)
		plan.ServerCopy = on.ServerCopy()
	}
	if s, err := snapshot.For(d.Root); err == nil {
		list, _ := s.List()
		plan.Snapshots = len(list)
		backups, _ := s.ListBackups()
		plan.DatabaseBackups = len(backups)
	}
	return plan, nil
}

// WorkspaceDeletion is what deleting a workspace takes away, and what it stops first.
type WorkspaceDeletion struct {
	workspaces.Deletion
	// It is the open workspace: it is closed first (its running tasks stopped).
	Open bool `json:"open"`
	// Its running containers: stopped first.
	Running []string `json:"running"`
	// How many snapshots and backups of its databases it has: deleted with it.
	Snapshots       int `json:"snapshots"`
	DatabaseBackups int `json:"databaseBackups"`
	// The server it runs on, and its files' copy there: deleted with it.
	ServerName string `json:"serverName,omitempty"`
	ServerCopy string `json:"serverCopy,omitempty"`
}

// isOpen tells whether root is the open workspace.
func (a *App) isOpen(root string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stack != nil && strings.EqualFold(filepath.Clean(a.stack.Root), filepath.Clean(root))
}

// runningOf are the running containers of a workspace's compose project ("" when another
// workspace runs it too: they are kept).
func runningOf(ctx context.Context, d workspaces.Deletion) []string {
	if d.Project == "" || d.SharedWith != "" {
		return nil
	}
	list, err := docker.Containers(ctx)
	if err != nil {
		return nil
	}
	var names []string
	for _, c := range list {
		if c.Project == d.Project && (c.State == "running" || c.State == "restarting") {
			names = append(names, c.Name)
		}
	}
	return names
}

// closeWorkspace closes the open workspace: its running tasks are stopped, and no workspace is
// open after it.
func (a *App) closeWorkspace() {
	a.mu.Lock()
	for _, t := range a.tasks {
		if t.Running && t.cancel != nil {
			t.cancel()
		}
	}
	a.settings.Workspace = ""
	a.mu.Unlock()
	a.leaveWorkspace()
}

// leaveWorkspace: no workspace is open after it, and what was opened into it is closed.
func (a *App) leaveWorkspace() {
	a.chaos.Close()
	a.spring.Close()
	a.browser.Close()
	a.mu.Lock()
	a.stack = nil
	a.mu.Unlock()
	a.closePanels(panelsOf(""))
	a.saveSettings()
	windowTitle(a.ctx, "Rıhtım")
	a.trayWorkspace("")
}

// WorkspaceDeleted is what DeleteWorkspace did, and the workspace open after it.
type WorkspaceDeleted struct {
	docker.ProjectPurged
	// The running containers stopped before they were removed.
	Stopped []string `json:"stopped"`
	// It was the open workspace, and is closed.
	Closed bool `json:"closed"`
	// Backup jobs left with no volume, deleted.
	BackupJobs []string `json:"backupJobs"`
	// What could not be removed (Docker not running...): the rest is removed all the same.
	Warnings  []string      `json:"warnings"`
	Workspace WorkspaceInfo `json:"workspace"`
}

// DeleteWorkspace deletes a workspace and all it left: its compose project's containers, networks,
// volumes and built images, its backup jobs, its folder (or, in a project's own folder, only
// Rıhtım's files) and its place in the list. The open one is closed first.
func (a *App) DeleteWorkspace(root string) (WorkspaceDeleted, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return WorkspaceDeleted{}, busy
	}
	defer done()
	started := time.Now()
	var res WorkspaceDeleted
	d, err := workspaces.PlanDelete(root)
	if err != nil {
		return res, err
	}
	if len(d.Variants) > 0 {
		return res, fmt.Errorf("delete its variants first: %s", strings.Join(d.Variants, ", "))
	}
	ctx, cancel := a.withTimeout(10 * time.Minute)
	defer cancel()
	on, err := a.deletedOn(&d)
	if err != nil {
		return res, err
	}
	defer func() {
		if a.watcher != nil {
			a.watcher.poke()
		}
		if a.collector != nil {
			a.collector.TriggerNow()
		}
	}()

	// What it is doing now, for the screen locked while it deletes.
	step := func(text string) { emit(a.ctx, "wsdelete:step", text) }
	// The open workspace is closed first: nothing runs in it or reads its folder while it goes.
	if a.isOpen(d.Root) {
		step(i18n.T("Closing the workspace…"))
		a.closeWorkspace()
		res.Closed = true
	}
	a.forget(d.Root)
	// Its running services are stopped (then removed with the rest).
	running := runningOf(ctx, d)

	var volumes []string
	switch {
	case d.Project == "":
	case d.SharedWith != "":
		res.Warnings = append(res.Warnings, i18n.F("Its containers and volumes are kept: %s runs the same compose project, %s.", d.SharedWith, d.Project))
	default:
		volumes, _ = docker.ProjectVolumes(ctx, d.Project)
		if len(running) > 0 {
			step(i18n.F("Stopping the running services (%d) and removing containers, volumes and images…", len(running)))
		} else {
			step(i18n.T("Removing containers, volumes and images…"))
		}
		purged, err := docker.PurgeProject(ctx, d.Project, func(id string) {
			if a.guardrails != nil {
				a.guardrails.MarkUserAction(id)
			}
		})
		res.ProjectPurged = purged
		removed := map[string]bool{}
		for _, c := range purged.Containers {
			removed[c] = true
		}
		for _, c := range running {
			if removed[c] {
				res.Stopped = append(res.Stopped, c)
			}
		}
		if err != nil {
			res.Warnings = append(res.Warnings, "Docker: "+i18n.Error(err.Error()))
		}
	}
	if d.Project != "" && d.SharedWith == "" && a.backups != nil {
		step(i18n.T("Removing backup jobs…"))
		gone := map[string]bool{}
		for _, v := range volumes {
			gone[v] = true
		}
		jobs, err := a.backups.ForgetVolumes(func(v string) bool {
			return gone[v] || strings.HasPrefix(v, d.Project+"_")
		})
		res.BackupJobs = jobs
		if err != nil {
			res.Warnings = append(res.Warnings, i18n.F("Backup jobs: %s", i18n.Error(err.Error())))
		}
	}

	if on != nil {
		step(i18n.T("Deleting the copy on the server…"))
		if err := on.DeleteServerCopy(ctx); err != nil {
			res.Warnings = append(res.Warnings, i18n.Error(err.Error()))
		}
	}
	if d.WholeFolder {
		step(i18n.T("Deleting the folder…"))
	} else {
		step(i18n.T("Deleting Rıhtım's files…"))
	}
	err = workspaces.DeleteFiles(d)
	if err == nil {
		if err := snapshot.DeleteAll(d.Root); err != nil {
			res.Warnings = append(res.Warnings, i18n.F("Snapshots: %s", i18n.Error(err.Error())))
		}
	}
	status, detail := "ok", fmt.Sprintf("%d stopped, %d containers, %d volumes, %d images", len(res.Stopped), len(res.Containers), len(res.Volumes), len(res.Images))
	if err != nil {
		status, detail = "error", err.Error()
	} else if len(res.Warnings) > 0 {
		detail += "; " + strings.Join(res.Warnings, "; ")
	}
	a.recordAudit("delete", "workspace:"+d.Name, status, time.Since(started), detail)
	if on != nil {
		_ = a.engineFor(nil)
	}
	res.Workspace = a.Workspace()
	return res, err
}

// ChooseImportSource asks for what a new workspace is made from: a project folder (kind "folder"; one
// that is a workspace already is opened; kind "link": it is opened where it is) or a compose file or bundle (kind "file").
func (a *App) ChooseImportSource(kind string) (string, error) {
	if kind == "link" {
		return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: i18n.T("The project's folder (the one with docker-compose.yml)")})
	}
	if kind == "folder" {
		return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: i18n.T("A docker compose project, or a workspace to open")})
	}
	return openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: i18n.T("A compose file, or a Rıhtım bundle (.zip)"),
		Filters: []runtime.FileFilter{
			{DisplayName: i18n.T("Compose files and bundles (*.yml, *.yaml, *.zip)"), Pattern: "*.yml;*.yaml;*.zip"},
		},
	})
}

// ChooseFolder asks for a folder (where to put a workspace).
func (a *App) ChooseFolder(title string) (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title, CanCreateDirectories: true})
}

// ImportSource is what a path to import holds.
type ImportSource struct {
	Path      string              `json:"path"`
	Zip       bool                `json:"zip"`
	Detection *importer.Detection `json:"detection"`
	// The new workspace's folder, by default: under the workspaces folder.
	Target string `json:"target"`
	Home   string `json:"home"`
	// Opened where it is: what docker compose up runs in the folder, and what of it runs now; and the
	// workspace that is linked to the folder already.
	Up     *importer.Up `json:"up,omitempty"`
	Linked string       `json:"linked,omitempty"`
	// A bundle: the values it was made without, and the files that did not go into it.
	Needs   []bundle.Need `json:"needs,omitempty"`
	Missing []string      `json:"missing,omitempty"`
}

// InspectImport tells what a path to import is: a bundle, or a project and its compose files.
func (a *App) InspectImport(path string) (ImportSource, error) {
	if bundle.IsZip(path) {
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		src := ImportSource{Path: path, Zip: true, Target: workspaces.FreeFolder(workspaces.Home(), importer.ProjectName(name)), Home: workspaces.Home()}
		if m, err := bundle.ReadManifest(path); err != nil {
			return src, err
		} else if m != nil {
			src.Needs, src.Missing = m.Needs, m.Missing
		}
		return src, nil
	}
	d, err := importer.Detect(path)
	if err != nil {
		return ImportSource{Path: path, Detection: d}, err
	}
	src := ImportSource{Path: path, Detection: d, Target: workspaces.FreeFolder(workspaces.Home(), d.Name), Home: workspaces.Home()}
	if len(d.Candidates) > 0 {
		ctx, cancel := a.withTimeout(10 * time.Second)
		defer cancel()
		up := importer.UpWith(ctx, d)
		src.Up, src.Linked = &up, workspaces.LinkedTo(d.ProjectDir)
	}
	return src, nil
}

// WorkspaceFolder is the folder a new workspace named name is made in, by default: a free folder of
// the workspaces folder with the workspace's own name.
func (a *App) WorkspaceFolder(name string) string {
	return workspaces.FreeFolder(workspaces.Home(), importer.ProjectName(name))
}

// PlanImport works an import out without writing anything: the services, the gateway, rihtim.yaml.
func (a *App) PlanImport(opts importer.Options) (*importer.Plan, error) {
	return importer.Make(opts)
}

// ImportStep is one event of a workspace being created, for the screen that follows it
// ("import:progress"). Step is read, unpack, list, copy, write, open or load; State is run, done or
// error; At is the time since it began, in milliseconds.
type ImportStep struct {
	importer.Progress
	State string `json:"state"`
	At    int64  `json:"at"`
	// How long the step took, in milliseconds (State done or error).
	Took int64 `json:"took,omitempty"`
}

// importRun is the creation under way: CancelImport stops it.
var importRun struct {
	sync.Mutex
	cancel context.CancelFunc
}

// CancelImport stops the workspace being created; what it wrote so far is removed.
func (a *App) CancelImport() {
	importRun.Lock()
	defer importRun.Unlock()
	if importRun.cancel != nil {
		importRun.cancel()
	}
}

// ApplyImport makes the workspace and opens it. A bundle is unpacked into opts.Target. Each step,
// with how long it took, goes to the window as import:progress.
func (a *App) ApplyImport(opts importer.Options) (info WorkspaceInfo, err error) {
	ctx, cancel := context.WithCancel(a.ctx)
	importRun.Lock()
	importRun.cancel = cancel
	importRun.Unlock()
	defer func() {
		importRun.Lock()
		importRun.cancel = nil
		importRun.Unlock()
		cancel()
	}()

	started := time.Now()
	emit := func(e ImportStep) {
		e.At = time.Since(started).Milliseconds()
		if a.ctx != nil {
			emit(a.ctx, "import:progress", e)
		}
	}
	var current string
	var stepStart time.Time
	begin := func(step, text string) {
		current, stepStart = step, time.Now()
		emit(ImportStep{Progress: importer.Progress{Step: step, Text: text}, State: "run"})
	}
	end := func(text string) {
		emit(ImportStep{Progress: importer.Progress{Step: current, Text: text}, State: "done", Took: time.Since(stepStart).Milliseconds()})
	}
	defer func() {
		status, detail := "ok", opts.Source
		if err != nil {
			status, detail = "error", err.Error()
			if errors.Is(err, context.Canceled) {
				err = errors.New("cancelled: what was written is removed")
			}
			emit(ImportStep{Progress: importer.Progress{Step: current, Text: i18n.Error(err.Error())}, State: "error", Took: time.Since(stepStart).Milliseconds()})
		}
		a.recordAudit("create", "workspace:"+opts.Source, status, time.Since(started), detail)
	}()

	if bundle.IsZip(opts.Source) {
		if opts.Target == "" {
			return a.Workspace(), errors.New("a bundle needs a folder to be unpacked into")
		}
		begin("unpack", "Unpacking "+opts.Source+" into "+opts.Target)
		m, err := bundle.Extract(opts.Source, opts.Target, false)
		if err != nil {
			return a.Workspace(), err
		}
		if err := bundle.Fill(opts.Target, m, opts.Values); err != nil {
			// Unpacked anew the next time: the folder must be empty for it.
			_ = os.RemoveAll(opts.Target)
			return a.Workspace(), err
		}
		end("")
		if config.FileIn(opts.Target) != "" {
			if opts.Name != "" {
				if err := importer.Rename(opts.Target, opts.Name); err != nil {
					return a.Workspace(), err
				}
			}
			if err := makeOn(opts.Target, opts.Engine); err != nil {
				return a.Workspace(), err
			}
			return a.openImported(opts.Target, begin, end)
		}
		// A compose project: imported where it was unpacked (a copy already).
		if err := bundle.EnvFromExample(opts.Target); err != nil {
			return a.Workspace(), err
		}
		opts.Source, opts.Target, opts.InPlace = opts.Target, "", true
	}
	opts.NoPreview = true
	begin("read", i18n.T("Reading the project with docker compose config"))
	plan, err := importer.Make(opts)
	if err != nil {
		return a.Workspace(), err
	}
	end(i18n.F("%d services, compose files: %s", len(plan.Services), strings.Join(plan.Files, ", ")))
	if err := ctx.Err(); err != nil {
		return a.Workspace(), err
	}
	if plan.InPlace || plan.Link {
		begin("write", i18n.F("Writing rihtim.yaml into %s", plan.Target))
	} else {
		begin("list", i18n.F("Listing the files to copy into %s", plan.Target))
	}
	root, err := importer.ApplyWith(ctx, plan, func(pr importer.Progress) {
		if pr.Step != current {
			// The importer moved on: list → copy → write.
			end("")
			begin(pr.Step, "")
		}
		emit(ImportStep{Progress: pr, State: "run"})
	})
	if err != nil {
		return a.Workspace(), err
	}
	end("")
	if err := makeOn(root, opts.Engine); err != nil {
		return a.Workspace(), err
	}
	return a.openImported(root, begin, end)
}

// openImported opens the workspace just made, and reads it once (docker compose config in its own
// folder) so that the window finds it read.
func (a *App) openImported(root string, begin func(step, text string), end func(text string)) (WorkspaceInfo, error) {
	begin("open", i18n.F("Opening %s", root))
	found, err := stack.Find(root)
	if err != nil {
		return a.Workspace(), err
	}
	if err := a.open(found); err != nil {
		return a.Workspace(), err
	}
	if a.watcher != nil {
		a.watcher.poke()
	}
	end("")
	begin("load", i18n.T("Loading the workspace (docker compose config in its folder) and asking Docker"))
	info := a.Workspace()
	if info.Error != "" {
		return info, errors.New(info.Error)
	}
	end(info.Project)
	return info, nil
}

// PreviewZip is what a bundle of the workspace takes out: its passwords and keys, by name.
func (a *App) PreviewZip() (bundle.Report, error) {
	s, err := a.current()
	if err != nil {
		return bundle.Report{}, err
	}
	return bundle.Preview(s.Root)
}

// ExportZip saves the workspace as a bundle where the developer says; returns its path. seen is the
// report they were shown (its ID), choices what they said of its questions.
func (a *App) ExportZip(seen string, choices map[string]bool) (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	if seen == "" {
		return "", bundle.ErrChanged
	}
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	path, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           i18n.T("Export the workspace as a bundle"),
		DefaultFilename: c.Project + ".zip",
		Filters:         []runtime.FileFilter{{DisplayName: "Zip (*.zip)", Pattern: "*.zip"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".zip") {
		path += ".zip"
	}
	if _, _, err = bundle.ExportZip(s.Root, path, version, bundle.ZipOptions{Seen: seen, Choices: choices}); err != nil {
		return "", err
	}
	return path, nil
}

// ComposeExport is an exported compose project: its folder ("": none chosen), and what runs it there.
type ComposeExport struct {
	Dir     string `json:"dir"`
	Command string `json:"command"`
}

// ExportCompose writes the workspace as a plain docker compose project into a new folder under
// the one the developer picks.
func (a *App) ExportCompose() (ComposeExport, error) {
	s, err := a.current()
	if err != nil {
		return ComposeExport{}, err
	}
	c, st, err := s.Load()
	if err != nil {
		return ComposeExport{}, err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: i18n.T("Where to write the compose project (a new folder is made in it)"), CanCreateDirectories: true})
	if err != nil || dir == "" {
		return ComposeExport{}, err
	}
	dest := filepath.Join(dir, c.Project+"-compose")
	for i := 2; ; i++ {
		if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) {
			break
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s-compose-%d", c.Project, i))
	}
	_, err = bundle.ExportCompose(c, st, dest)
	return ComposeExport{Dir: dest, Command: bundle.RunCommand(c)}, err
}

// RevealPath opens a folder (or a file's folder) in the file manager.
func (a *App) RevealPath(path string) {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		path = filepath.Dir(path)
	}
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	_ = cmd.Start()
}

func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "settings.json")
}

func loadSettings() Settings {
	s := Settings{Notifications: true, KeepInTray: true}
	if data, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

// saveSettings writes the settings as they are now: of two changes at once, the last write has both.
func (a *App) saveSettings() {
	a.saving.Lock()
	defer a.saving.Unlock()
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	writeSettings(s)
}

func writeSettings(s Settings) {
	path := settingsPath()
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	data, _ := json.MarshalIndent(s, "", "  ")
	_ = files.Replace(path, data, 0o644)
}

// --- switch: how a service runs on the developer's machine ------------------------------------------

// LocalRun is a service's switch, local_port and host_env: rihtim.yaml's, with the Switch tab's over them.
func (a *App) LocalRun(name string) (stack.LocalRun, error) {
	s, err := a.current()
	if err != nil {
		return stack.LocalRun{}, err
	}
	return s.LocalRun(name)
}

// SaveLocalRun keeps them in Rıhtım's own state, over rihtim.yaml, which is not written; the watcher
// brings a running stack up to it, as it does for a change of rihtim.yaml.
func (a *App) SaveLocalRun(name string, in stack.LocalRunInput, root string) error {
	done, busy := a.beginChange()
	if busy != nil {
		return busy
	}
	defer done()
	s, err := a.forSave(root)
	if err != nil {
		return err
	}
	if err := s.SaveLocalRun(name, in); err != nil {
		return err
	}
	a.watcher.poke()
	return nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
