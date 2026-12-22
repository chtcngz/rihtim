package main

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/natsstudio"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type NATSCandidate struct {
	Name string `json:"name"`
	Port int    `json:"port"`
}

func (a *App) NATSCandidates() []NATSCandidate {
	cl := a.contexts.ActiveClient()
	if cl == nil || a.contexts.Active().Type != docker.ContextLocal || cl.HostAddress() != "localhost" {
		return nil
	}
	return natsCandidates(a.collector.Latest().Containers)
}

func natsCandidates(containers []docker.Container) []NATSCandidate {
	var list []NATSCandidate
	seen := map[int]bool{}
	for _, c := range containers {
		if c.State != "running" {
			continue
		}
		for _, p := range c.Ports {
			if p.Private != 4222 || p.Protocol != "tcp" || p.Public < 1 || seen[p.Public] || (p.Host != "" && p.Host != "0.0.0.0" && p.Host != "127.0.0.1") {
				continue
			}
			seen[p.Public] = true
			list = append(list, NATSCandidate{strings.Trim(c.Project+" / "+c.Name, " /"), p.Public})
		}
	}
	return list
}

func (a *App) NATSOpen(p natsstudio.Profile) (natsstudio.Connection, error) {
	return a.natsStudio.Open(a.ctx, p)
}

func (a *App) NATSClose(id string) {
	if id != "" {
		a.natsStudio.Close(id)
	}
}

// NATSText returns the whole answer on screen when the user asks for it.
func (a *App) NATSText(id, ref string) (string, error) {
	return a.natsStudio.Full(id, ref)
}

// Save the exact bytes of the record on screen. The webview never supplies
// them or the path, and cannot silently replace a file.
func (a *App) NATSSave(id, ref string) (bool, error) {
	b, err := a.natsStudio.Payload(id, ref)
	if err != nil {
		return false, err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: "payload.bin"})
	if err != nil || path == "" {
		return false, errors.New("cancelled")
	}
	if err = saveNew(path, b); err != nil {
		return false, err
	}
	return true, nil
}

func saveNew(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("invalid")
	}
	_, err = f.Write(b)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		os.Remove(path)
		return errors.New("invalid")
	}
	return nil
}

func (a *App) NATSRun(id string, c natsstudio.Command) (natsstudio.Result, error) {
	if c.Op == "snapshot" || c.Op == "restore" {
		var path string
		var err error
		if c.Op == "snapshot" {
			path, err = runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: "stream.rnats"})
		} else {
			path, err = runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Filters: []runtime.FileFilter{{DisplayName: "NATS Studio", Pattern: "*.rnats"}}})
		}
		if err != nil || path == "" {
			return natsstudio.Result{}, errors.New("cancelled")
		}
		return a.natsStudio.RunFile(id, c, path)
	}
	start := time.Now()
	r, e := a.natsStudio.Run(id, c)
	if c.Op == "commit" {
		status := "ok"
		if e != nil {
			status = e.Error()
		}
		op, _, _ := strings.Cut(c.Name, " ")
		if !natsstudio.IsWrite(op) {
			op = "unknown"
		}
		a.recordAudit("nats."+op, "NATS Studio", status, time.Since(start), "")
	}
	return r, e
}

// NATSInventory reads a manually selected local endpoint, independent of Docker.
func (a *App) NATSInventory(port int) (natsstudio.Report, error) {
	if !a.natsReading.CompareAndSwap(false, true) {
		return natsstudio.Report{}, errors.New("busy")
	}
	defer a.natsReading.Store(false)
	return natsstudio.Read(a.ctx, port)
}
