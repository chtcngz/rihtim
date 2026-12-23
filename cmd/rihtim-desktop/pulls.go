package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/pull"
	"github.com/chtcngz/rihtim/internal/stack"
)

// Where images are pulled from (internal/pull): the registries docker login signed in to, and the
// developer's rules (Docker → Settings → Registries, registries.js).

// startPulls makes the pull service with this computer's settings (registries.json).
func (a *App) startPulls(ctx context.Context) {
	svc, err := pull.New(pull.DefaultPath())
	if err != nil {
		runtime.LogErrorf(ctx, "registry settings: %v (the defaults are used)", err)
	}
	svc.OnStatus = func(st pull.Status) { emit(ctx, "pull:progress", st) }
	a.pulls = svc
	a.wirePulls()
}

// wirePulls has the extensions' and the helpers' images pulled through the service: the backups'
// and the log sizes' alpine, and each extension's image before its container is made.
func (a *App) wirePulls() {
	backup.EnsureImage = func(ctx context.Context, image, reason string) error {
		return a.ensureImage(ctx, image, reason, nil)
	}
	docker.SetImageEnsurer(func(ctx context.Context, c *docker.Client, image, reason string) error {
		return a.pulls.Ensure(ctx, c, image, reason, nil)
	})
	if a.plugins != nil {
		a.plugins.Ensure = a.ensureImage
	}
	// A workspace's images before compose starts it (only those missing), and all of them again
	// on an update.
	stack.EnsureImage = func(ctx context.Context, image, reason string, always bool, out io.Writer) error {
		if always {
			return a.pullImage(ctx, image, reason, out)
		}
		return a.ensureImage(ctx, image, reason, out)
	}
	stack.HasImage = func(ctx context.Context, image string) bool {
		cl := a.contexts.ActiveClient()
		return cl != nil && cl.ImageExists(ctx, image)
	}
	// Update checks ask the registry a pull would go to, with its login.
	docker.SetDigestAsker(func(ctx context.Context, ref string) (string, string, error) {
		cl := a.contexts.ActiveClient()
		if cl == nil {
			return "", "", errors.New("Docker is not reachable")
		}
		return a.pulls.Digest(ctx, cl, ref)
	})
}

// pullImage pulls the image on the active engine, even where it has it (its newest under its tag).
func (a *App) pullImage(ctx context.Context, image, reason string, out io.Writer) error {
	if a.pulls == nil || a.contexts == nil {
		return errors.New("registry settings are unavailable")
	}
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return errors.New("Docker is not reachable")
	}
	return a.pulls.Pull(ctx, cl, image, reason, pullLog(out))
}

// ensureImage pulls the image on the active engine where it does not have it; out (the task's
// log) is told where from, and how it ended.
func (a *App) ensureImage(ctx context.Context, image, reason string, out io.Writer) error {
	if a.pulls == nil || a.contexts == nil {
		return errors.New("registry settings are unavailable")
	}
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return errors.New("Docker is not reachable")
	}
	return a.pulls.Ensure(ctx, cl, image, reason, pullLog(out))
}

// pullLog writes a pull's start and end, from each place it tries, as lines of a task's log (the
// progress itself goes to the screens as pull:progress).
func pullLog(out io.Writer) func(pull.Status) {
	if out == nil {
		return nil
	}
	return func(st pull.Status) {
		if st.Phase == pull.PhasePulling && (st.Layers > 0 || st.Total > 0) {
			return
		}
		fmt.Fprintln(out, st.Text)
	}
}

// LoadImageArchive asks for an archive (docker save's .tar or .tar.gz) and loads it as the image,
// for an engine that cannot pull it (offline). "" where the developer chose none.
func (a *App) LoadImageArchive(image string) (string, error) {
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return "", errors.New("Docker is not reachable")
	}
	path, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.F("The image archive of %s", image),
		Filters: []runtime.FileFilter{{DisplayName: i18n.T("Image archives (*.tar.gz, *.tgz, *.tar)"), Pattern: "*.tar.gz;*.tgz;*.tar"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	ctx, cancel := a.withTimeout(30 * time.Minute)
	defer cancel()
	ref, err := pull.LoadFile(ctx, cl, image, path)
	a.recordAudit("load", image, auditStatus(err), 0, path)
	return ref, err
}

// PullSettingsView is what the Registries card shows.
type PullSettingsView struct {
	Settings pull.Settings  `json:"settings"`
	Logins   []docker.Login `json:"logins"` // docker login's, other than Docker Hub
	Path     string         `json:"path"`   // the settings file
}

func (a *App) pullSettingsView() PullSettingsView {
	return PullSettingsView{Settings: a.pulls.Settings(), Logins: docker.Logins(), Path: pull.DefaultPath()}
}

// PullSettings are the rules, strict mode and the logins.
func (a *App) PullSettings() (PullSettingsView, error) {
	if a.pulls == nil {
		return PullSettingsView{}, errors.New("registry settings are unavailable")
	}
	return a.pullSettingsView(), nil
}

// SetPullSettings checks and saves the rules and strict mode.
func (a *App) SetPullSettings(s pull.Settings) (PullSettingsView, error) {
	if a.pulls == nil {
		return PullSettingsView{}, errors.New("registry settings are unavailable")
	}
	_, err := a.pulls.SetSettings(s)
	return a.pullSettingsView(), err
}

// PullPlan is where a pull of the image would go now, in order, without pulling it ("Try an image").
func (a *App) PullPlan(image string) (pull.Plan, error) {
	if a.pulls == nil {
		return pull.Plan{}, errors.New("registry settings are unavailable")
	}
	if image == "" {
		return pull.Plan{}, errors.New("no image")
	}
	return a.pulls.Plan(image), nil
}
