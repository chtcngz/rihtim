package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/device-management-dev-env/internal/config"
	"github.com/chtcngz/device-management-dev-env/internal/stack"
)

// App is what the frontend calls (window.go.main.App). Long operations return at once with a task
// id; their output and end arrive as events (task:output, task:done).
type App struct {
	ctx context.Context

	mu       sync.Mutex
	stack    *stack.Stack
	settings Settings
	tasks    map[string]*task
	logs     map[string]context.CancelFunc
	nextID   int

	watcher *watcher
}

func NewApp() *App {
	return &App{tasks: map[string]*task{}, logs: map[string]context.CancelFunc{}}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.settings = loadSettings()
	if err := runtime.InitializeNotifications(ctx); err != nil {
		runtime.LogWarningf(ctx, "notifications unavailable: %v", err)
	}
	if root := a.initialWorkspace(); root != "" {
		_ = a.open(root)
	}
	a.watcher = newWatcher(a)
	go a.watcher.run(ctx)
}

func (a *App) shutdown(context.Context) {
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

func (a *App) secondInstance(options.SecondInstanceData) {
	runtime.WindowUnminimise(a.ctx)
	runtime.Show(a.ctx)
}

// The workspace last used, else the one around the program or the current directory.
func (a *App) initialWorkspace() string {
	for _, dir := range []string{a.settings.Workspace, os.Getenv("DEVENV_HOME"), exeDir(), cwd()} {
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
	s, err := stack.Open(root)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.stack = s
	a.settings.Workspace = s.Root
	settings := a.settings
	a.mu.Unlock()
	saveSettings(settings)
	runtime.WindowSetTitle(a.ctx, "devenv — "+s.Root)
	return nil
}

func (a *App) current() (*stack.Stack, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stack == nil {
		return nil, errors.New("no workspace: choose the folder with devenv.yaml")
	}
	return a.stack, nil
}

// --- workspace -----------------------------------------------------------------------------------

type WorkspaceInfo struct {
	Root       string `json:"root"`
	Project    string `json:"project"`
	GatewayURL string `json:"gatewayUrl"`
	Developer  string `json:"developer"`
	Version    string `json:"version"`
	// Why the workspace cannot be used: no workspace, or devenv.yaml does not load.
	Error         string `json:"error"`
	DockerError   string `json:"dockerError"`
	Notifications bool   `json:"notifications"`
}

func (a *App) Workspace() WorkspaceInfo {
	info := WorkspaceInfo{Version: version, Notifications: a.settings.Notifications}
	s, err := a.current()
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Root = s.Root
	c, _, err := s.Load()
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Project = c.Project
	info.GatewayURL = fmt.Sprintf("http://localhost:%d/", c.Gateway.Port)
	info.Developer = c.Vars[config.DeveloperVar]
	if err := stack.CheckDocker(a.ctx); err != nil {
		info.DockerError = err.Error()
	}
	return info
}

// ChooseWorkspace asks for the folder with devenv.yaml.
func (a *App) ChooseWorkspace() (WorkspaceInfo, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "The folder with devenv.yaml (the dev-env checkout)",
		DefaultDirectory: a.settings.Workspace,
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

func (a *App) SetNotifications(on bool) {
	a.mu.Lock()
	a.settings.Notifications = on
	settings := a.settings
	a.mu.Unlock()
	saveSettings(settings)
}

// --- status --------------------------------------------------------------------------------------

func (a *App) Status() ([]stack.ServiceStatus, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	return s.Status(ctx)
}

func (a *App) Stats() (map[string]stack.Stats, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	return s.Stats(ctx)
}

// --- operations, as tasks ------------------------------------------------------------------------

type task struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Service string    `json:"service"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	Error   string    `json:"error"`
	Running bool      `json:"running"`
	// Announced when it ends: a build takes long enough to look away.
	Notify bool `json:"notify"`

	cancel context.CancelFunc
	out    *eventWriter
}

// Tasks are the operations of this session, the latest first, without their output.
func (a *App) Tasks() []task {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]task, 0, len(a.tasks))
	for _, t := range a.tasks {
		out = append(out, *t)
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
	s, err := a.current()
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	for _, t := range a.tasks {
		if t.Running && service != "" && (t.Service == service || t.Service == "*") {
			a.mu.Unlock()
			return "", fmt.Errorf("%s is busy: %s", service, t.Title)
		}
	}
	a.nextID++
	id := fmt.Sprintf("t%d", a.nextID)
	ctx, cancel := context.WithCancel(a.ctx)
	t := &task{ID: id, Title: title, Service: service, Started: time.Now(), Running: true, Notify: notify, cancel: cancel}
	t.out = newEventWriter(a.ctx, "task:output", id, 4<<20)
	a.tasks[id] = t
	a.mu.Unlock()

	runtime.EventsEmit(a.ctx, "task:start", *t)
	go func() {
		err := op(ctx, s, t.out)
		cancelled := ctx.Err() != nil
		t.out.Close()
		cancel()
		a.mu.Lock()
		t.Running = false
		t.Ended = time.Now()
		if err != nil {
			t.Error = err.Error()
			if cancelled {
				t.Error = "cancelled"
			}
		}
		done := *t
		a.mu.Unlock()
		runtime.EventsEmit(a.ctx, "task:done", done)
		if done.Notify || done.Error != "" {
			body := "Done in " + done.Ended.Sub(done.Started).Round(time.Second).String()
			if done.Error != "" {
				body = firstLine(done.Error)
			}
			a.notify(done.ID, done.Title+map[bool]string{true: " failed", false: " finished"}[done.Error != ""], body)
		}
		a.watcher.poke()
	}()
	return id, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func (a *App) Up() (string, error) {
	return a.start("Start the stack", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Up(ctx, out)
	})
}

func (a *App) Down() (string, error) {
	return a.start("Stop the stack", "*", false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Down(ctx, out)
	})
}

func (a *App) Reset() (string, error) {
	return a.start("Reset the stack (data deleted)", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Reset(ctx, out)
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
	return a.start("Stop "+name, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Stop(ctx, out, name)
	})
}

func (a *App) Restart(name string) (string, error) {
	return a.start("Restart "+name, name, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Restart(ctx, out, name)
	})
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

// SetEnv changes container variables (null: back to devenv.yaml's) and recreates the container.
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
}

// DockerEnv is a service's container environment: devenv.yaml's, with the developer's changes.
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
		out = append(out, EnvVar{Key: p.Key, Value: p.Value, Base: base, InBase: inBase, Overridden: overridden})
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
		Dotenv:    stack.FormatEnv(env, "\n"),
		IntelliJ:  stack.FormatEnv(env, ";"),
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
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: suggestedName})
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, []byte(text), 0o644)
}

// Confirm asks a yes/no question in a native dialog.
func (a *App) Confirm(title, message string) bool {
	answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		Buttons:       []string{"Yes", "No"},
		DefaultButton: "No",
		CancelButton:  "No",
	})
	return err == nil && answer == "Yes"
}

func (a *App) OpenURL(url string) {
	runtime.BrowserOpenURL(a.ctx, url)
}

// --- configuration -------------------------------------------------------------------------------

type ConfigFiles struct {
	Devenv  string `json:"devenv"`
	Env     string `json:"env"`
	Example string `json:"example"`
	Root    string `json:"root"`
}

func (a *App) ReadConfig() (ConfigFiles, error) {
	s, err := a.current()
	if err != nil {
		return ConfigFiles{}, err
	}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(s.Root, name))
		return string(data)
	}
	return ConfigFiles{Devenv: read(config.FileName), Env: read(config.EnvFile), Example: read(config.EnvExample), Root: s.Root}, nil
}

// CheckConfig validates devenv.yaml and .env as given, without saving them.
func (a *App) CheckConfig(devenv, env string) error {
	s, err := a.current()
	if err != nil {
		return err
	}
	_, err = parseConfig(s.Root, devenv, env)
	return err
}

// SaveConfig saves devenv.yaml and .env once they are valid together. The stack takes them on the
// next operation; running containers are not touched.
func (a *App) SaveConfig(devenv, env string) error {
	s, err := a.current()
	if err != nil {
		return err
	}
	if _, err := parseConfig(s.Root, devenv, env); err != nil {
		return err
	}
	for name, content := range map[string]string{config.FileName: devenv, config.EnvFile: env} {
		// .env holds keys: readable by its owner only.
		perm := os.FileMode(0o644)
		if name == config.EnvFile {
			perm = 0o600
		}
		if err := os.WriteFile(filepath.Join(s.Root, name), []byte(content), perm); err != nil {
			return err
		}
	}
	a.watcher.poke()
	return nil
}

func parseConfig(root, devenv, env string) (*config.Config, error) {
	dotenv, err := config.ParseDotenv(strings.NewReader(env))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", config.EnvFile, err)
	}
	return config.Parse([]byte(devenv), root, config.Vars(dotenv, os.Environ()))
}

// --- logs ----------------------------------------------------------------------------------------

// StartLogs streams a service's log as logs:output events until StopLogs, each line after Docker's
// timestamp (OlderLogs goes by it); logs:end tells that the stream ended by itself (the container
// stopped).
func (a *App) StartLogs(name string, tail int) (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	a.nextID++
	id := fmt.Sprintf("l%d", a.nextID)
	ctx, cancel := context.WithCancel(a.ctx)
	a.logs[id] = cancel
	a.mu.Unlock()
	go func() {
		out := newEventWriter(a.ctx, "logs:output", id, 0)
		err := s.Logs(ctx, out, stack.LogOptions{Follow: true, Tail: tail, Timestamps: true, NoPrefix: true}, name)
		out.Close()
		ended := ctx.Err() == nil
		a.mu.Lock()
		delete(a.logs, id)
		a.mu.Unlock()
		cancel()
		if ended {
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			runtime.EventsEmit(a.ctx, "logs:end", map[string]string{"id": id, "error": msg})
		}
	}()
	return id, nil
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

func (a *App) StopLogs(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cancel := a.logs[id]; cancel != nil {
		cancel()
		delete(a.logs, id)
	}
}

// --- notifications -------------------------------------------------------------------------------

func (a *App) notify(id, title, body string) {
	a.mu.Lock()
	on := a.settings.Notifications
	a.mu.Unlock()
	runtime.EventsEmit(a.ctx, "notice", map[string]string{"title": title, "body": body})
	if !on {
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

	mu      sync.Mutex
	pending bytes.Buffer
	kept    bytes.Buffer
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
	if w.limit > 0 && w.kept.Len() < w.limit {
		w.kept.Write(p)
	}
	return len(p), nil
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

func (w *eventWriter) flush() {
	w.mu.Lock()
	text := w.pending.String()
	w.pending.Reset()
	w.mu.Unlock()
	if text != "" {
		runtime.EventsEmit(w.ctx, w.event, map[string]string{"id": w.id, "text": text})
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
}

func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "devenv", "settings.json")
}

func loadSettings() Settings {
	s := Settings{Notifications: true}
	if data, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func saveSettings(s Settings) {
	path := settingsPath()
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	data, _ := json.MarshalIndent(s, "", "  ")
	_ = os.WriteFile(path, data, 0o644)
}
