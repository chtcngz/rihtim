package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/natsstudio"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// NATSCandidate is a NATS server that runs in a container.
type NATSCandidate struct {
	Name string `json:"name"`
	// Port is the one it is published on here, 0: none. NATSOpenIn reaches it either way.
	Port int `json:"port"`
	// ID names the container to NATSOpenIn; Workspace: it is the open workspace's.
	ID        string `json:"id"`
	Workspace bool   `json:"workspace"`
}

// NATSCandidates asks the engine, not the last snapshot: a server that just started is there.
func (a *App) NATSCandidates() []NATSCandidate {
	cl := a.contexts.ActiveClient()
	if cl == nil || !cl.IsLocal() {
		return nil
	}
	ctx, cancel := a.withTimeout(10 * time.Second)
	defer cancel()
	list, err := cl.ContainersFilteredAPI(ctx, false, map[string][]string{"status": {"running"}})
	if err != nil {
		return nil
	}
	return natsCandidates(list, a.projectName())
}

// projectName is the compose project of the open workspace; "" with none.
func (a *App) projectName() string {
	s, err := a.current()
	if err != nil {
		return ""
	}
	c, _, err := s.Load()
	if err != nil {
		return ""
	}
	return c.Project
}

func natsCandidates(containers []docker.Container, project string) []NATSCandidate {
	var list []NATSCandidate
	for _, c := range containers {
		if c.State != "running" || !explorer.IsNATS(explorer.TargetOfListed(c)) {
			continue
		}
		list = append(list, NATSCandidate{strings.Trim(c.Project+" / "+c.Name, " /"), natsPublished(c, 4222), c.ID, project != "" && c.Project == project})
	}
	return list
}

// natsPublished is the port a container's own is published on at this computer's loopback; 0: none.
func natsPublished(c docker.Container, port int) int {
	for _, p := range c.Ports {
		if p.Private == port && p.Protocol == "tcp" && p.Public > 0 && (p.Host == "" || p.Host == "0.0.0.0" || p.Host == "127.0.0.1") {
			return p.Public
		}
	}
	return 0
}

func (a *App) NATSOpen(p natsstudio.Profile) (natsstudio.Connection, error) {
	if p.CredsIn != "" { // chosen for a server in a container, not for an address typed since
		return natsstudio.Connection{}, errors.New("missing")
	}
	return a.natsStudio.Open(a.ctx, p)
}

// NATSOpenIn connects to the server in a container, at the address the engine and the server's own
// settings give now, so that no login goes anywhere else. found: with the login its workspace holds
// ("auth": none of them works, and the developer has to type one), else with the one in p.
func (a *App) NATSOpenIn(containerID string, found bool, p natsstudio.Profile) (natsstudio.Connection, error) {
	var zero natsstudio.Connection
	cl := a.contexts.ActiveClient()
	if cl == nil || containerID == "" || !cl.IsLocal() {
		return zero, errors.New("changed")
	}
	ctx, cancel := a.withTimeout(time.Minute) // the helper's image may have to be loaded first
	defer cancel()
	now, err := cl.ContainersFilteredAPI(ctx, false, map[string][]string{"id": {containerID}})
	if err != nil {
		return zero, errors.New("connection")
	}
	if len(now) != 1 || now[0].ID != containerID || now[0].State != "running" {
		return zero, errors.New("changed")
	}
	t, err := cl.ContainerDetailsAPI(ctx, containerID)
	if err != nil {
		return zero, errors.New("connection")
	}
	w := explorer.LoadWorkspace(ctx, cl, t)
	server := w.NATSServer()
	if !found && p.CredsIn != "" {
		if p.CredsText = w.CredsText(p.CredsIn, p.Creds); p.CredsText == "" {
			return zero, errors.New("missing")
		}
		p.Creds = ""
	}
	p.Host, p.Port = "127.0.0.1", natsPublished(now[0], server.Port)
	if !p.TLS {
		p.TLS, p.First, p.Pinned = server.TLS, server.First, server.Cert
	}
	if p.Port == 0 {
		if a.explorers == nil {
			return zero, errors.New("connection")
		}
		way, err := a.explorers.Forward(ctx, cl, t, server.Port)
		if err != nil {
			runtime.LogErrorf(a.ctx, "NATS Studio: no way to %s: %v", t.Name, err)
			return zero, errors.New("unreachable")
		}
		p.Port, p.Via = server.Port, &natsstudio.Via{Address: way.Address, Connect: way.Connect, Close: way.Close}
	}
	open := func(p natsstudio.Profile) (natsstudio.Connection, error) { return a.natsStudio.Open(a.ctx, p) }
	var conn natsstudio.Connection
	if found {
		var files []explorer.CredsFile
		if w.UsesJWT() {
			files = a.credsFor(ctx, cl, w)
		}
		conn, err = natsOpenFound(p, containerID, w.NATSLoginsWith(files), &a.natsRefusals, open)
	} else {
		conn, err = open(p)
	}
	if err != nil && p.Via != nil {
		go p.Via.Close()
	}
	return conn, err
}

// findCreds looks for .creds files in the open workspace's folder, and in the folder of the container's
// compose project where that is another one.
func (a *App) findCreds(ctx context.Context, t explorer.Target) []explorer.CredsFile {
	var roots []string
	if s, err := a.current(); err == nil {
		roots = append(roots, config.ProjectDir(s.Root), s.Root)
	}
	if dir := t.Labels["com.docker.compose.project.working_dir"]; dir != "" {
		roots = append(roots, dir)
	}
	return explorer.FindCreds(ctx, roots...)
}

// credsFor are the .creds files for a server: those of the folders, and where none of them is known to
// be the server's, those inside the workspace's containers too.
func (a *App) credsFor(ctx context.Context, cl *docker.Client, w explorer.Workspace) []explorer.CredsFile {
	files := a.findCreds(ctx, w.Target)
	if !w.HasCreds(files) {
		files = append(files, w.FindCredsInside(ctx, cl)...)
	}
	return w.MatchCreds(files)
}

// NATSCredsFiles are the .creds files to choose from in the form, those known to be the server's first.
// containerID: the server's container, "" for an address that was typed.
func (a *App) NATSCredsFiles(containerID string) []explorer.CredsFile {
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	if cl := a.contexts.ActiveClient(); cl != nil && containerID != "" {
		if t, err := cl.ContainerDetailsAPI(ctx, containerID); err == nil {
			w := explorer.LoadWorkspace(ctx, cl, t)
			if w.RefusesJWT() {
				return nil
			}
			return a.credsFor(ctx, cl, w)
		}
	}
	return a.findCreds(ctx, explorer.Target{})
}

// NATSPickCreds asks for a .creds file; "" where none was chosen.
func (a *App) NATSPickCreds() (string, error) {
	return openFileDialog(a.ctx, runtime.OpenDialogOptions{Filters: []runtime.FileFilter{{DisplayName: "NATS (*.creds)", Pattern: "*.creds"}, {DisplayName: "*", Pattern: "*"}}})
}

// natsOpenFound tries the logins found, then none: a server with a no_auth_user lets anyone in, with
// less to see. Only a refused login goes on to the next.
func natsOpenFound(p natsstudio.Profile, containerID string, logins []explorer.Credential, refusals *explorer.Refusals, open func(natsstudio.Profile) (natsstudio.Connection, error)) (natsstudio.Connection, error) {
	p.Creds = ""
	for _, l := range append(refusals.Without(containerID, logins), explorer.Credential{}) {
		p.User, p.Password, p.Token, p.CredsText = l.User, l.Password, l.Token, l.Creds
		c, err := open(p)
		if err == nil || err.Error() != "auth" {
			return c, err
		}
		if l != (explorer.Credential{}) {
			refusals.Add(containerID, l)
		}
	}
	return natsstudio.Connection{}, errors.New("auth")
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
	path, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: "payload.bin"})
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
			path, err = saveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: "stream.rnats"})
		} else {
			path, err = openFileDialog(a.ctx, runtime.OpenDialogOptions{Filters: []runtime.FileFilter{{DisplayName: "NATS Studio", Pattern: "*.rnats"}}})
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
