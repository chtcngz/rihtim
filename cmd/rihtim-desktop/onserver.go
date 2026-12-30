package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// Workspaces on a server (internal/stack/remote.go): opening one connects the window to the server's
// Docker, leaving it goes back to the one before, and while it is open its files and ports are followed.

var followLog = applog.For("onserver")

// ServerChoice is a server a new workspace can be made on.
type ServerChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
}

// WorkspaceServers are the servers that were added: Docker environments reached over SSH.
func (a *App) WorkspaceServers() []ServerChoice {
	out := []ServerChoice{}
	for _, c := range a.contexts.List() {
		if strings.HasPrefix(strings.ToLower(c.Host), "ssh://") {
			out = append(out, ServerChoice{ID: c.ID, Name: c.Name, Host: strings.TrimPrefix(c.Host, "ssh://")})
		}
	}
	return out
}

// engineFor connects to the server the workspace runs on; for one without a server it goes back to
// the Docker that was in use before a server's was, if opening a workspace had changed it.
func (a *App) engineFor(s *stack.Stack) error {
	engine := ""
	if s != nil {
		st, err := s.Store.Load()
		if err != nil {
			return nil //nolint:nilerr // told by what reads the workspace
		}
		engine = st.Engine
	}
	active := a.contexts.ActiveID()
	a.mu.Lock()
	before := a.settings.EngineBefore
	a.mu.Unlock()
	to := engine
	switch {
	case engine == active:
		return nil
	case engine == "":
		if before == "" {
			return nil
		}
		to, before = before, ""
		if _, ok := a.contexts.Get(to); !ok {
			to = docker.ContextLocal
		}
	case before == "":
		before = active
	}
	stack.LeaveServer()
	if _, err := a.contexts.Switch(to); err != nil {
		if engine != "" {
			return fmt.Errorf("%s: the server this workspace runs on is not among the Docker environments any more: add it again", engine)
		}
		return err
	}
	a.mu.Lock()
	a.settings.EngineBefore = before
	a.mu.Unlock()
	return nil
}

// makeOn has the workspace at root run on a server from its first start on.
func makeOn(root, engine string) error {
	if engine == "" {
		return nil
	}
	s, err := stack.Open(root)
	if err != nil {
		return err
	}
	_, err = s.Store.Update(func(st *state.State) { st.Engine = engine })
	return err
}

// serverName is the name of the server the open workspace runs on; empty for this computer's Docker.
func (a *App) serverName(s *stack.Stack) (id, name string) {
	st, err := s.Store.Load()
	if err != nil || st.Engine == "" {
		return "", ""
	}
	if c, ok := a.contexts.Get(st.Engine); ok {
		return c.ID, c.Name
	}
	return st.Engine, st.Engine
}

// deletedOn is the workspace to delete when it runs on a server that Rıhtım is connected to; nil for
// one on this computer. Its containers are looked for on its own server only: elsewhere another
// project may have the same name.
func (a *App) deletedOn(d *workspaces.Deletion) (*stack.Stack, error) {
	s, err := stack.Open(d.Root)
	if err != nil {
		return nil, nil //nolint:nilerr // a workspace that cannot be read is deleted as it is
	}
	id, name := a.serverName(s)
	switch {
	case id == "":
		return nil, nil
	case id == a.contexts.ActiveID():
		return s, nil
	}
	if _, ok := a.contexts.Get(id); ok {
		return nil, fmt.Errorf("this workspace runs on %s: open it first, so that what it has there can be deleted too", name)
	}
	d.Project = "" // the server is not known any more
	return nil, nil
}

// followServer looks after the open workspace on a server: every two seconds, less often while the
// server does not answer or a big folder takes long to go through.
func (a *App) followServer(ctx context.Context) {
	const every = 2 * time.Second
	wait := every
	told := ""      // the trouble last told of, so that it is told once
	missed := false // the last look found nobody; one such look may be a hiccup
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		s, _ := a.watched()
		if s == nil {
			wait = every
			continue
		}
		began := time.Now()
		look, cancel := context.WithTimeout(run.Look(ctx), 10*time.Minute)
		clashes, err := s.FollowServer(look)
		cancel()
		wait = max(every, 4*time.Since(began))
		trouble, away := "", false
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			away = noAnswer(err.Error())
			if away && !missed {
				missed = true
				continue
			}
			wait = max(wait, 10*time.Second)
			_, name := a.serverName(s)
			trouble = serverTrouble(name, err)
			if told != trouble {
				followLog.Warn("the workspace on the server cannot be followed", "err", err)
			}
		case len(clashes) > 0:
			var ports []string
			for _, c := range clashes {
				ports = append(ports, fmt.Sprintf("%d (%s)", c.Port, c.Service))
			}
			slices.Sort(ports)
			trouble = i18n.F("These ports of the server cannot be opened here, a program on this computer has them: %s", strings.Join(ports, ", "))
		}
		missed = away
		if trouble != told {
			told = trouble
			emit(ctx, "server:trouble", trouble)
		}
	}
}

// serverTrouble says what to do about a server that cannot be reached; other faults are told as they are.
func serverTrouble(name string, err error) string {
	said := err.Error()
	switch {
	case strings.Contains(said, "key mismatch"):
		return i18n.F("Another server answers at %s's address than before. If it was set up anew, add it again with \"Add a server\" and the same address: the workspace then goes on there, and its files are sent anew.", name)
	case strings.Contains(said, "unable to authenticate"), strings.Contains(said, "key is unknown"), strings.Contains(said, "known_hosts not found"):
		return i18n.F("This computer and %s do not know each other any more. Add it again with \"Add a server\" and the same address, with your password.", name)
	case noAnswer(said):
		return i18n.F("%s does not answer. Rıhtım goes on trying, and carries on by itself once it is back.", name)
	}
	return i18n.Error(said)
}

// noAnswer tells whether said means that the server or its Docker is away, for a moment or for long.
func noAnswer(said string) bool {
	for _, sign := range []string{"ssh dial", "ssh connect", "ssh handshake", "ssh: rejected", "EOF", "Cannot connect to the Docker daemon", "connection reset", "connection lost", "use of closed network connection"} {
		if strings.Contains(said, sign) {
			return true
		}
	}
	return false
}

// bringHome keeps the switch's way from the server to the IDE here open for the open workspace.
func (a *App) bringHome(ctx context.Context) {
	told := ""
	for {
		s, _ := a.watched()
		if s != nil && a.explorers != nil {
			life, end := context.WithCancel(ctx)
			root := s.Root
			go func() { // it ends with the workspace, or with the server's Docker being left
				engine := a.contexts.ActiveID()
				for life.Err() == nil {
					now, _ := a.watched()
					if now == nil || now.Root != root || a.contexts.ActiveID() != engine {
						end()
					}
					select {
					case <-life.Done():
					case <-time.After(time.Second):
					}
				}
			}()
			err := s.BringHome(life, a.explorers.RelayImage)
			end()
			switch {
			case err == nil:
				told = ""
			case err.Error() != told && ctx.Err() == nil:
				told = err.Error()
				followLog.Warn("the switch cannot reach this computer from the server", "err", err)
				// followServer tells of the connection.
				if text := i18n.Error(told); serverTrouble("", err) == text {
					emit(ctx, "server:trouble", text)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
