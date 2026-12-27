package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/browser"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/spring"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// The Frontend tab of a service that serves a web page (frontend/frontend.js): what goes wrong in the
// page while it is open in the browser. As the Workspace Tools' (lab.go), each call names the
// workspace it is about.

// FrontendApp is what a service's page needs to know to have the tab.
type FrontendApp struct {
	browser.App
	// Why nothing can be collected now: "stopped", "ide", "gateway" (it is not Traefik), "route" (the
	// gateway leads nobody to it); "" when it can.
	Why string `json:"why"`
	URL string `json:"url"` // where the developer opens the page
}

type FrontendView struct {
	FrontendApp
	On bool `json:"on"`
	browser.Seen
}

type frontendService struct {
	FrontendApp
	service   *config.Service
	container docker.ContainerDetails
	collect   browser.Service
}

func (a *App) frontendService(ctx context.Context, root, name string) (frontendService, error) {
	s, err := a.springService(ctx, root, name)
	if err != nil {
		return frontendService{}, err
	}
	c, svc, d := s.config, s.service, s.container
	f := frontendService{service: svc, container: d}
	if b := svc.Build; b != nil && b.Repo == "" && !b.Remote {
		f.App = browser.Source(c.Abs(b.Context))
	}
	if !f.Page && d.ID != "" && !s.Spring {
		f.App = browser.Detect(d.WorkDir, func(p string, max int64) ([]byte, error) { return docker.ReadHead(ctx, d.ID, p, max) })
	}
	if !f.Page {
		return f, nil
	}
	if c.Gateway.Kind == config.Traefik && svc.Route != "" && svc.Port > 0 {
		if plan, err := generate.PlanTraefik(c); err == nil {
			f.URL = generate.RouteURL(c, plan, svc)
		}
	}
	switch {
	case stack.IsLocal(svc, s.state):
		f.Why = "ide"
	case !d.Running:
		f.Why = "stopped"
	case c.Gateway.Kind != config.Traefik:
		f.Why = "gateway"
	case f.URL == "" || generate.RouteOwners(c, s.state)[svc.Route] != svc.Name:
		f.Why = "route"
	}
	// The script's own address has the route also where the service sees it: elsewhere is another's.
	route, stripped := strings.TrimSuffix(svc.Route, "/"), ""
	if svc.Strips() {
		stripped = route
	}
	f.collect = browser.Service{Key: springKey(root, svc.Name), Name: svc.Name, Port: svc.Port, Route: route, Project: c.Project,
		Networks: slices.Sorted(maps.Keys(d.Networks)), SwitchDir: filepath.Join(c.HomeDir(), state.Dir, state.SwitchDir),
		Image: a.relayImage, Get: a.frontendFile(root, svc.Name, svc.Port, stripped)}
	return f, nil
}

// maxFrontendFile holds a source map of a large project.
const maxFrontendFile = 128 << 20

// frontendFile reads what the service serves at a path, from inside its container's network: the
// gateway may want a login, or a certificate this computer does not know.
func (a *App) frontendFile(root, name string, port int, prefix string) func(context.Context, string) ([]byte, error) {
	return func(ctx context.Context, path string) ([]byte, error) {
		s, err := a.springService(ctx, root, name)
		if err != nil || !s.container.Running {
			return nil, browser.ErrUnreachable
		}
		way := &spring.Container{ID: s.container.ID, Image: a.relayImage}
		defer way.Close()
		client := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return way.Dial(ctx, port) }}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost"+browser.PathIn(prefix, path), nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, browser.ErrUnreachable
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", path, resp.Status)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFrontendFile+1))
		if err != nil {
			return nil, browser.ErrUnreachable
		}
		if len(data) > maxFrontendFile {
			return nil, errors.New(path + " is too large")
		}
		return data, nil
	}
}

// FrontendApp tells whether a service serves a page, and whether its errors can be collected.
func (a *App) FrontendApp(root, name string) (FrontendApp, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	f, err := a.frontendService(ctx, root, name)
	return f.FrontendApp, err
}

// FrontendSeen is what the service's pages told since the collecting began.
func (a *App) FrontendSeen(root, name string) (FrontendView, error) {
	if err := a.labStill(root); err != nil {
		return FrontendView{}, err
	}
	seen, on := a.browser.Seen(springKey(root, name))
	return FrontendView{On: on, Seen: seen}, nil
}

// FrontendCollect begins to collect the errors of the service's pages, or ends it. The service is not
// touched: the gateway leads its route through a relay meanwhile.
func (a *App) FrontendCollect(root, name string, on bool) (FrontendView, error) {
	if !on {
		a.browser.Stop(springKey(root, name))
		return a.FrontendSeen(root, name)
	}
	f, err := a.frontendService(a.ctx, root, name)
	if err != nil {
		return FrontendView{}, err
	}
	if f.Why != "" || !f.Page {
		return FrontendView{}, errors.New("nothing to collect from: " + strings.TrimSpace(name+" "+f.Why))
	}
	if err := a.browser.Start(a.ctx, f.collect); err != nil {
		applog.For("frontend").Error("the page cannot be watched", "service", name, "err", err)
		return FrontendView{}, err
	}
	if err := a.labStill(root); err != nil {
		a.browser.Close()
		return FrontendView{}, err
	}
	return a.FrontendSeen(root, name)
}

// FrontendClear empties the list.
func (a *App) FrontendClear(root, name string) (FrontendView, error) {
	a.browser.Clear(springKey(root, name))
	return a.FrontendSeen(root, name)
}

// FrontendRebuilt is told when the service has another container: its scripts may be others.
func (a *App) FrontendRebuilt(root, name string) { a.browser.Forget(springKey(root, name)) }
