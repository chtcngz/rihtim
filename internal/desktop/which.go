package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/ownengine"
	"github.com/chtcngz/rihtim/internal/run"
)

// Which engine Rıhtım manages is the one it is connected to. That Docker Desktop is installed says
// nothing of it: with DOCKER_HOST on an engine in WSL, stopping Docker Desktop would stop the wrong one.

const osDesktop = "Docker Desktop" // what Docker Desktop's engine calls its system

// Connected is the engine Rıhtım is connected to on this computer's connection.
type Connected struct {
	Host string
	// DOCKER_HOST gave the address.
	FromEnv bool
	// It is on this computer (its WSL included).
	Local bool
	// The version of this app, whose helper Rıhtım's own engine is run by.
	App string
	// What the engine says of itself; "" when it does not answer.
	ID string
	OS string
	// Ask asks for its ID now; nil: it is not asked.
	Ask func(ctx context.Context) (string, error)
}

func (c Connected) answers() bool { return c.ID != "" || c.OS != "" }

// kindOf tells what runs the engine c. app: Docker Desktop is installed. dockerd: an engine of this
// (Linux) system is. own: Rıhtım's own engine is set up here (internal/ownengine).
// rancher: Rancher Desktop is installed on this Windows. last: it was the one that answered last at
// Docker's usual address, which Docker Desktop and Rıhtım's own engine have too.
func kindOf(goos string, app, dockerd, own, rancher, last bool, c Connected) string {
	usual := c.Local && (!c.FromEnv || desktopHost(c.Host)) && !c.ownPipe()
	switch {
	case goos == "windows" && docker.IsRancher(c.OS):
		if rancher && c.Local {
			return "rancher"
		}
		return "other"
	case rancher && !c.answers() && usual && (last || !app && !own):
		return "rancher"
	case own && c.own(app):
		return "own"
	case c.OS == osDesktop && app:
		return "desktop"
	case c.answers() && goos == "windows" && c.Local && c.OS != osDesktop:
		return "wsl"
	case c.answers() && goos == "linux" && c.Local && c.OS != osDesktop && dockerd:
		return "engine"
	case c.answers():
		return "other"
	// It does not answer: the address is all there is to go by. One DOCKER_HOST gives is not Docker
	// Desktop's, unless it names it.
	case c.FromEnv && !desktopHost(c.Host):
		switch {
		case c.Local && goos == "windows":
			return "wsl"
		case c.Local && goos == "linux" && dockerd:
			return "engine"
		}
		return "other"
	case app:
		return "desktop"
	case goos == "windows":
		return "wsl"
	case goos == "linux" && dockerd:
		return "engine"
	}
	return "none"
}

// own tells whether c is Rıhtım's own engine, on a computer that has it. Docker's usual address is its
// own only without Docker Desktop, and as long as no other engine answers there.
func (c Connected) own(app bool) bool {
	if c.ownPipe() {
		return true
	}
	h := strings.ToLower(filepath.ToSlash(c.Host))
	return !app && strings.HasSuffix(h, "/pipe/docker_engine") && (!c.answers() || strings.HasPrefix(c.OS, "Alpine Linux"))
}

func (c Connected) ownPipe() bool {
	return strings.HasSuffix(strings.ToLower(filepath.ToSlash(c.Host)), "/pipe/rihtim_engine")
}

// ownEngine is Rıhtım's own. Its helper stops and starts it; what is in its distribution is read as in
// any other.
type ownEngine struct {
	*wslEngine
	app string
	// The helper; replaced in tests.
	stop    func(context.Context) error
	start   func(ctx context.Context, app string) error
	running func(context.Context) bool
}

func newOwnEngine(w *wslEngine, app string) *ownEngine {
	w.once.Do(func() { w.distro = ownengine.Distro }) // it is not looked for
	return &ownEngine{wslEngine: w, app: app, stop: ownengine.Stop, start: ownengine.Start,
		running: func(ctx context.Context) bool {
			s := ownengine.Now(ctx).State
			return s == "running" || s == "starting"
		}}
}

func (o *ownEngine) Running() bool { return o.running(context.Background()) }

func (o *ownEngine) Stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	return o.stop(ctx)
}

// Start does not wait; why it does not run is told by Ready.
func (o *ownEngine) Start() error { return nil }

func (o *ownEngine) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	return o.start(ctx, o.app)
}

// inWSL is the engine whose files are in a distribution; nil for the others.
func (m *Manager) inWSL() *wslEngine {
	switch c := m.control.(type) {
	case *wslEngine:
		return c
	case *ownEngine:
		return c.wslEngine
	}
	return nil
}

// Installed tells whether Docker Desktop is on this computer.
func Installed() bool {
	switch runtime.GOOS {
	case "windows":
		return windowsApp() != ""
	case "darwin":
		return exists("/Applications/Docker.app")
	}
	return false
}

// desktopHost tells of the addresses Docker Desktop answers on.
func desktopHost(host string) bool {
	h := strings.ToLower(filepath.ToSlash(host))
	return strings.HasSuffix(h, "/pipe/docker_engine") || strings.Contains(h, "/pipe/dockerdesktop") ||
		strings.Contains(h, "/.docker/desktop/") || strings.HasSuffix(h, "/.docker/run/docker.sock")
}

// otherEngine is one that something else runs (Podman, another computer).
type otherEngine struct {
	cli
	host string
	up   bool
}

func (o *otherEngine) refuse() error {
	return fmt.Errorf("Rıhtım cannot start or stop the engine at %s: it is neither Docker Desktop nor one in this computer's WSL", o.host)
}
func (o *otherEngine) Running() bool                 { return o.up }
func (o *otherEngine) Stop(context.Context) error    { return o.refuse() }
func (o *otherEngine) Start() error                  { return o.refuse() }
func (o *otherEngine) StopWSL(context.Context) error { return o.refuse() }

// wslEngine is a Docker Engine in one of this computer's WSL distributions. Only the engine is
// stopped and started there: the distribution, and every other one, goes on.
type wslEngine struct {
	cli
	engine Connected
	// Where the distribution it was last found in is kept: a stopped engine cannot be asked.
	memory string
	// Runs wsl.exe; replaced in tests.
	wsl func(ctx context.Context, stdin string, args ...string) (string, error)
	// Starts wsl.exe and goes on without it; replaced in tests.
	leave func(args ...string) error

	once   sync.Once
	distro string
	failed error
}

const (
	wslDaemon = "/etc/docker/daemon.json"
	// Run by sh as root, without quotes: they pass through Windows' command line.
	stopScript = `if [ -d /run/systemd/system ]; then systemctl stop docker.socket 2>/dev/null; systemctl stop docker.service; else service docker stop; fi`
	// systemd refuses a fourth start within a minute, which a person can ask for: its count begins anew.
	// Why Docker did not start is in the journal, not in systemctl's words.
	startScript = `if [ -d /run/systemd/system ]; then systemctl reset-failed docker.service docker.socket 2>/dev/null; systemctl start docker.service || { journalctl -u docker.service -n 8 -o cat --no-pager >&2; exit 1; }; else service docker start; fi`
	// WSL ends a distribution nobody is in after 15 seconds, and a Docker that runs there as a service is
	// nobody to it. This one stays in for as long as dockerd runs (10 seconds: a restart of its service).
	// One is enough: the lock lets no second one in. Its own pid file, as a rootless dockerd can run beside it.
	holdScript = `up() { kill -0 $(cat /var/run/docker.pid); }; while up || { sleep 10; up; }; do sleep 5; done 2>/dev/null`
	readScript = `if [ -e ` + wslDaemon + ` ]; then cat ` + wslDaemon + `; fi`
	// The ID of the Docker that runs in the distribution. Asking its socket is not enough: Docker Desktop's
	// WSL integration puts its own in that place.
	idScript = `pidof dockerd >/dev/null && cat /var/lib/docker/engine-id`
	// Beside it first: a write cut short leaves the old one.
	writeScript = `set -e; umask 022; mkdir -p /etc/docker; cat > ` + wslDaemon + `.rihtim; mv ` + wslDaemon + `.rihtim ` + wslDaemon
)

func runWSL(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := run.Command(ctx, "wsl.exe", args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	// Older ones write UTF-16 whatever is asked.
	out := strings.ReplaceAll(stdout.String(), "\x00", "")
	if err != nil {
		said := strings.ReplaceAll(stderr.String(), "\x00", "")
		if strings.TrimSpace(said) == "" {
			said = out // wsl.exe's own errors
		}
		return out, run.Error("wsl", args, err, said)
	}
	return out, nil
}

// leaveWSL starts one that outlives Rıhtım: the containers are not to stop with its window.
func leaveWSL(args ...string) error {
	cmd := run.Command(context.Background(), "wsl.exe", args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// in runs a script as root in the engine's distribution.
func (w *wslEngine) in(ctx context.Context, stdin, script string) (string, error) {
	d, err := w.find(ctx)
	if err != nil {
		return "", err
	}
	return w.wsl(ctx, stdin, "-d", d, "-u", "root", "-e", "sh", "-c", script)
}

type remembered struct {
	Host   string `json:"host"`
	Distro string `json:"distro"`
}

// find gives the distribution the engine is in: the one whose own Docker has the engine's ID; for
// one that does not answer, the one it was in last, or the only one with a Docker of its own.
func (w *wslEngine) find(ctx context.Context) (string, error) {
	w.once.Do(func() { w.distro, w.failed = w.look(ctx) })
	return w.distro, w.failed
}

func (w *wslEngine) look(ctx context.Context) (string, error) {
	list, err := w.wsl(ctx, "", "--list", "--verbose")
	if err != nil {
		return "", err
	}
	// Fails when none runs.
	up, _ := w.wsl(ctx, "", "--list", "--running", "--quiet")
	distros := parseDistros(list, up)

	var last remembered
	if data, err := os.ReadFile(w.memory); err == nil {
		_ = json.Unmarshal(data, &last)
	}
	isLast := func(d Distro) bool { return d.Name == last.Distro && w.engine.Host == last.Host }
	if w.engine.ID != "" {
		// The one it was in last is asked first.
		slices.SortStableFunc(distros, func(a, b Distro) int {
			if isLast(a) == isLast(b) {
				return 0
			} else if isLast(a) {
				return -1
			}
			return 1
		})
		for _, d := range distros {
			if !d.Running {
				continue
			}
			id, err := w.wsl(ctx, "", "-d", d.Name, "-u", "root", "-e", "sh", "-c", idScript)
			if err != nil || strings.TrimSpace(id) != w.engine.ID { // its data is in another folder
				id, err = w.wsl(ctx, "", "-d", d.Name, "-u", "root", "-e", "docker", "-H", "unix:///var/run/docker.sock", "info", "--format", "{{.ID}}")
			}
			if err == nil && strings.TrimSpace(id) == w.engine.ID {
				if !isLast(d) && w.memory != "" {
					data, _ := json.Marshal(remembered{w.engine.Host, d.Name})
					_ = files.Replace(w.memory, data, 0o600)
				}
				return d.Name, nil
			}
		}
		return "", fmt.Errorf("the engine at %s is in none of this computer's WSL distributions", w.engine.Host)
	}
	if i := slices.IndexFunc(distros, isLast); i >= 0 {
		return distros[i].Name, nil
	}
	var have []string
	for _, d := range distros {
		if _, err := w.wsl(ctx, "", "-d", d.Name, "-u", "root", "-e", "sh", "-c", "command -v dockerd"); err == nil {
			have = append(have, d.Name)
		}
	}
	switch len(have) {
	case 1:
		return have[0], nil
	case 0:
		return "", errors.New("none of this computer's WSL distributions has Docker Engine")
	}
	return "", fmt.Errorf("several WSL distributions have Docker Engine (%s): start the one you use once, and Rıhtım remembers it", strings.Join(have, ", "))
}

func (w *wslEngine) Running() bool {
	if w.engine.Ask == nil {
		return w.engine.answers()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := w.engine.Ask(ctx)
	return err == nil
}

func (w *wslEngine) Stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	if _, err := w.in(ctx, "", stopScript); err != nil {
		return err
	}
	if !wait(ctx, 15*time.Second, func() bool { return !w.Running() }) {
		return errors.New("Docker was stopped, but an engine still answers at its address")
	}
	return nil
}

func (w *wslEngine) Start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := w.in(ctx, "", startScript); err != nil {
		return err
	}
	return w.leave("-d", w.distro, "-u", "root", "-e", "flock", "-n", "/run/rihtim-hold", "sh", "-c", holdScript)
}

func (w *wslEngine) StopWSL(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// Looked for before WSL is gone: Start needs it.
	if _, err := w.find(ctx); err != nil {
		return err
	}
	_, err := w.wsl(ctx, "", "--shutdown")
	return err
}

// --- the engine's daemon.json, which for one in WSL is a file of its distribution ---

func (m *Manager) readFile(ctx context.Context, path string) ([]byte, error) {
	if w := m.inWSL(); w != nil && path == wslDaemon {
		text, err := w.in(ctx, "", readScript)
		return []byte(text), err
	}
	return os.ReadFile(path)
}

// Daemon is the engine's daemon.json; nil when it has none.
func (m *Manager) Daemon(ctx context.Context) ([]byte, error) {
	if m.Paths.Daemon == "" {
		return nil, os.ErrInvalid // it is not known where
	}
	data, err := m.readFile(ctx, m.Paths.Daemon)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func (m *Manager) writeFile(ctx context.Context, path string, data []byte) error {
	if w := m.inWSL(); w != nil && path == wslDaemon {
		_, err := w.in(ctx, string(data), writeScript)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return files.Overwrite(path, data, 0o644)
}

// Note is something to know about the Dockers of this computer.
type Note struct {
	// desktop-too: Docker Desktop runs as well, and is not the one Rıhtım uses.
	// cli-elsewhere: the docker command, without DOCKER_HOST, speaks to another engine.
	Kind string `json:"kind"`
}

// Notes tells where two Dockers can be taken for each other. cliID is the ID of the engine the
// docker command speaks to; "" when it is not known.
func (m *Manager) Notes(c Connected, cliID string) []Note {
	notes := []Note{}
	if m.Kind != "desktop" && m.Kind != "none" && m.desktopRuns != nil && m.desktopRuns() {
		notes = append(notes, Note{"desktop-too"})
	}
	if c.ID != "" && cliID != "" && c.ID != cliID {
		notes = append(notes, Note{"cli-elsewhere"})
	}
	return notes
}

func hasDockerd() bool {
	_, err := exec.LookPath("dockerd")
	return err == nil
}
