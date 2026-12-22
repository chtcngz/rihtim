package main

import (
	"context"
	"errors"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/pull"
)

// Where images are pulled from (internal/pull): the registries docker login signed in to, and the
// developer's rules (Docker → Settings → Registries, registries.js).

// startPulls makes the pull service with this computer's settings (registries.json).
func (a *App) startPulls(ctx context.Context) {
	svc, err := pull.New(pull.DefaultPath())
	if err != nil {
		runtime.LogErrorf(ctx, "registry settings: %v (the defaults are used)", err)
	}
	a.pulls = svc
}

// PullSettingsView is what the Registries card shows.
type PullSettingsView struct {
	Settings pull.Settings `json:"settings"`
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
