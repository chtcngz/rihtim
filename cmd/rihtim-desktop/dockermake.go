package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/desktop"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
)

// The Docker screens' own work beyond looking and removing: containers, volumes and networks made,
// images named, pushed, saved and searched for, registries signed in to, builds, and helpers to look
// into a container or a volume with (dkmake.js, dksearch.js, dkbuilds.js, dkinside.js).

// did records an action done at once, and has the screens read the engine again.
func (a *App) did(action, target string, started time.Time, err error) error {
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", firstLine(err.Error())
	}
	a.recordAudit(action, target, status, time.Since(started), detail)
	a.watcher.poke()
	if a.collector != nil {
		a.collector.TriggerNow()
	}
	return err
}

// --- containers -----------------------------------------------------------------------------------------

// RunResult is a container that runs, or the task that pulls its image first and then runs it.
type RunResult struct {
	ID       string   `json:"id"`
	Task     string   `json:"task"`
	Warnings []string `json:"warnings"`
}

func (a *App) DockerImageDefaults(ref string) (docker.ImageDefaults, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.GetImageDefaults(ctx, ref)
}

func (a *App) DockerRun(spec docker.RunSpec) (RunResult, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return RunResult{}, busy
	}
	defer done()
	spec.Image = strings.TrimSpace(spec.Image)
	spec.Name = strings.TrimSpace(spec.Name)
	if err := spec.Check(); err != nil {
		return RunResult{}, err
	}
	ctx, cancel := a.withTimeout(2 * time.Minute)
	defer cancel()
	here, err := docker.HasImage(ctx, spec.Image)
	if err != nil {
		return RunResult{}, err
	}
	if here {
		started := time.Now()
		made, err := docker.RunContainer(ctx, spec)
		return RunResult{ID: made.ID, Warnings: made.Warnings}, a.did("run", spec.Image, started, err)
	}
	id, err := a.startTask("Run "+spec.Image, "", true, func(ctx context.Context, out *eventWriter) error {
		if err := docker.Pull(ctx, out, spec.Image); err != nil {
			return err
		}
		made, err := docker.RunContainer(ctx, spec)
		if err != nil {
			return err
		}
		for _, w := range made.Warnings {
			fmt.Fprintln(out, "warning:", w)
		}
		fmt.Fprintf(out, "Container %s runs\n", shortID(made.ID))
		if a.collector != nil {
			a.collector.TriggerNow()
		}
		return nil
	})
	return RunResult{Task: id}, err
}

func (a *App) DockerTop(id string) (docker.Processes, error) {
	ctx, cancel := a.withTimeout(15 * time.Second)
	defer cancel()
	return docker.Top(ctx, id)
}

func (a *App) DockerChanges(id string) (docker.Changes, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.ContainerChanges(ctx, id)
}

// --- volumes and networks -------------------------------------------------------------------------------

func (a *App) DockerCreateVolume(name string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	name = strings.TrimSpace(name)
	return a.did("volume_create", "volume:"+name, started, docker.CreateVolume(ctx, name))
}

func (a *App) DockerCreateNetwork(n docker.NetworkSpec) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return a.did("network_create", "network:"+n.Name, started, docker.CreateNetwork(ctx, n))
}

func (a *App) DockerConnectNetwork(network, container string, aliases []string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return a.did("network_connect", network+" ← "+shortID(container), started, docker.ConnectNetwork(ctx, network, container, aliases))
}

func (a *App) DockerDisconnectNetwork(network, container string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return a.did("network_disconnect", network+" ← "+shortID(container), started, docker.DisconnectNetwork(ctx, network, container))
}

// --- helpers: a debug shell beside a container, a volume's files ------------------------------------------

// tools are the helper containers open now, removed as the dialog or the terminal using them closes,
// and all of them when the app quits. (A crashed run's go at the next start: startExplorers.)
var tools = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

func openTool(id string, err error) (string, error) {
	if err == nil {
		tools.Lock()
		tools.m[id] = true
		tools.Unlock()
	}
	return id, err
}

// DockerOpenVolume gives the id of a helper container that has the volume mounted: its files are
// browsed as a container's. DockerCloseTool ends it.
func (a *App) DockerOpenVolume(name string) (string, error) {
	done, busy := a.beginChange()
	if busy != nil {
		return "", busy
	}
	defer done()
	ctx, cancel := a.withTimeout(3 * time.Minute) // the helper's image may have to be pulled
	defer cancel()
	return openTool(docker.OpenVolume(ctx, name))
}

// DockerDebug gives the id of a helper container beside a running one, for DebugTerminalOpen.
func (a *App) DockerDebug(id string) (string, error) {
	ctx, cancel := a.withTimeout(3 * time.Minute)
	defer cancel()
	return openTool(docker.StartDebug(ctx, id))
}

func (a *App) DockerCloseTool(id string) error {
	tools.Lock()
	open := tools.m[id]
	delete(tools.m, id)
	tools.Unlock()
	if !open {
		return nil
	}
	return docker.RemoveTool(context.Background(), id)
}

func closeAllTools() {
	tools.Lock()
	ids := make([]string, 0, len(tools.m))
	for id := range tools.m {
		ids = append(ids, id)
	}
	clear(tools.m)
	tools.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); _ = docker.RemoveTool(context.Background(), id) }()
	}
	wg.Wait()
}

// DebugTerminalOpen is TerminalOpen in a helper of DockerDebug.
func (a *App) DebugTerminalOpen(tool string, o docker.ExecOptions) (string, error) {
	o.Command, o.User, o.Dir = docker.DebugShell, "", ""
	return a.TerminalOpen(tool, o)
}

// --- images -----------------------------------------------------------------------------------------------

func (a *App) DockerTagImage(src, ref string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	ref = strings.TrimSpace(ref)
	return a.did("tag", "image:"+ref, started, docker.TagImage(ctx, src, ref))
}

func (a *App) DockerImageHistory(ref string) ([]docker.Layer, error) {
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return docker.ImageHistory(ctx, ref)
}

func (a *App) DockerPush(ref string) (string, error) {
	if err := docker.CheckRef(ref); err != nil {
		return "", err
	}
	return a.startTask("Push "+ref, "", true, func(ctx context.Context, out *eventWriter) error {
		return docker.PushImage(ctx, out, ref)
	})
}

var notInFileName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// archiveName is the file name offered for a saved image: nexus:8082/team/app:1.0 is team-app-1.0.tar.
func archiveName(ref string) string {
	if first, rest, ok := strings.Cut(ref, "/"); ok && strings.ContainsAny(first, ".:") {
		ref = rest
	}
	name := strings.Trim(notInFileName.ReplaceAllString(ref, "-"), "-.")
	if name == "" {
		name = "image"
	}
	return name + ".tar"
}

// DockerSaveImage asks for a file and saves the image in it as a task; "" when none is picked.
func (a *App) DockerSaveImage(ref string) (string, error) {
	if err := docker.CheckRef(ref); err != nil {
		return "", err
	}
	to, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: i18n.T("Save the image as"), DefaultFilename: archiveName(ref),
		Filters: []runtime.FileFilter{{DisplayName: i18n.T("Image archives (*.tar)"), Pattern: "*.tar"}},
	})
	if err != nil || to == "" {
		return "", err
	}
	return a.startTask("Save "+ref, "", true, func(ctx context.Context, out *eventWriter) error {
		fmt.Fprintf(out, "Saving %s to %s\n", ref, to)
		if err := docker.SaveImages(ctx, []string{ref}, to, told(out)); err != nil {
			return err
		}
		fmt.Fprintln(out, "Saved")
		return nil
	})
}

// told writes how far a copy is into a task's output, every ten seconds or so.
func told(out *eventWriter) func(int64) {
	last := time.Now()
	return func(n int64) {
		if time.Since(last) >= 10*time.Second {
			last = time.Now()
			fmt.Fprintf(out, "%s…\n", docker.FormatBytes(n))
		}
	}
}

// DockerLoadImages asks for an archive and loads the images in it as a task; "" when none is picked.
func (a *App) DockerLoadImages() (string, error) {
	from, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.T("Load images from an archive"),
		Filters: []runtime.FileFilter{{DisplayName: i18n.T("Image archives (*.tar, *.tar.gz, *.tgz)"), Pattern: "*.tar;*.tar.gz;*.tgz"}},
	})
	if err != nil || from == "" {
		return "", err
	}
	return a.startTask("Load "+filepath.Base(from), "", true, func(ctx context.Context, out *eventWriter) error {
		names, err := docker.LoadImages(ctx, from, told(out))
		for _, n := range names {
			fmt.Fprintf(out, "Loaded %s\n", n)
		}
		if err == nil && len(names) == 0 {
			return errors.New("there is no image in the file")
		}
		return err
	})
}

// --- registries ---------------------------------------------------------------------------------------------

func (a *App) DockerRegistries() []docker.Registry { return docker.Registries() }

func (a *App) DockerLogin(server, user, password string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return a.did("login", "registry:"+registryName(server), started, docker.SignIn(ctx, server, user, password))
}

func (a *App) DockerLogout(server string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return a.did("logout", "registry:"+registryName(server), started, docker.SignOut(ctx, server))
}

func registryName(server string) string {
	if h, err := docker.CleanRegistry(server); err == nil {
		return h
	}
	return "?"
}

func (a *App) DockerSearch(registry, term string) (docker.Found, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.SearchImages(ctx, registry, term)
}

func (a *App) DockerTags(ref string) (docker.Tags, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.ImageTags(ctx, ref)
}

// --- builds ---------------------------------------------------------------------------------------------------

func (a *App) DockerBuilds(builder string) ([]docker.Build, error) {
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return docker.BuildHistory(ctx, builder)
}

func (a *App) DockerBuild(builder, id string) (docker.BuildDetail, error) {
	ctx, cancel := a.withTimeout(time.Minute)
	defer cancel()
	return docker.InspectBuild(ctx, builder, id)
}

func (a *App) DockerRemoveBuild(builder, id string) error {
	started := time.Now()
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return a.did("remove", "build:"+id, started, docker.RemoveBuild(ctx, builder, id))
}

func (a *App) DockerBuilders() ([]docker.Builder, error) {
	ctx, cancel := a.withTimeout(30 * time.Second)
	defer cancel()
	return docker.Builders(ctx)
}

// builderTitles are the tasks of docker.BuilderAction.
var builderTitles = map[string]string{
	"use": "Use the builder ", "start": "Start the builder ", "stop": "Stop the builder ", "rm": "Remove the builder ", "prune": "Clear the cache of the builder ",
}

func (a *App) DockerBuilderAction(action, name string) (string, error) {
	title, ok := builderTitles[action]
	if !ok {
		return "", fmt.Errorf("unknown action %q", action)
	}
	return a.startTask(title+name, "", false, func(ctx context.Context, out *eventWriter) error {
		return docker.BuilderAction(ctx, out, action, name)
	})
}

func (a *App) DockerCreateBuilder(name string, use bool) (string, error) {
	return a.startTask("Make the builder "+name, "", true, func(ctx context.Context, out *eventWriter) error {
		return docker.CreateBuilder(ctx, out, name, use)
	})
}

// --- compose watch ----------------------------------------------------------------------------------------------

// The watch's service name among the tasks: no service can be called this, so none is kept busy by it.
const watchTask = "compose watch"

const watchTitle = "Watch the source files"

func (a *App) Watchable() ([]string, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	return s.Watchable()
}

// Watch follows the workspace's sources until its task is cancelled.
func (a *App) Watch() (string, error) {
	return a.start(watchTitle, watchTask, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		return s.Watch(ctx, out)
	})
}

// stopWatch ends a watch that runs as the app quits: compose would go on by itself. It waits for it a
// few seconds.
func (a *App) stopWatch() {
	running := func(cancel bool) bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, t := range a.tasks {
			if t.Running && t.Service == watchTask {
				if cancel {
					t.cancel()
				}
				return true
			}
		}
		return false
	}
	if !running(true) {
		return
	}
	for end := time.Now().Add(5 * time.Second); running(false) && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
}

// --- Docker Desktop's disk image and shared folders ----------------------------------------------------------------

func (a *App) DockerStorage() (desktop.Storage, error) {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return engineManager().Storage(ctx)
}

// CheckDockerDisk gives the folder the disk image would be in, or what is wrong with it.
func (a *App) CheckDockerDisk(folder string) (string, error) {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	return engineManager().CheckDisk(ctx, folder)
}

func (a *App) MoveDockerDisk(folder string, startAgain bool) (string, error) {
	return a.engine("Move Docker's disk image", func(ctx context.Context, m *desktop.Manager, out *eventWriter) error {
		return m.MoveDisk(ctx, folder, startAgain, out)
	})
}

func (a *App) SetDockerShares(folders []string, startAgain bool) (string, error) {
	if err := engineManager().CheckShares(folders); err != nil {
		return "", err
	}
	return a.engine("Change Docker's shared folders", func(ctx context.Context, m *desktop.Manager, out *eventWriter) error {
		return m.SetShares(ctx, folders, startAgain, out)
	})
}
