package ownengine

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// The addresses on Windows: the engine's own, Docker's usual one (held only while Docker Desktop is
// not installed, so that every tool finds the engine), and the helper's.
const (
	Pipe        = `\\.\pipe\rihtim_engine`
	UsualPipe   = `\\.\pipe\docker_engine`
	controlPipe = `\\.\pipe\rihtim_engine_control`
	Host        = "npipe:////./pipe/rihtim_engine"
)

// Dir is where the engine is on Windows; "" elsewhere.
func Dir() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		return ""
	}
	return filepath.Join(d, "Rihtim", "engine")
}

// Installed tells whether a setup of the engine was finished on this computer.
func Installed() bool { return installedIn(Dir()) }

func installedIn(dir string) bool {
	return dir != "" && !readMarker(filepath.Join(dir, "setup.json")).Done.IsZero()
}

// Begun tells whether a setup was begun and not finished: for one that waits for Windows' restart.
func Begun() bool {
	if Dir() == "" || Installed() {
		return false
	}
	_, err := os.Stat(filepath.Join(Dir(), "setup.json"))
	return err == nil
}

// History is what happened to the engine, newest first.
func History(n int) []Event {
	return (&Events{Path: filepath.Join(Dir(), "events.jsonl")}).Last(n)
}

// Ask asks the helper; it fails at once where none runs.
func Ask(ctx context.Context, method, path string, into any) error {
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dialPipe(ctx, controlPipe) }}}
	return request(ctx, &c, method, path, into)
}

// Now is the engine's status; one whose helper does not run is stopped.
func Now(ctx context.Context) Status {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var st Status
	if err := Ask(ctx, http.MethodGet, "/status", &st); err != nil {
		return Status{State: "stopped"}
	}
	return st
}

// Start has the engine run, with its helper, and waits until it does.
func Start(ctx context.Context, app string) error {
	if err := Launch(ctx, app); err != nil {
		return err
	}
	if err := Ask(ctx, http.MethodPost, "/start", nil); err != nil {
		return err
	}
	return WaitRunning(ctx, Ask)
}

// Stop ends the engine and its distribution. The helper stays, for the next start.
func Stop(ctx context.Context) error {
	if !Helping(ctx) {
		return errors.New("Rıhtım's Docker engine does not run")
	}
	return Ask(ctx, http.MethodPost, "/stop", nil)
}

// Helping tells whether a helper runs.
func Helping(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return Ask(ctx, http.MethodGet, "/status", nil) == nil
}
