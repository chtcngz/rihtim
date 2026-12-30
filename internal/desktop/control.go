package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine"
	"github.com/chtcngz/rihtim/internal/run"
)

const (
	stopTimeout  = 4 * time.Minute // containers get their own time to stop
	readyTimeout = 6 * time.Minute // the first start after a change can be slow
)

// Open finds what runs the engine c on this computer. Backups go under dir.
func Open(dir string, threads, memoryMB int, c Connected) *Manager {
	home, _ := os.UserHomeDir()
	m := &Manager{Threads: threads, MemoryMB: memoryMB, os: runtime.GOOS, host: c.Host}
	m.Paths.Backups = filepath.Join(dir, "docker-backups")
	app := &desktopApp{}
	installed := false
	switch runtime.GOOS {
	case "windows":
		app.exe = windowsApp()
		m.Paths.Store = storeIn(filepath.Join(os.Getenv("APPDATA"), "Docker"))
		m.Paths.WSL = filepath.Join(home, ".wslconfig")
		installed = app.exe != "" && m.Paths.Store != ""
	case "darwin":
		m.Paths.Store = storeIn(filepath.Join(home, "Library", "Group Containers", "group.com.docker"))
		installed = m.Paths.Store != ""
	default:
		m.Paths.Store = storeIn(filepath.Join(home, ".docker", "desktop"))
		installed = m.Paths.Store != ""
	}
	if installed {
		m.desktopRuns = app.Running
	}
	rancher := &rancherApp{}
	if runtime.GOOS == "windows" {
		rancher.exe = rancherExe()
	}
	m.Kind = kindOf(runtime.GOOS, installed, runtime.GOOS == "linux" && hasDockerd(), ownengine.Installed(),
		rancher.exe != "", rancherLast(filepath.Join(dir, "rancher-last"), c), c)
	if m.Kind != "desktop" {
		m.Paths.Store = ""
	}
	switch m.Kind {
	case "desktop":
		m.control = app
		m.Paths.Daemon = filepath.Join(home, ".docker", "daemon.json")
	case "rancher":
		m.control = rancher
	case "own":
		m.control = newOwnEngine(&wslEngine{engine: c, wsl: runWSL, leave: leaveWSL}, c.App)
		m.Paths.Daemon = wslDaemon
	case "wsl":
		m.control = &wslEngine{engine: c, memory: filepath.Join(dir, "wsl-engine.json"), wsl: runWSL, leave: leaveWSL}
		m.Paths.Daemon = wslDaemon
	case "engine":
		config, err := os.UserConfigDir()
		rootless := false
		if err == nil {
			_, err = os.Stat(filepath.Join(config, "systemd", "user", "docker.service"))
			rootless = err == nil
		}
		m.control = &systemEngine{user: rootless}
		m.Paths.Daemon = "/etc/docker/daemon.json"
		if rootless {
			m.Paths.Daemon = filepath.Join(config, "docker", "daemon.json")
		}
	default: // other, none
		m.control = &otherEngine{host: c.Host, up: c.answers()}
	}
	return m
}

// storeIn is Docker Desktop's settings file in dir: settings.json before 4.35.
func storeIn(dir string) string {
	for _, n := range []string{"settings-store.json", "settings.json"} {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func windowsApp() string {
	dirs := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Docker", "Docker"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "DockerDesktop"),
	}
	// Installed elsewhere: docker.exe is in its resources\bin.
	if p, err := exec.LookPath("docker"); err == nil {
		dirs = append(dirs, filepath.Dir(filepath.Dir(filepath.Dir(p))))
	}
	for _, d := range dirs {
		p := filepath.Join(d, "Docker Desktop.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Distros are the WSL distributions other than Docker's own, Rancher Desktop's and Rıhtım's.
func Distros(ctx context.Context) []Distro {
	if runtime.GOOS != "windows" {
		return nil
	}
	list, err := wsl(ctx, "--list", "--verbose")
	if err != nil {
		return nil
	}
	// Fails when none runs.
	running, _ := wsl(ctx, "--list", "--running", "--quiet")
	return parseDistros(list, running)
}

func wsl(ctx context.Context, args ...string) (string, error) {
	cmd := run.Command(ctx, "wsl.exe", args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	out, err := cmd.Output()
	// Older ones write UTF-16 whatever is asked; the names are ASCII.
	return strings.ReplaceAll(string(out), "\x00", ""), err
}

func parseDistros(list, running string) []Distro {
	up := map[string]bool{}
	for _, l := range strings.Split(running, "\n") {
		up[strings.TrimSpace(l)] = true
	}
	var out []Distro
	for i, l := range strings.Split(list, "\n") {
		f := strings.Fields(l)
		if i == 0 || len(f) == 0 { // the header
			continue
		}
		d := Distro{Default: f[0] == "*"}
		if d.Default {
			f = f[1:]
		}
		// name, state, version: Docker works with WSL 2 only.
		if len(f) < 3 || f[len(f)-1] != "2" || strings.HasPrefix(f[0], "docker-desktop") || strings.HasPrefix(f[0], "rancher-desktop") || f[0] == ownengine.Distro {
			continue
		}
		d.Name = f[0]
		d.Running = up[d.Name]
		out = append(out, d)
	}
	return out
}

// wait asks every second until done says so.
func wait(ctx context.Context, d time.Duration, done func() bool) bool {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for !done() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return true
}

// cli is what both kinds do with the docker command.
type cli struct{}

func (cli) Ready(ctx context.Context) error {
	ok := wait(ctx, readyTimeout, func() bool {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		v, err := run.Output(c, "", "docker", "version", "--format", "{{.Server.Version}}")
		return err == nil && strings.TrimSpace(v) != ""
	})
	if !ok {
		return fmt.Errorf("Docker was started but does not answer after %s", readyTimeout)
	}
	return nil
}

func (cli) Containers(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := run.Output(ctx, "", "docker", "ps", "--no-trunc", "--format", "{{.ID}} {{.Names}}")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, l := range strings.Split(out, "\n") {
		// Kubernetes starts its own.
		if id, name, ok := strings.Cut(strings.TrimSpace(l), " "); ok && !strings.HasPrefix(name, "k8s_") {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (cli) StartContainers(ctx context.Context, ids []string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return startAll(ids, out, func(id string) error {
		_, err := run.Output(ctx, "", "docker", "start", id)
		return err
	})
}

func startAll(ids []string, out io.Writer, start func(id string) error) error {
	// In the order they were made: what others depend on first (docker ps lists the newest first).
	// One that runs already (a restart policy) is left as it is.
	var failed []error
	for i := len(ids) - 1; i >= 0; i-- {
		if err := start(ids[i]); err != nil {
			// Run with --rm: it went as Docker stopped.
			if strings.Contains(err.Error(), "No such container") {
				continue
			}
			fmt.Fprintln(out, err)
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d did not start: %w", len(failed), len(ids), failed[0])
	}
	return nil
}

// desktopApp is Docker Desktop.
type desktopApp struct {
	cli
	exe string // Windows
}

func (d *desktopApp) Running() bool {
	switch runtime.GOOS {
	case "windows":
		return processRuns("com.docker.backend.exe", "Docker Desktop.exe")
	case "darwin":
		return exec.Command("pgrep", "-f", "com.docker.backend").Run() == nil
	}
	return exec.Command("systemctl", "--user", "is-active", "--quiet", "docker-desktop").Run() == nil
}

func (d *desktopApp) Stop(ctx context.Context) error {
	return quit(ctx, stopTimeout, d.askToQuit, d.Running)
}

func (d *desktopApp) askToQuit(ctx context.Context) error {
	var err error
	switch runtime.GOOS {
	case "windows":
		if cli := filepath.Join(filepath.Dir(d.exe), "DockerCli.exe"); exists(cli) {
			_, err = run.Output(ctx, "", cli, "-Shutdown")
		} else {
			_, err = run.Output(ctx, "", "docker", "desktop", "stop")
		}
	case "darwin":
		_, err = run.Output(ctx, "", "osascript", "-e", `quit app "Docker"`)
	default:
		_, err = run.Output(ctx, "", "systemctl", "--user", "stop", "docker-desktop")
	}
	return err
}

// How long an app whose quit command failed may still take: the command can lose its answer because
// the app is gone.
var quitGrace = 30 * time.Second

// quit asks an app to quit and returns once it has, whatever the command does: Docker Desktop's own
// (DockerCli -Shutdown) stays there long after Docker is gone.
func quit(ctx context.Context, timeout time.Duration, ask func(context.Context) error, running func() bool) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel() // ends the command too
	asked := make(chan error, 1)
	go func() { asked <- ask(ctx) }()
	var failed error
	var grace <-chan time.Time
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for running() {
		select {
		case err := <-asked:
			if err != nil && ctx.Err() == nil {
				failed, grace = err, time.After(quitGrace)
			}
		case <-grace:
			return failed
		case <-ctx.Done():
			return fmt.Errorf("it still runs after %s", timeout)
		case <-tick.C:
		}
	}
	return nil
}

func (d *desktopApp) Start() error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		if d.exe == "" {
			return errors.New("Docker Desktop.exe was not found")
		}
		return launch(d.exe)
	case "darwin":
		cmd = exec.Command("open", "-g", "-a", "Docker")
	default:
		return exec.Command("systemctl", "--user", "start", "docker-desktop").Run()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// launch starts an app and goes on without it. Not run.Command: that would hide its window and end it
// with the task.
func launch(exe string) error {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (d *desktopApp) StopWSL(ctx context.Context) error { return stopWSL(ctx) }

func stopWSL(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err := wsl(ctx, "--shutdown")
	return err
}

// systemEngine is Docker Engine as a systemd service; the system asks for a password when it must.
type systemEngine struct {
	cli
	user bool // rootless
}

func (s *systemEngine) systemctl(args ...string) *exec.Cmd {
	if s.user {
		args = append([]string{"--user"}, args...)
	}
	return exec.Command("systemctl", args...)
}

func (s *systemEngine) do(args ...string) error {
	if out, err := s.systemctl(args...).CombinedOutput(); err != nil {
		return run.Error("systemctl", args, err, string(out))
	}
	return nil
}

func (s *systemEngine) Running() bool {
	return s.systemctl("is-active", "--quiet", "docker.service").Run() == nil
}

func (s *systemEngine) Stop(context.Context) error {
	if s.user {
		return s.do("stop", "docker.service")
	}
	// The socket would start it again at the next docker command.
	return s.do("stop", "docker.socket", "docker.service")
}

func (s *systemEngine) Start() error                  { return s.do("start", "docker.service") }
func (s *systemEngine) StopWSL(context.Context) error { return nil }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
