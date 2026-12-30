package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/server"
)

// Another computer to run workspaces on (internal/server, server.js): logging in, looking whether it has
// what is needed, and keeping it as a Docker environment. The password is not kept anywhere.

var serverLog = applog.For("server")

// ServerAnswer is a login that did not come about (Why), or what the checks found.
type ServerAnswer struct {
	Why         string         `json:"why,omitempty"`
	Fingerprint string         `json:"fingerprint,omitempty"`
	Detail      string         `json:"detail,omitempty"`
	Key         string         `json:"key,omitempty"` // to put on a server that takes keys only
	Report      *server.Report `json:"report,omitempty"`
}

func refusedServer(err error) (ServerAnswer, error) {
	var e *server.Error
	if !errors.As(err, &e) {
		return ServerAnswer{}, err
	}
	serverLog.Warn("no login", "err", e.Err)
	return ServerAnswer{Why: e.Why, Fingerprint: e.Fingerprint, Key: e.Key, Detail: e.Err.Error()}, nil
}

// CheckServer logs in and makes the checks. Each goes to the window as a server:check event as soon as
// it is known.
func (a *App) CheckServer(l server.Login) (ServerAnswer, error) {
	if strings.TrimSpace(l.Host) == "" || strings.TrimSpace(l.User) == "" {
		return ServerAnswer{}, errors.New("the server's address and a user name are needed")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	c, err := server.Dial(ctx, l)
	if err != nil {
		return refusedServer(err)
	}
	defer c.Close()
	emit(a.ctx, "server:login", c.Key)
	r, err := server.Look(ctx, c, func(k server.Check) { emit(a.ctx, "server:check", k) })
	if err != nil {
		return refusedServer(err)
	}
	return ServerAnswer{Report: &r}, nil
}

// AllowServerKey lets this computer's SSH key in at the server, with the password this once.
func (a *App) AllowServerKey(l server.Login) (ServerAnswer, error) {
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	err := server.AllowKey(ctx, l)
	if errors.Is(err, server.ErrPassphrase) {
		return ServerAnswer{Why: "passphrase"}, nil
	}
	if err != nil {
		return refusedServer(err)
	}
	return ServerAnswer{}, nil
}

// SaveServer keeps the server as a Docker environment. It is looked at once more, with the key alone:
// what is kept has to work without the password.
func (a *App) SaveServer(l server.Login) (docker.DockerContext, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	l.Password = ""
	c, err := server.Dial(ctx, l)
	if err != nil {
		return docker.DockerContext{}, err
	}
	defer c.Close()
	r, err := server.Look(ctx, c, nil)
	if err != nil {
		return docker.DockerContext{}, err
	}
	if !r.Ready {
		return docker.DockerContext{}, errors.New("the server does not have everything that is needed yet: check it again")
	}
	name := strings.TrimSpace(l.Name)
	if name == "" {
		name = strings.TrimSpace(l.Host)
	}
	d := docker.DockerContext{Name: name, Type: docker.ContextSSH, Host: l.Endpoint(), SSHUser: strings.TrimSpace(l.User),
		RemoteSocket: r.Socket, Environment: "staging", Description: r.OS}
	// The same server added again is the same environment.
	for _, old := range a.contexts.List() {
		if old.Type == docker.ContextSSH && old.Host == d.Host {
			d.ID, d.Environment = old.ID, old.Environment
		}
	}
	return a.SaveDockerContext(d)
}
