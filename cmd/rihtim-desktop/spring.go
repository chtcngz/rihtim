package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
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
	Added  bool              `json:"added"`  // its Actuator is one added from here
	CanAdd bool              `json:"canAdd"`
	// Its OpenAPI document (springrequests.go) was opened, or its library added, from here.
	DocsOpened bool `json:"docsOpened"`
	DocsAdded  bool `json:"docsAdded"`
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

// springTarget is the service as it runs now, and the way to its ports.
func (a *App) springTarget(root string, s springService) (spring.Target, func() spring.Way) {
	name := s.service.Name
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
	return t, way
}

// SpringLook reads the service's log levels, or tells what keeps them from being read.
func (a *App) SpringLook(root, name string) (SpringView, error) {
	s, err := a.springService(a.ctx, root, name)
	v := SpringView{SpringApp: s.SpringApp}
	if err != nil {
		return v, err
	}
	added := s.state.Actuators[s.service.Name]
	v.Added = added.Has(state.ActuatorPart)
	v.DocsAdded = added.Has(state.DocsPart)
	v.DocsOpened = !v.DocsAdded && s.state.Env[s.service.Name][spring.DocsKey] != ""
	if s.Where == "" {
		return v, nil
	}
	name = s.service.Name
	t, way := a.springTarget(root, s)
	v.View, err = a.spring.Look(a.ctx, t, way)
	if err != nil {
		return v, err
	}
	if s.Where == "container" && slices.Contains([]string{spring.Closed, spring.Login, spring.Missing}, v.State) {
		// Its loggers do not tell: its libraries do.
		if p, err := a.spring.Program(a.ctx, s.container); err == nil {
			v.Serves = p.Serves
		}
	}
	v.Opened = springOpened(s.state.Env[name])
	v.CanAdd = s.Where == "container" && !v.Added && (v.DocsAdded || spring.CanAdd(s.container, a.spring.Of(a.ctx, s.container)))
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
	// The list may have been shorter in the Rıhtım that opened them.
	return strings.HasPrefix(env[spring.ExposeKey], strings.Join(spring.Endpoints[:5], ","))
}

// SpringOverview reads how the service does: its health, memory, requests and scheduled jobs.
func (a *App) SpringOverview(root, name string) (spring.Overview, error) {
	if err := a.labStill(root); err != nil {
		return spring.Overview{}, err
	}
	o, err := a.spring.Overview(a.ctx, springKey(root, name))
	if err != nil {
		return o, err
	}
	return o, a.labStill(root)
}

// SpringSettings are the service's settings, and what may be done with them.
type SpringSettings struct {
	spring.Settings
	Saved    []SpringSaved `json:"saved"`
	CanSave  bool          `json:"canSave"`
	CanAllow bool          `json:"canAllow"` // its Actuator has a port nobody else is led to
	Server   string        `json:"server"`   // the service of the workspace that is its config server
}

// SpringSaved is a setting kept for the service: it starts with it.
type SpringSaved struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// SpringSettings reads the service's settings and those saved for it.
func (a *App) SpringSettings(root, name string) (SpringSettings, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return SpringSettings{}, err
	}
	v, err := a.spring.Settings(a.ctx, springKey(root, s.service.Name))
	if err != nil {
		return SpringSettings{}, err
	}
	return s.settings(v)
}

func (s springService) settings(v spring.Settings) (SpringSettings, error) {
	out := SpringSettings{Settings: v, Saved: []SpringSaved{}}
	out.CanAllow = s.Where == "container" && springApart(s.container.Env, s.service.ContainerPorts())
	kept, own := s.state.Env[s.service.Name][spring.JSONKey]
	out.CanSave = s.Where == "container" && (own || s.container.Env[spring.JSONKey] == "")
	if s.Where == "container" && !v.Shown {
		out.Config = v.Config.With(s.container.Env)
	}
	out.Server = configService(s.config, s.service.Name, s.Where == "ide", out.Config.At)
	saved, err := spring.Saved(kept)
	if err != nil {
		out.CanSave = false
	}
	for _, k := range slices.Sorted(maps.Keys(saved)) {
		x := SpringSaved{Key: k, Value: saved[k], Secret: spring.Secretive(k, saved[k])}
		if x.Secret {
			x.Value = ""
		}
		out.Saved = append(out.Saved, x)
	}
	return out, nil
}

// configService is the workspace's service at one of the addresses: by its name among containers, by
// its port on this computer.
func configService(c *config.Config, own string, inIDE bool, at []string) string {
	for _, a := range at {
		u, err := url.Parse(a)
		if err != nil {
			continue
		}
		host := u.Hostname()
		here := host == "host.docker.internal" || inIDE && (host == "localhost" || host == "127.0.0.1")
		if !here {
			if name := c.HostNames()[host]; name != "" && name != own {
				return name
			}
			continue
		}
		port, _ := strconv.Atoi(u.Port())
		for _, s := range c.Services {
			if port == 0 || s.Name == own {
				continue
			}
			if s.LocalPort == port || slices.ContainsFunc(s.ContainerPorts(), func(p int) bool { return s.Published(p) == port }) {
				return s.Name
			}
		}
	}
	return ""
}

// springApart: the Actuator has a port of its own, which the workspace leads nobody to.
func springApart(env map[string]string, ports []int) bool {
	port, err := strconv.Atoi(strings.TrimSpace(env[spring.PortKey]))
	return err == nil && port > 0 && env[spring.PortKey] != env["SERVER_PORT"] && !slices.Contains(ports, port)
}

// SpringSecret is the value of a setting shown only when asked for.
func (a *App) SpringSecret(root, name, key string) (string, error) {
	if err := a.labStill(root); err != nil {
		return "", err
	}
	return a.spring.Secret(a.ctx, springKey(root, name), key)
}

// SpringSetting gives the running service a value for a setting, or gives it back the one it had.
func (a *App) SpringSetting(root, name, key, value string, undo bool) (SpringSettings, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return SpringSettings{}, err
	}
	v, err := a.spring.SetSetting(a.ctx, springKey(root, s.service.Name), key, value, undo)
	if err != nil {
		return SpringSettings{}, err
	}
	return s.settings(v)
}

// SpringSave keeps settings for the service (nil: no longer), which starts again with them.
func (a *App) SpringSave(root, name string, values map[string]*string) (string, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return "", err
	}
	kept, own := s.state.Env[s.service.Name][spring.JSONKey]
	if !own && s.container.Env[spring.JSONKey] != "" {
		return "", errors.New(i18n.F("%s sets %s itself: change the setting there", s.service.Name, spring.JSONKey))
	}
	text, err := spring.Save(kept, values)
	if err != nil {
		return "", err
	}
	return a.SetEnv(s.service.Name, map[string]*string{spring.JSONKey: text})
}

// SpringAllow lets Rıhtım read the values of the service's settings ("values"), or change the
// application's own while it runs ("live"), or takes that back.
func (a *App) SpringAllow(root, name, what string, on bool) (string, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return "", err
	}
	if on && !springApart(s.container.Env, s.service.ContainerPorts()) {
		return "", errors.New(i18n.T("Its Actuator shares the service's port, which others may reach"))
	}
	switch what {
	case "values":
		return a.SetEnv(s.service.Name, spring.Showing(on))
	case "live":
		return a.SetEnv(s.service.Name, spring.Changing(on, s.container.Env))
	}
	return "", errors.New("nothing to allow: " + what)
}

// SpringSQL is what the tab needs to turn the logs of a service's queries on, for all or some of its classes.
type SpringSQL struct {
	spring.Program
	On      string            `json:"on"`      // what is kept for the service or in its variables: "true" | "false" | ""
	Saved   map[string]string `json:"saved"`   // the settings kept for it, without the secret ones
	Project map[string]string `json:"project"` // what the project's own files say, without the secret ones
	CanSave bool              `json:"canSave"`
}

// SpringSQL reads the classes of the service's program and whether p6spy is in it. It needs no Actuator.
func (a *App) SpringSQL(root, name string) (SpringSQL, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	s, err := a.springService(ctx, root, name)
	if err != nil {
		return SpringSQL{}, err
	}
	if s.container.ID == "" {
		return SpringSQL{}, errors.New(i18n.F("%s has no container", s.service.Name))
	}
	p, err := a.spring.Program(ctx, s.container)
	if err != nil {
		return SpringSQL{}, err
	}
	out := s.sql()
	out.take(p)
	return out, a.labStill(root)
}

// take adds what the program itself has.
func (v *SpringSQL) take(p spring.Program) {
	v.Program, v.Project = p, map[string]string{}
	for k, x := range p.Settings {
		if !spring.Secretive(k, x) {
			v.Project[k] = x
		}
	}
	if v.On == "" {
		v.On = p.Settings[spring.DecoratorKey]
	}
}

func (s springService) sql() SpringSQL {
	kept, own := s.state.Env[s.service.Name][spring.JSONKey]
	out := SpringSQL{Saved: map[string]string{}, CanSave: own || s.container.Env[spring.JSONKey] == ""}
	saved, err := spring.Saved(kept)
	if err != nil {
		out.CanSave = false
	}
	for k, v := range saved {
		if !spring.Secretive(k, v) {
			out.Saved[k] = v
		}
	}
	out.On = saved[spring.DecoratorKey]
	if out.On == "" {
		out.On = s.container.Env["DECORATOR_DATASOURCE_ENABLED"]
	}
	return out
}

// LogSQLTargets are the PostgreSQL containers a query in a service's log may have run on; address is the
// one its log names, "" for none.
func (a *App) LogSQLTargets(root, name, address string) ([]explorer.SQLTarget, error) {
	if a.explorers == nil {
		return nil, errors.New("service explorers are unavailable")
	}
	ctx, cancel := a.withTimeout(20 * time.Second)
	defer cancel()
	s, err := a.springService(ctx, root, name)
	if err != nil {
		return nil, err
	}
	if s.container.ID == "" {
		return nil, errors.New(i18n.F("%s has no container", s.service.Name))
	}
	return a.explorers.SQLTargets(ctx, s.container, address)
}

// SpringThreads reads what the service's threads do now.
func (a *App) SpringThreads(root, name string) (spring.Threads, error) {
	if err := a.labStill(root); err != nil {
		return spring.Threads{}, err
	}
	v, err := a.spring.Threads(a.ctx, springKey(root, name))
	if err != nil {
		return v, err
	}
	return v, a.labStill(root)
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
	values := spring.Closing()
	if open {
		values = spring.Opening(s.config, s.service.Name, s.container.Env, s.container.Healthcheck)
	}
	return a.SetEnv(s.service.Name, values)
}

// SpringAdd gives the service an Actuator from outside, or takes it away: neither the project nor its
// image changes. One that does not start with it goes back to how it was.
func (a *App) SpringAdd(root, name string, on bool) (string, error) {
	s, err := a.springService(a.ctx, root, name)
	if err != nil {
		return "", err
	}
	if s.container.ID == "" {
		return "", errors.New(i18n.F("%s has no container", s.service.Name))
	}
	name = s.service.Name
	if !on {
		return a.takeFrom(s, state.ActuatorPart, "Take the added Actuator from "+name, spring.Closing())
	}
	return a.addTo(s, root, state.ActuatorPart, "Add an Actuator to "+name, spring.Opening(s.config, name, s.container.Env, s.container.Healthcheck), spring.Closing(),
		func(ctx context.Context) string { return a.springFails(ctx, root, name) })
}

// takeFrom takes a part that was added to the service away, and leaves the other.
func (a *App) takeFrom(s springService, part, label string, closing map[string]*string) (string, error) {
	name := s.service.Name
	return a.start(label, name, false, func(ctx context.Context, st *stack.Stack, out *eventWriter) error {
		return st.SetActuator(ctx, out, name, s.state.Actuators[name].Without(part), closing, false)
	})
}

// addTo adds a part to the service. fails waits for it to start, and tells what went wrong if it did.
func (a *App) addTo(s springService, root, part, label string, opening, closing map[string]*string, fails func(context.Context) string) (string, error) {
	name := s.service.Name
	was := s.state.Actuators[name]
	if was != nil && was.From != generate.ActuatorFrom(s.config, s.service) {
		was = nil // made for another command
	}
	return a.start(label, name, false, func(ctx context.Context, st *stack.Stack, out *eventWriter) error {
		add, err := a.spring.Add(ctx, s.container, was, part, state.ActuatorDir(s.config.HomeDir(), name), out)
		if err != nil {
			return err
		}
		if err := st.SetActuator(ctx, out, name, add, opening, false); err != nil {
			return err
		}
		why := fails(ctx)
		if why == "" {
			return nil
		}
		fmt.Fprintln(out, i18n.F("%s did not start with the added library: it goes back to how it was", name))
		if err := st.SetActuator(context.WithoutCancel(ctx), out, name, add.Without(part), closing, true); err != nil {
			return err
		}
		return errors.New(i18n.F("%s did not start with the added library, and is back to how it was. Its last log lines:\n%s", name, why))
	})
}

// springFails waits for the service to start, and gives the end of its log if it stops instead.
func (a *App) springFails(ctx context.Context, root, name string) string {
	for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); {
		s, err := a.springService(ctx, root, name)
		if err == nil && s.container.ID != "" && (!s.container.Running || s.container.Restarts > 0) {
			log, _ := run.Output(ctx, "", "docker", "logs", "--tail", "15", s.container.ID)
			return strings.TrimSpace(log) + " "
		}
		if v, err := a.SpringLook(root, name); err == nil && v.State != spring.Starting && v.State != spring.Missing {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return ""
}
