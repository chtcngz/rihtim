package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// The Spring tab of a service (frontend/spring.js). As the Workspace Tools' (lab.go), each call names
// the workspace it is about.

// SpringApp is what a service's page needs to know to have the tab.
type SpringApp struct {
	Spring  bool   `json:"spring"`
	Version string `json:"version"`
	Main    string `json:"main"`  // the main class: its package is the developer's code
	Where   string `json:"where"` // container | ide | "" (it does not run)
}

type SpringView struct {
	SpringApp
	spring.View
	Opened bool              `json:"opened"` // the endpoints were opened from here
	Values map[string]string `json:"values"` // what opens them
}

type springService struct {
	SpringApp
	config    *config.Config
	state     state.State
	service   *config.Service
	container docker.ContainerDetails
}

func (a *App) springService(ctx context.Context, root, name string) (springService, error) {
	c, st, err := a.labLoad(root)
	if err != nil {
		return springService{}, err
	}
	svc := c.Service(name)
	if svc == nil {
		return springService{}, errors.New("no such service: " + name)
	}
	s := springService{config: c, state: st, service: svc}
	local := stack.IsLocal(svc, st)
	if cl := a.contexts.ActiveClient(); cl != nil {
		list, err := cl.ContainersFilteredAPI(ctx, false, map[string][]string{"label": {
			"com.docker.compose.project=" + c.Project, "com.docker.compose.service=" + svc.Name, "com.docker.compose.oneoff=False"}})
		if err != nil && !local {
			return s, err
		}
		id := ""
		for _, k := range list {
			if id == "" || k.State == "running" {
				id = k.ID
			}
		}
		if id != "" {
			if s.container, err = cl.ContainerDetailsAPI(ctx, id); err != nil && !local {
				return s, err
			}
		}
		if s.container.ID != "" {
			app := a.spring.Of(ctx, s.container)
			s.Spring, s.Version, s.Main = app.Spring, app.Version, app.Main
		}
	}
	if b := svc.Build; !s.Spring && local && b != nil && b.Repo == "" && !b.Remote {
		s.Spring = spring.Source(c.Abs(b.Context))
	}
	switch {
	case !s.Spring:
	case local && stack.Listening(svc.LocalPort):
		s.Where = "ide"
	case s.container.Running:
		s.Where = "container"
	}
	return s, nil
}

// SpringApp tells whether a service is a Spring Boot one, and where it runs.
func (a *App) SpringApp(root, name string) (SpringApp, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	s, err := a.springService(ctx, root, name)
	return s.SpringApp, err
}

func springKey(root, name string) string { return root + "\n" + name }

// SpringLook reads the service's log levels, or tells what keeps them from being read.
func (a *App) SpringLook(root, name string) (SpringView, error) {
	s, err := a.springService(a.ctx, root, name)
	v := SpringView{SpringApp: s.SpringApp}
	if err != nil || s.Where == "" {
		return v, err
	}
	name = s.service.Name
	t := spring.Target{Key: springKey(root, name), ID: s.container.ID, Env: s.container.Env, Ports: s.service.ContainerPorts(), Known: s.container.NetworkMode == "host", Started: s.container.Started}
	way := func() spring.Way { return &spring.Container{ID: s.container.ID, Image: a.relayImage} }
	if s.Where == "ide" {
		t.ID, t.Known, t.Env, t.Ports = "ide", true, map[string]string{}, []int{s.service.LocalPort}
		for _, p := range stack.IDEValues(s.config, s.state, s.service) {
			t.Env[p.Key] = p.Value
		}
		// The gateway finds it at its local port, whatever its settings say.
		delete(t.Env, "SERVER_PORT")
		way = func() spring.Way { return spring.Machine{} }
	}
	v.View, err = a.spring.Look(a.ctx, t, way)
	if err != nil {
		return v, err
	}
	v.Opened = springOpened(s.state.Env[name])
	v.Values = map[string]string{}
	for k, value := range spring.Opening(s.config, name, t.Env, s.container.Healthcheck) {
		// On this computer it needs no port of its own: nothing outside reaches it.
		if s.Where != "ide" || k == spring.ExposeKey {
			v.Values[k] = *value
		}
	}
	return v, a.labStill(root)
}

func springOpened(env map[string]string) bool {
	return strings.HasPrefix(env[spring.ExposeKey], strings.Join(spring.Endpoints, ","))
}

// SpringLevel gives a logger a level, until the service starts again; "" gives it back what it had.
func (a *App) SpringLevel(root, name, logger, level string) (spring.View, error) {
	if err := a.labStill(root); err != nil {
		return spring.View{}, err
	}
	return a.spring.SetLevel(a.ctx, springKey(root, name), logger, level)
}

// SpringTopic turns the logs of a subject (SQL, web requests…) on or off.
func (a *App) SpringTopic(root, name, topic string, on bool) (spring.View, error) {
	if err := a.labStill(root); err != nil {
		return spring.View{}, err
	}
	return a.spring.SetTopic(a.ctx, springKey(root, name), topic, on)
}

// SpringLogin is the login of the service's Actuator, kept while Rıhtım runs.
func (a *App) SpringLogin(root, name, user, password string) error {
	if err := a.labStill(root); err != nil {
		return err
	}
	a.spring.SetLogin(springKey(root, name), user, password)
	return nil
}

// SpringOpen opens the endpoints the tab reads, by the service's environment, or closes them again.
// Its container is made again with it.
func (a *App) SpringOpen(root, name string, open bool) (string, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return "", err
	}
	if s.container.ID == "" {
		return "", errors.New(i18n.F("%s has no container", s.service.Name))
	}
	values := map[string]*string{spring.ExposeKey: nil, spring.PortKey: nil}
	if open {
		values = spring.Opening(s.config, s.service.Name, s.container.Env, s.container.Healthcheck)
	}
	return a.SetEnv(s.service.Name, values)
}
