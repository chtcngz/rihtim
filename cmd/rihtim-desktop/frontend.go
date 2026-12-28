package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/browser"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/perf"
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
	stripped  string // what the gateway takes off the page's paths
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
	route := strings.TrimSuffix(svc.Route, "/")
	if svc.Strips() {
		f.stripped = route
	}
	f.collect = browser.Service{Key: springKey(root, svc.Name), Name: svc.Name, Port: svc.Port, Route: route, Project: c.Project,
		Networks: slices.Sorted(maps.Keys(d.Networks)), SwitchDir: filepath.Join(c.HomeDir(), state.Dir, state.SwitchDir),
		Image: a.relayImage, Get: a.frontendFile(root, svc.Name, svc.Port, f.stripped),
		Leads: leads(generate.RouteOwners(c, s.state)), Behind: a.frontendBehind(root), Built: a.frontendBuilt(root, svc.Name)}
	return f, nil
}

// maxFrontendFile holds a source map of a large project.
const maxFrontendFile = 128 << 20

type frontendAsk func(ctx context.Context, path string, header http.Header) (browser.Answer, error)

// frontendWay asks the service itself, from inside its container's network: the gateway may want a
// login, or a certificate this computer does not know. A connection there is a helper container, which
// takes a second to start: the requests share it until the way is closed.
func (a *App) frontendWay(ctx context.Context, root, name string, port int, prefix string) (frontendAsk, func(), error) {
	s, err := a.springService(ctx, root, name)
	if err != nil || !s.container.Running {
		return nil, nil, browser.ErrUnreachable
	}
	way := &spring.Container{ID: s.container.ID, Image: a.relayImage}
	client := http.Client{Transport: &http.Transport{DisableCompression: true, MaxConnsPerHost: 1, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return way.Dial(ctx, port) }}}
	ask := func(ctx context.Context, path string, header http.Header) (browser.Answer, error) {
		return frontendGet(ctx, &client, "http://localhost"+browser.PathIn(prefix, path), header)
	}
	return ask, func() { client.CloseIdleConnections(); way.Close() }, nil
}

func frontendGet(ctx context.Context, client *http.Client, address string, header http.Header) (browser.Answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return browser.Answer{}, err
	}
	maps.Copy(req.Header, header)
	resp, err := client.Do(req)
	if err != nil {
		return browser.Answer{}, browser.ErrUnreachable
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFrontendFile+1))
	if err != nil {
		return browser.Answer{}, browser.ErrUnreachable
	}
	if len(data) > maxFrontendFile {
		return browser.Answer{}, errors.New(req.URL.Path + " is too large")
	}
	return browser.Answer{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

// frontendFile reads what the service serves at a path.
func (a *App) frontendFile(root, name string, port int, prefix string) func(context.Context, string) ([]byte, error) {
	return func(ctx context.Context, path string) ([]byte, error) {
		ask, done, err := a.frontendWay(ctx, root, name, port, prefix)
		if err != nil {
			return nil, err
		}
		defer done()
		got, err := ask(ctx, path, nil)
		if err == nil && got.Status != http.StatusOK {
			err = fmt.Errorf("%s: %d %s", path, got.Status, http.StatusText(got.Status))
		}
		return got.Body, err
	}
}

// FrontendChecks is how a service's page was built and is served.
type FrontendChecks struct {
	browser.Checks
	Root string `json:"root"` // the page's path as the service itself has it
}

// FrontendCheck looks at the page's files as the service serves them. It only reads.
func (a *App) FrontendCheck(root, name string) (FrontendChecks, error) {
	if err := a.labStill(root); err != nil {
		return FrontendChecks{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	f, err := a.frontendService(ctx, root, name)
	if err != nil {
		return FrontendChecks{}, err
	}
	if !f.Page || !f.container.Running || f.Why == "ide" {
		return FrontendChecks{}, errors.New("nothing to collect from: " + strings.TrimSpace(name+" "+f.Why))
	}
	ask, done, err := a.frontendWay(ctx, root, name, f.service.Port, f.stripped)
	if err != nil {
		return FrontendChecks{}, err
	}
	defer done()
	c := browser.Checked{Page: f.collect.Route + "/", Framework: f.Framework, Env: f.container.Env, Get: ask}
	if at, err := url.Parse(f.URL); err == nil && at.Host != "" {
		c.Own = at.Host
		// Only what the gateway answers with is read, and nothing secret is sent: its certificate may be the developer's own.
		client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec
		c.Outside = func(ctx context.Context, path string, header http.Header) (browser.Answer, error) {
			return frontendGet(ctx, &client, at.Scheme+"://"+at.Host+(&url.URL{Path: path}).EscapedPath(), header)
		}
	}
	got, err := browser.Look(ctx, c)
	if err != nil {
		applog.For("frontend").Warn("the page cannot be checked", "service", name, "err", err)
	}
	return FrontendChecks{Checks: got, Root: browser.PathIn(f.stripped, c.Page)}, err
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

// leads tells whose route a path is under: the longest one counts, as at the gateway.
func leads(owners map[string]string) func(string) string {
	return func(path string) string {
		best, name := -1, ""
		for route, owner := range owners {
			route = strings.TrimSuffix(route, "/")
			if len(route) > best && strings.HasPrefix(path, "/") && (path == route || strings.HasPrefix(path, route+"/")) {
				best, name = len(route), owner
			}
		}
		return name
	}
}

// frontendBehind finds a service's longest query on the workspace's databases, begun after since: an
// older one has nothing to do with the request that is waited for.
func (a *App) frontendBehind(root string) func(context.Context, string, time.Time) *browser.Behind {
	return func(ctx context.Context, service string, since time.Time) *browser.Behind {
		view, err := a.PerfRead(root, false)
		if err != nil || ctx.Err() != nil {
			return nil
		}
		return behind(view.Servers, service, time.Since(since)+100*time.Millisecond)
	}
}

func behind(servers []PerfServer, service string, within time.Duration) *browser.Behind {
	var out *browser.Behind
	for _, s := range servers {
		who := map[int]string{}
		for _, o := range s.Ops {
			who[o.PID] = o.Who
		}
		for _, o := range s.Ops {
			if o.Who != service || o.State != perf.Running && o.State != perf.Waiting || o.QueryMS > within.Milliseconds() || out != nil && o.QueryMS <= out.MS {
				continue
			}
			out = &browser.Behind{DB: s.Service, Query: o.Query, MS: o.QueryMS, Lock: o.State == perf.Waiting}
			if len(o.By) > 0 {
				out.By = who[o.By[0]]
			}
		}
	}
	return out
}

// frontendBuilt is the image the service runs: another one is another build.
func (a *App) frontendBuilt(root, name string) func(context.Context) string {
	return func(ctx context.Context) string {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		s, err := a.springService(ctx, root, name)
		if err != nil {
			return ""
		}
		return s.container.ImageID
	}
}

// FrontendHide is a text without what belongs to somebody, to be given to an AI: addresses, keys,
// names, and the words the person wants left out as well; nil: those they named before.
func (a *App) FrontendHide(text string, words []string) (string, error) {
	names := a.diag.names
	if names == nil {
		return "", errors.New("the text cannot be made anonymous now")
	}
	if words != nil {
		a.hideWords(words)
	}
	return codeDots.Replace(names.Text(codeLine.ReplaceAllStringFunc(text, keepMembers))), nil
}

// In a line of code, item.no and order.ad are a thing's members, not the domains they look like.
// Only between signs of code: in a sentence, a string or a comment they may be somebody's address.
var (
	codeLine = regexp.MustCompile(`(?m)^    \S+:\d+  .+$`) // as the page writes a place
	member   = regexp.MustCompile(`([({\[=:,!&|?+]\s*|="|\{\{\s*)([A-Za-z_$][\w$]*)\.([a-z]{2,})(\s*(?:[,;)}\]=+*?&|!<>]|"|$))`)
	comment  = regexp.MustCompile(`(^|[^:"'])//.*$`)
	codeDots = strings.NewReplacer(memberDot, ".")
)

const memberDot = "\ue000"

func keepMembers(line string) string {
	rest := ""
	if at := comment.FindStringIndex(line); at != nil {
		line, rest = line[:at[0]], line[at[0]:]
	}
	for range 2 { // one's end is the next one's beginning
		line = member.ReplaceAllString(line, "${1}${2}"+memberDot+"${3}${4}")
	}
	return line + rest
}
