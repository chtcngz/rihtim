package ownengine

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	return request(ctx, &c, method, path, nil, into)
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

// SetNap chooses after how many minutes without use the engine is closed; 0: never.
func SetNap(ctx context.Context, minutes int) error {
	return Ask(ctx, http.MethodPost, "/nap?after="+strconv.Itoa(minutes), nil)
}

// Network tells how the engine reaches the world.
func Network(ctx context.Context) (NetworkState, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var s NetworkState
	err := Ask(ctx, http.MethodGet, "/network", &s)
	return s, err
}

// SetWay chooses it: WayAuto, WayWindows or WayDirect.
func SetWay(ctx context.Context, way string) error {
	return Ask(ctx, http.MethodPost, "/network/way?way="+url.QueryEscape(way), nil)
}

// CheckNetwork looks at host (a registry's name; "" for Docker Hub) from Windows and from the engine.
func CheckNetwork(ctx context.Context, host string) (NetworkCheck, error) {
	var k NetworkCheck
	host = strings.TrimSpace(host)
	if _, rest, ok := strings.Cut(host, "://"); ok {
		host = rest
	}
	host, _, _ = strings.Cut(host, "/")
	err := Ask(ctx, http.MethodPost, "/network/check?host="+url.QueryEscape(host), &k)
	return k, err
}

// Report puts what is known of the engine's troubles into dir, for a report of a problem: the files the
// helper keeps and the ends of the engine's logs. It starts nothing, WSL least of all.
func Report(ctx context.Context, dir string) error {
	if !Installed() && !Begun() {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var bad error
	for _, name := range []string{"events.jsonl", "setup.json", "network.json"} {
		b, err := os.ReadFile(filepath.Join(Dir(), name))
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), b, 0o600)
		}
		if err != nil && !os.IsNotExist(err) {
			bad = errors.Join(bad, err)
		}
	}
	var logs map[string]string
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := Ask(ctx, http.MethodGet, "/logs", &logs); err != nil {
		return errors.Join(bad, os.WriteFile(filepath.Join(dir, "engine-logs.txt"), []byte("not read: "+err.Error()+"\n"), 0o600))
	}
	for name, text := range logs {
		bad = errors.Join(bad, os.WriteFile(filepath.Join(dir, filepath.Base(name)), []byte(text), 0o600))
	}
	return bad
}
