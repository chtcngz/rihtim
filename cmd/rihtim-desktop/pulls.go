package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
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

// LoadImageArchive asks for an archive (docker save's, compressed or not) and loads it as the image,
// for an engine that cannot pull it (offline). "" where the developer chose none.
func (a *App) LoadImageArchive(image string) (string, error) {
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return "", errors.New("Docker is not reachable")
	}
	path, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.F("The image archive of %s", image),
		Filters: archiveFilters(),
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

// ExportWorkspaceImages writes every image the open workspace runs into one archive the developer
// picks, for a computer that cannot pull them; compression is gzip or zstd (a name that says
// otherwise, .tar say, wins). It answers the task's id ("": none chosen).
func (a *App) ExportWorkspaceImages(compression string) (string, error) {
	as, ext := docker.Compression(compression), ".tar.gz"
	filter := runtime.FileFilter{DisplayName: i18n.F("Image archive (%s)", "*.tar.gz"), Pattern: "*.tar.gz;*.tgz"}
	switch as {
	case docker.Gzip:
	case docker.Zstd:
		ext, filter = ".tar.zst", runtime.FileFilter{DisplayName: i18n.F("Image archive (%s)", "*.tar.zst"), Pattern: "*.tar.zst;*.tzst"}
	default:
		return "", fmt.Errorf("unknown compression %q", compression)
	}
	s, err := a.current()
	if err != nil {
		return "", err
	}
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	images, err := s.Images()
	if err != nil {
		return "", err
	}
	path, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           i18n.T("Export the workspace's images"),
		DefaultFilename: c.Project + "-images" + ext,
		Filters:         []runtime.FileFilter{filter},
	})
	if err != nil || path == "" {
		return "", err
	}
	return a.startTask("Export the images of "+c.Project, "", true, func(ctx context.Context, out *eventWriter) error {
		return a.exportImages(ctx, images, path, docker.CompressionFor(path, as), out)
	})
}

func (a *App) exportImages(ctx context.Context, images []string, path string, as docker.Compression, out io.Writer) error {
	cl := a.activeClient()
	if cl == nil {
		return errors.New("Docker is not reachable")
	}
	fmt.Fprintf(out, "Writing %d images to %s\n", len(images), path)
	saved, missing, err := pull.SaveBundle(ctx, cl, images, path, as, told(out))
	for _, m := range missing {
		fmt.Fprintf(out, "Left out (not on this engine: start or pull the workspace first): %s\n", m)
	}
	if err != nil {
		return err
	}
	for _, im := range saved {
		fmt.Fprintln(out, "Saved", im)
	}
	if info, err := os.Stat(path); err == nil {
		fmt.Fprintf(out, "%s: %s. Import it on the other computer: Configuration → Export → Import images.\n", path, docker.FormatBytes(info.Size()))
	}
	return nil
}

// ImportWorkspaceImages loads an archive of images (ExportWorkspaceImages', or docker save's) and
// names what it held as the images the open workspace runs. It answers the task's id.
func (a *App) ImportWorkspaceImages() (string, error) {
	s, err := a.current()
	if err != nil {
		return "", err
	}
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	images, err := s.Images()
	if err != nil {
		return "", err
	}
	path, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.T("The images archive to import"),
		Filters: archiveFilters(),
	})
	if err != nil || path == "" {
		return "", err
	}
	return a.startTask("Import images into "+c.Project, "", true, func(ctx context.Context, out *eventWriter) error {
		return a.importImages(ctx, images, path, out)
	})
}

func (a *App) importImages(ctx context.Context, images []string, path string, out io.Writer) error {
	cl := a.activeClient()
	if cl == nil {
		return errors.New("Docker is not reachable")
	}
	fmt.Fprintf(out, "Loading %s\n", path)
	got, err := pull.LoadBundle(ctx, cl, images, path, told(out))
	if err != nil {
		return err
	}
	for _, im := range images {
		if ref, ok := got.Found[im]; ok {
			if ref == im {
				fmt.Fprintln(out, "Loaded", im)
			} else {
				fmt.Fprintf(out, "Loaded %s (from %s)\n", im, ref)
			}
		}
	}
	for _, o := range got.Other {
		fmt.Fprintln(out, "Also in the archive:", o)
	}
	if len(got.Missing) > 0 {
		return fmt.Errorf("the archive does not hold %s: those are pulled when the workspace starts", strings.Join(got.Missing, ", "))
	}
	return nil
}

// activeClient is the active engine's client, nil where there is none (or no context manager yet).
func (a *App) activeClient() *docker.Client {
	if a.contexts == nil {
		return nil
	}
	return a.contexts.ActiveClient()
}

// archiveFilters are the image archives an open dialog shows; what one is compressed with is told by
// what is in it (docker.OpenArchive).
func archiveFilters() []runtime.FileFilter {
	return []runtime.FileFilter{{
		DisplayName: i18n.F("Image archives (%s)", "*.tar, *.tar.gz, *.tgz, *.tar.zst, *.tzst"),
		Pattern:     "*.tar;*.tar.gz;*.tgz;*.tar.zst;*.tzst;*.zst",
	}}
}
