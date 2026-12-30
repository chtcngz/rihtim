package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/desktop"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/ownengine"
	"github.com/chtcngz/rihtim/internal/run"
)

// Rıhtım's own Docker engine, for computers without Docker: its setup, and why it does not run. A
// computer that has Docker Desktop is never offered it.

const (
	setUpTask  = "Set up Docker"
	removeTask = "Remove Rıhtım's Docker engine"
	updateTask = "Update Rıhtım's Docker engine"
	backTask   = "Go back to the Docker before"
	shrinkTask = "Give Docker's unused room back to Windows"
	moveTask   = "Move Docker's disk to another drive"

	backupTask  = "Back up Rıhtım's Docker engine"
	restoreTask = "Restore Rıhtım's Docker engine from a backup"
	resumeTask  = "Finish what was cut short in Rıhtım's Docker engine"
)

// OwnEngine is what the window knows of it.
type OwnEngine struct {
	// It is set up on this computer.
	Installed bool `json:"installed"`
	// This computer has no Docker that Rıhtım knows of: setting one up is offered.
	Offer bool `json:"offer"`
	// What is in the way of setting one up on this computer.
	Found []ownengine.Found `json:"found,omitempty"`
	// A Mac whose Docker does not answer: "stopped" with Docker Desktop on it, "none" without. The window
	// tells what to start or install; Rıhtım sets nothing up there.
	Mac string `json:"mac,omitempty"`
	// Docker Desktop is on this computer too, and whether Rıhtım is switched to this engine all the same.
	Desktop bool `json:"desktop,omitempty"`
	Used    bool `json:"used,omitempty"`
	// A setup was begun before, and not finished.
	Begun bool `json:"begun"`
	// The setup that runs, or the last one of this window.
	Setup *ownengine.Setup `json:"setup,omitempty"`
	Busy  bool             `json:"busy"`

	Status  ownengine.Status  `json:"status"`
	Events  []ownengine.Event `json:"events"`
	Version string            `json:"version"` // Docker's: the one that is set up, or would be
	// The newer version there is for it, the one before it, and one that did not work.
	Versions *ownengine.Versions `json:"versions,omitempty"`
	// The file it is set up and updated from without internet.
	Package EnginePackage `json:"package"`
	// Its disk on Windows; nil where it is not found.
	Disk *ownengine.DiskState `json:"disk,omitempty"`
	// How it reaches the world; nil while it does not run.
	Network *ownengine.NetworkState `json:"network,omitempty"`
}

// EnginePackage is the name of that file, and the page it is on.
type EnginePackage struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func enginePackage(app string) EnginePackage {
	page := "https://github.com/chtcngz/rihtim/releases"
	if released.MatchString(app) { // the one released with this Rıhtım
		page += "/tag/" + app
	}
	return EnginePackage{ownengine.PackageName(), page}
}

var released = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

type ownSetup struct {
	mu   sync.Mutex
	last *ownengine.Setup
	busy bool
}

// What is asked of the computer; replaced in tests.
var ownSystem = struct {
	windows, mac              bool
	installed, begun, desktop func() bool
	rancher                   func() bool
	answers                   func(context.Context, *docker.Client) bool
	status                    func(context.Context) ownengine.Status
	look                      func() []ownengine.Found
	install                   func(ctx context.Context, anyway bool, from string, show func(ownengine.Setup), log io.Writer) error
	versions                  func() ownengine.Versions
	change                    func(ctx context.Context, back bool, from string, show func(ownengine.Setup), log io.Writer) error
	launch                    func(ctx context.Context, app string) error
	news                      func(context.Context) (string, error)
	remove                    func(context.Context) error
	network                   func(context.Context) (ownengine.NetworkState, error)
	way                       func(context.Context, string) error
	nap                       func(context.Context, int) error
	check                     func(context.Context, string) (ownengine.NetworkCheck, error)
	disk                      func(used int64) (ownengine.DiskState, error)
	drives                    func() ([]ownengine.Drive, error)
	// resize makes the disk smaller, or moves it where a drive is given.
	resize          func(ctx context.Context, to string, show func(ownengine.Setup), log io.Writer) error
	backup, restore func(ctx context.Context, path string, show func(ownengine.Setup), log io.Writer) error
	read            func(path string) (ownengine.Backup, error)
}{
	goruntime.GOOS == "windows", goruntime.GOOS == "darwin", ownengine.Installed, ownengine.Begun, desktop.Installed, desktop.RancherInstalled, answers, ownengine.Now, ownengine.Look, installOwnEngine,
	ownengine.VersionsHere, changeOwnEngine, ownengine.Launch, ownengine.LookForNews, ownengine.Remove,
	ownengine.Network, ownengine.SetWay, ownengine.SetNap, ownengine.CheckNetwork,
	ownengine.DiskHere, ownengine.Drives, resizeOwnEngine,
	withInstaller((*ownengine.Installer).Backup), withInstaller((*ownengine.Installer).Restore), ownengine.ReadBackup,
}

// OwnEngine tells of it. It asks no engine and starts nothing: the window asks while Docker is away.
func (a *App) OwnEngine() OwnEngine {
	ctx, cancel := a.withTimeout(5 * time.Second)
	defer cancel()
	a.own.mu.Lock()
	o := OwnEngine{Setup: a.own.last, Busy: a.own.busy, Version: ownengine.DockerVersion, Package: enginePackage(version), Events: []ownengine.Event{}}
	a.own.mu.Unlock()
	// An address the person gave is of an engine of their own.
	away := func() bool {
		return strings.TrimSpace(os.Getenv("DOCKER_HOST")) == "" && !ownSystem.answers(ctx, docker.DefaultManager().Client(docker.ContextLocal))
	}
	if ownSystem.mac && away() {
		o.Mac = "none"
		if ownSystem.desktop() {
			o.Mac = "stopped"
		}
	}
	if !ownSystem.windows {
		return o
	}
	o.Desktop, o.Used = ownSystem.desktop(), usesOwnEngine(a.contexts.ActiveClient())
	if o.Installed = ownSystem.installed(); o.Installed {
		v := ownSystem.versions()
		if v.Refused != nil {
			v.Refused.Problem = inWords(v.Refused.Problem)
		}
		o.Version, o.Versions = v.Now, &v
		o.Status, o.Events = ownSystem.status(ctx), ownengine.History(20)
		o.Status.Problem = inWords(o.Status.Problem)
		if d, err := ownSystem.disk(o.Status.Used); err == nil {
			o.Disk = &d
		}
		for i := range o.Events {
			o.Events[i].Problem = inWords(o.Events[i].Problem)
		}
		if o.Status.State == "running" {
			if n, err := ownSystem.network(ctx); err == nil {
				o.Network = &n
			}
		}
		return o
	}
	o.Begun = ownSystem.begun()
	if o.Offer = !o.Desktop && !ownSystem.rancher() && away(); o.Offer {
		for _, f := range ownSystem.look() {
			f.Text = i18n.Error(f.Text)
			o.Found = append(o.Found, f)
		}
	}
	return o
}

// inWords gives p in the window's language, as far as the words are Rıhtım's.
func inWords(p *ownengine.Problem) *ownengine.Problem {
	if p == nil {
		return nil
	}
	return &ownengine.Problem{Code: p.Code, Text: i18n.Error(p.Text), Rows: p.Rows}
}

func answers(ctx context.Context, cl *docker.Client) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := cl.InfoAPI(ctx)
	return err == nil
}

// SetUpOwnEngine sets it up, or goes on with a setup that was cut short, as a task. anyway: also where
// something seems to be in the way.
func (a *App) SetUpOwnEngine(anyway bool) (string, error) {
	if ownSystem.windows && ownSystem.desktop() {
		return "", errors.New("Docker Desktop is on this computer: Rıhtım works with it")
	}
	return a.setUpOwn(anyway, false)
}

// SetUpOwnEngineFrom asks for the package and sets it up from that, without internet, beside Docker
// Desktop too: only who asked for the engine there comes to the button. "" where no file was chosen.
func (a *App) SetUpOwnEngineFrom(anyway bool) (string, error) { return a.setUpOwn(anyway, true) }

func (a *App) setUpOwn(anyway, file bool) (string, error) {
	if !ownSystem.windows {
		return "", errors.New("Rıhtım's own engine is for Windows")
	}
	from, err := a.askPackage(file)
	if err != nil || file && from == "" {
		return "", err
	}
	return a.ownTask(setUpTask, func(ctx context.Context, show func(ownengine.Setup), log io.Writer) error {
		return ownSystem.install(ctx, anyway, from, show, log)
	})
}

// askPackage asks for the package, where it is to be one.
func (a *App) askPackage(file bool) (string, error) {
	if !file {
		return "", nil
	}
	return openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.F("The package of Rıhtım's Docker engine: %s", ownengine.PackageName()),
		Filters: []runtime.FileFilter{{DisplayName: "*.zip", Pattern: "*.zip"}},
	})
}

// UpdateOwnEngine takes it to the Docker this Rıhtım has, or finishes a change that was cut short, as a
// task. Where that does not work the one before is back.
func (a *App) UpdateOwnEngine() (string, error) {
	if ownSystem.windows && ownSystem.installed() && ownSystem.versions().Job != "" {
		return a.changeOwn(resumeTask, false, false)
	}
	return a.changeOwn(updateTask, false, false)
}

// UpdateOwnEngineFrom does it from the package, without internet. "" where none was chosen.
func (a *App) UpdateOwnEngineFrom() (string, error) { return a.changeOwn(updateTask, false, true) }

// OwnEngineBack takes it to the Docker before.
func (a *App) OwnEngineBack() (string, error) { return a.changeOwn(backTask, true, false) }

func (a *App) changeOwn(title string, back, file bool) (string, error) {
	if !ownSystem.windows || !ownSystem.installed() {
		return "", errors.New("Rıhtım's own engine is not on this computer")
	}
	from, err := a.askPackage(file)
	if err != nil || file && from == "" {
		return "", err
	}
	return a.ownTask(title, func(ctx context.Context, show func(ownengine.Setup), log io.Writer) error {
		return ownSystem.change(ctx, back, from, show, log)
	})
}

// CompactOwnEngine gives what Docker does not use of its disk back to Windows, as a task.
func (a *App) CompactOwnEngine() (string, error) { return a.resizeOwn(shrinkTask, "") }

// MoveOwnEngine takes its disk to another drive, D:\ say, as a task.
func (a *App) MoveOwnEngine(root string) (string, error) {
	drives, err := a.OwnEngineDrives()
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(drives, func(d ownengine.Drive) bool { return d.Root == root && !d.Here }) {
		return "", fmt.Errorf("Docker's disk cannot go to %s", root)
	}
	return a.resizeOwn(moveTask, root)
}

// OwnEngineDrives are the drives its disk can be on.
func (a *App) OwnEngineDrives() ([]ownengine.Drive, error) { return ownSystem.drives() }

func (a *App) resizeOwn(title, to string) (string, error) {
	if !ownSystem.windows || !ownSystem.installed() {
		return "", errors.New("Rıhtım's own engine is not on this computer")
	}
	return a.ownTask(title, func(ctx context.Context, show func(ownengine.Setup), log io.Writer) error {
		return ownSystem.resize(ctx, to, show, log)
	})
}

var resizeOwnEngine = withInstaller(func(i *ownengine.Installer, ctx context.Context, to string) error {
	if to == "" {
		return i.Compact(ctx)
	}
	return i.Move(ctx, to)
})

// ownTask runs do as a task whose steps the window shows.
func (a *App) ownTask(title string, do func(context.Context, func(ownengine.Setup), io.Writer) error) (string, error) {
	return a.startTask(title, engineTask, true, func(ctx context.Context, out *eventWriter) error {
		show := func(s ownengine.Setup) {
			s.Problem = inWords(s.Problem)
			for n, text := range s.Notes {
				s.Notes[n] = i18n.Error(text)
			}
			a.own.mu.Lock()
			a.own.last = &s
			a.own.mu.Unlock()
			emit(a.ctx, "engine:setup", s)
		}
		busy := func(on bool) { a.own.mu.Lock(); a.own.busy = on; a.own.mu.Unlock() }
		busy(true)
		err := do(ctx, show, out)
		busy(false)
		if err == nil {
			a.own.mu.Lock()
			// What did not go well is told until the next one, or until it was read.
			if a.own.last != nil && len(a.own.last.Notes) == 0 {
				a.own.last = nil
			}
			a.own.mu.Unlock()
		}
		a.watcher.poke()
		return err
	})
}

func withInstaller(do func(*ownengine.Installer, context.Context, string) error) func(context.Context, string, func(ownengine.Setup), io.Writer) error {
	return func(ctx context.Context, path string, show func(ownengine.Setup), log io.Writer) error {
		i, err := ownInstaller(show, log)
		if err != nil {
			return err
		}
		return do(i, ctx, path)
	}
}

// BackUpOwnEngine writes everything in the engine to a file the person chooses, as a task; "": none chosen.
func (a *App) BackUpOwnEngine() (string, error) {
	if !ownSystem.windows || !ownSystem.installed() {
		return "", errors.New("Rıhtım's own engine is not on this computer")
	}
	path, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           i18n.T("Back up Rıhtım's Docker engine"),
		DefaultFilename: "docker-" + time.Now().Format("2006-01-02") + ".tar.zst",
		Filters:         backupFilters(),
	})
	if err != nil || path == "" {
		return "", err
	}
	return a.ownTask(backupTask, func(ctx context.Context, show func(ownengine.Setup), log io.Writer) error {
		if err := ownSystem.backup(ctx, path, show, log); err != nil {
			return err
		}
		if st, err := os.Stat(path); err == nil {
			fmt.Fprintf(log, "%s: %s\n", path, docker.FormatBytes(st.Size()))
		}
		return nil
	})
}

func backupFilters() []runtime.FileFilter {
	return []runtime.FileFilter{{DisplayName: i18n.F("Backup of the Docker engine (%s)", "*.tar.zst"), Pattern: "*.tar.zst"}}
}

// OwnBackup is a file the person chose, and what is in it.
type OwnBackup struct {
	Path string `json:"path"` // "": none chosen
	Size int64  `json:"size"`
	ownengine.Backup
}

// ChooseOwnEngineBackup has the person choose a backup, and tells what is in it: before the question
// whether it is to take the place of everything.
func (a *App) ChooseOwnEngineBackup() (OwnBackup, error) {
	path, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{Title: i18n.T("Restore Rıhtım's Docker engine from a backup"), Filters: backupFilters()})
	if err != nil || path == "" {
		return OwnBackup{}, err
	}
	b, err := ownSystem.read(path)
	if err != nil {
		return OwnBackup{}, err
	}
	b.Config, b.Ran = "", nil // nothing the window shows
	o := OwnBackup{Path: path, Backup: b}
	if st, err := os.Stat(path); err == nil {
		o.Size = st.Size()
	}
	return o, nil
}

// RestoreOwnEngine puts a backup in the place of everything in the engine, as a task.
func (a *App) RestoreOwnEngine(path string) (string, error) {
	if !ownSystem.windows || !ownSystem.installed() {
		return "", errors.New("Rıhtım's own engine is not on this computer")
	}
	return a.ownTask(restoreTask, func(ctx context.Context, show func(ownengine.Setup), log io.Writer) error {
		return ownSystem.restore(ctx, path, show, log)
	})
}

// OwnEngineNotesRead: what did not go well was read.
func (a *App) OwnEngineNotesRead() {
	a.own.mu.Lock()
	defer a.own.mu.Unlock()
	if !a.own.busy {
		a.own.last = nil
	}
}

func installOwnEngine(ctx context.Context, anyway bool, from string, show func(ownengine.Setup), log io.Writer) error {
	i, err := ownInstaller(show, log)
	if err != nil {
		return err
	}
	i.Anyway, i.Package = anyway, from
	return i.Run(ctx)
}

func changeOwnEngine(ctx context.Context, back bool, from string, show func(ownengine.Setup), log io.Writer) error {
	i, err := ownInstaller(show, log)
	if err != nil {
		return err
	}
	if back {
		return i.Back(ctx)
	}
	i.Package = from
	return i.Update(ctx)
}

func ownInstaller(show func(ownengine.Setup), log io.Writer) (*ownengine.Installer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &ownengine.Installer{
		Dir: ownengine.Dir(), Plugins: filepath.Join(home, ".docker", "cli-plugins"), Computer: ownengine.NewComputer(version), Beside: desktop.Installed(), Show: show, Log: log,
		Docker: func(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
			cmd := run.Command(run.WithDocker(ctx, []string{"DOCKER_HOST=" + ownengine.Host}), "docker", args...)
			cmd.Stdin = stdin
			var out, said strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &said
			if err := cmd.Run(); err != nil {
				return out.String(), run.Error("docker", args, err, said.String())
			}
			// What a container wrote is on either.
			return out.String(), nil
		},
	}, nil
}

// RemoveOwnEngine takes it off the computer with everything in it, as a task.
func (a *App) RemoveOwnEngine() (string, error) {
	if !ownSystem.windows || !ownSystem.installed() {
		return "", errors.New("Rıhtım's own engine is not on this computer")
	}
	return a.startTask(removeTask, engineTask, true, func(ctx context.Context, out *eventWriter) error {
		fmt.Fprintln(out, "wsl --unregister "+ownengine.Distro)
		defer a.watcher.poke()
		err := ownSystem.remove(ctx)
		if err == nil { // what the last change of it came to is of no use anymore
			a.own.mu.Lock()
			a.own.last = nil
			a.own.mu.Unlock()
			a.dropOwnContext()
		}
		return err
	})
}

// OwnEngineWay chooses how the engine reaches the network: auto, windows or direct.
func (a *App) OwnEngineWay(way string) error {
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	return ownSystem.way(ctx, way)
}

// OwnEngineNap chooses after how many minutes without use the engine is closed; 0: never.
func (a *App) OwnEngineNap(minutes int) error {
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	return ownSystem.nap(ctx, minutes)
}

// CheckOwnEngineNetwork looks at a registry ("" for Docker Hub) from Windows and from the engine.
func (a *App) CheckOwnEngineNetwork(host string) (ownengine.NetworkCheck, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return ownSystem.check(ctx, host)
}

// keepOwnEngine has the engine's helper run where the engine is set up, and be of this version; a change
// of the engine's own version that was cut short is finished.
func (a *App) keepOwnEngine(ctx context.Context) {
	if !ownSystem.windows || !ownSystem.installed() {
		return
	}
	if err := ownSystem.launch(ctx, version); err != nil {
		runtime.LogWarningf(ctx, "Rıhtım's Docker engine: %v", err)
	}
	if ownSystem.versions().Unfinished {
		if _, err := a.UpdateOwnEngine(); err != nil {
			runtime.LogWarningf(ctx, "Rıhtım's Docker engine: %v", err)
		}
	}
}

// watchRoom tells when the engine's disk gets full, and when Windows' is full and the engine stands still.
func (a *App) watchRoom(ctx context.Context, every time.Duration) {
	if !ownSystem.windows {
		return
	}
	for full := false; ; {
		if ownSystem.installed() {
			st := ownSystem.status(ctx)
			if st.Full && !full {
				a.notify("docker-full", i18n.T("The disk is almost full"), i18n.T("Docker writes nothing more until there is room again. Make room on the disk, or clean up in Docker."))
			}
			full = st.Full
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// watchDocker tells of a new Docker for the engine: its site is asked at most once a day, and again
// within the hour where it did not answer.
func (a *App) watchDocker(ctx context.Context, first, every time.Duration) {
	if !ownSystem.windows {
		return
	}
	for wait := first; ; wait = every {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		v, err := ownSystem.news(ctx)
		if err != nil {
			dockerLog.Info("Docker's new versions were not looked for", "err", err)
		}
		if v != "" {
			a.notify("docker-news", i18n.F("Docker %s is out", v), i18n.T("Rıhtım's own engine gets it with a newer version of Rıhtım."))
		}
	}
}
