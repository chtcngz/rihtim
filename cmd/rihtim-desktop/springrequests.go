package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/state"
)

// A Spring service's requests in datacc's API client (frontend/springrequests.js): its OpenAPI document is
// read here, opened or added where it is missing, and given to datacc as a collection.

// SpringRequests is what a service tells of its requests, or what keeps it from that.
type SpringRequests struct {
	spring.Docs
	Where  string `json:"where"`  // container | ide | "" (it does not run)
	Source string `json:"source"` // the collection's own name, for good
	Base   string `json:"base"`   // where datacc reaches the service
	// The project turned its document off, and Rıhtım opened it; or Rıhtım added springdoc.
	Opened bool `json:"opened"`
	Added  bool `json:"added"`
	CanAdd bool `json:"canAdd"`
	// Its Actuator can be opened (SpringOpen) to list the paths.
	CanOpen bool `json:"canOpen"`
	// For a service in the IDE: what opens its document.
	Values map[string]string `json:"values"`
}

// SpringRequests looks for the service's requests. list: its Actuator's list of paths will do.
func (a *App) SpringRequests(root, name string, list bool) (SpringRequests, error) {
	v, s, err := a.springRequests(a.ctx, root, name, list)
	if err != nil || v.State != spring.Ready {
		return v, err
	}
	_, v.Base, err = explorer.HTTPAt(s.container, s.service.Name, v.Port, s.Where == "ide")
	if err != nil {
		return v, err
	}
	return v, a.labStill(root)
}

func (a *App) springRequests(ctx context.Context, root, name string, list bool) (SpringRequests, springService, error) {
	s, err := a.springService(ctx, root, name)
	v := SpringRequests{Where: s.Where}
	if err != nil {
		return v, s, err
	}
	name = s.service.Name
	v.Source = s.config.Project + "/" + name
	added := s.state.Actuators[name]
	v.Added = added.Has(state.DocsPart)
	v.Opened = !v.Added && s.state.Env[name][spring.DocsKey] != ""
	if s.Where == "" {
		return v, s, nil
	}
	target, way := a.springTarget(root, s)
	t := spring.DocsTarget{Target: target, Added: v.Added, List: list}
	if s.Where == "ide" {
		v.Values = spring.DocsValues()
		if b := s.service.Build; b != nil && b.Repo == "" && !b.Remote {
			dir := s.config.Abs(b.Context)
			// Its container may have been made of another version of the project: what is there now tells.
			t.Settings, t.Added = spring.SourceSettings(dir, target.Env), spring.SourceDocs(dir)
		}
	} else if p, err := a.spring.Program(ctx, s.container); err == nil {
		t.Program = &p
		v.CanAdd = !v.Added && spring.CanAddDocs(s.container, a.spring.Of(ctx, s.container), p.Libs, added != nil)
		// Nothing better can be had.
		t.List = list || !v.CanAdd
	}
	if v.Docs, err = a.spring.Docs(ctx, t, way()); err != nil {
		return v, s, err
	}
	if v.State == spring.Missing && s.Where == "container" && !v.CanAdd && !v.CanList {
		// Its Actuator lists the paths once it is opened.
		look, err := a.spring.Look(ctx, target, way)
		v.CanOpen = err == nil && (look.State == spring.Closed || look.State == spring.Ready)
	}
	return v, s, nil
}

// SpringDocsLogin is the login the service's document asks for, kept while Rıhtım runs.
func (a *App) SpringDocsLogin(root, name string, login spring.DocsLogin) error {
	if err := a.labStill(root); err != nil {
		return err
	}
	a.spring.SetDocsLogin(springKey(root, name), login)
	return nil
}

// SpringDocsOpen opens the document the service's project turned off, by its environment, or closes it again.
func (a *App) SpringDocsOpen(root, name string, open bool) (string, error) {
	s, err := a.springContainer(root, name)
	if err != nil {
		return "", err
	}
	return a.SetEnv(s.service.Name, spring.DocsOpening(open))
}

// SpringDocsAdd gives the service springdoc from outside, or takes it away, as SpringAdd does an Actuator.
func (a *App) SpringDocsAdd(root, name string, on bool) (string, error) {
	s, err := a.springContainer(root, name)
	if err != nil {
		return "", err
	}
	name = s.service.Name
	if !on {
		return a.takeFrom(s, state.DocsPart, "Take the added springdoc from "+name, spring.DocsOpening(false))
	}
	return a.addTo(s, root, state.DocsPart, "Add springdoc to "+name, spring.DocsOpening(true), spring.DocsOpening(false),
		func(ctx context.Context) string { return a.docsFail(ctx, root, name) })
}

func (a *App) springContainer(root, name string) (springService, error) {
	s, err := a.springService(a.ctx, root, name)
	if err == nil && s.container.ID == "" {
		err = errors.New(i18n.F("%s has no container", s.service.Name))
	}
	return s, err
}

// docsFail waits for the service to start with springdoc and show its document, and tells why it does not.
func (a *App) docsFail(ctx context.Context, root, name string) string {
	for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); {
		v, s, err := a.springRequests(ctx, root, name, false)
		switch {
		case err == nil && s.container.ID != "" && (!s.container.Running || s.container.Restarts > 0):
			log, _ := run.Output(ctx, "", "docker", "logs", "--tail", "15", s.container.ID)
			return strings.TrimSpace(log) + " "
		case err != nil || v.State == "" || v.State == spring.Starting:
		case v.State == spring.Ready || v.State == spring.Login:
			return ""
		case v.State == spring.Failed:
			return v.Reason
		default:
			return i18n.T("It started, but does not show its requests")
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return ""
}

// OpenHTTP opens datacc's API client beside a service, for its requests.
func (a *App) OpenHTTP(root, name string) (explorer.SessionInfo, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return explorer.SessionInfo{}, err
	}
	network, _, err := explorer.HTTPAt(s.container, s.service.Name, 1, s.Where == "ide")
	if err != nil {
		return explorer.SessionInfo{}, err
	}
	return a.openExplorer(s.container.ID, func(_ context.Context, m *explorer.Manager) (explorer.SessionInfo, error) {
		return m.OpenHTTP(s.container, s.service.Name, network)
	})
}
