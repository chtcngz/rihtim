package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/lab"
	"github.com/chtcngz/rihtim/internal/perf"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
)

// The Performance screen and a service's Performance tab (frontend/perf.js). It is read while it is
// looked at; nothing of it is written anywhere.

// perfPause is how long what told nothing is left alone: a gateway that logs no requests, a container
// with no server in it.
const perfPause = 30 * time.Second

type perfWork struct {
	mu      sync.Mutex
	root    string
	logins  map[string]perf.Login // by container
	owners  map[string]perf.Owners
	idle    map[string]time.Time // containers of its image with no server in them, looked at again after a while
	traffic traffic
}

// of is the work of one workspace: another one starts afresh. p.mu is held.
func (p *perfWork) of(root string) *perfWork {
	if p.root != root || p.logins == nil {
		p.root, p.logins, p.owners, p.idle, p.traffic = root, map[string]perf.Login{}, map[string]perf.Owners{}, map[string]time.Time{}, traffic{}
	}
	return p
}

type PerfServer struct {
	perf.View
	ID         string `json:"id"`
	Service    string `json:"service"`
	Version    string `json:"version"`
	Error      string `json:"error"`
	Limited    bool   `json:"limited"`    // its login sees its own connections alone
	Statistics string `json:"statistics"` // on | ready | off
}

type PerfRequests struct {
	PerMinute float64 `json:"perMinute"`
	MeanMS    float64 `json:"meanMs"`
}

type PerfView struct {
	Servers  []PerfServer            `json:"servers"`
	Traffic  string                  `json:"traffic"` // on | off | "" (its gateway tells nothing)
	Requests map[string]PerfRequests `json:"requests"`
}

// PerfTop are a server's queries that took the most time.
type PerfTop struct {
	perf.TopList
	Statistics string     `json:"statistics"`
	Refused    string     `json:"refused"` // why they cannot be turned on from here
	CanTurnOff bool       `json:"canTurnOff"`
	Split      perf.Split `json:"split"` // for one service
}

var poolers = []string{"pgbouncer", "pgpool", "pgcat", "odyssey"}

func isPooler(image string) bool {
	image = strings.ToLower(image)
	return slices.ContainsFunc(poolers, func(p string) bool { return strings.Contains(image, p) })
}

func isPostgres(c docker.Container, project string) bool {
	return c.Project == project && c.Service != "" && c.State == "running" && !strings.EqualFold(c.Labels["com.docker.compose.oneoff"], "true") &&
		c.ExplorerType == "postgres" && !isPooler(c.Image)
}

type perfScope struct {
	config *config.Config
	state  state.State
	cl     *docker.Client
	list   []docker.Container
}

func (a *App) perfScope(ctx context.Context, root string) (perfScope, error) {
	c, st, err := a.labLoad(root)
	if err != nil {
		return perfScope{}, err
	}
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return perfScope{}, errors.New("Docker is not reachable")
	}
	list, err := running(ctx, cl)
	return perfScope{config: c, state: st, cl: cl, list: list}, slowDocker(err)
}

// slowDocker says that Docker took too long as the rest of the window does, not as a failed request.
func slowDocker(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("Docker is slow to answer (busy, starting, or waking from Resource Saver): the services' state shown is from before")
	}
	return err
}

func running(ctx context.Context, cl *docker.Client) ([]docker.Container, error) {
	return cl.ContainersFilteredAPI(ctx, false, map[string][]string{"status": {"running"}})
}

// login is the server's own user, looked for once for each container.
func (a *App) perfLogin(ctx context.Context, s perfScope, root, id string) (perf.Login, error) {
	a.perf.mu.Lock()
	l, ok := a.perf.of(root).logins[id]
	a.perf.mu.Unlock()
	if ok {
		return l, nil
	}
	if a.explorers == nil {
		return l, errors.New("service explorers are unavailable")
	}
	_, access, err := a.explorers.Access(ctx, s.cl, id)
	if err != nil {
		return l, err
	}
	l = perf.Login{Container: id, Port: access.Port, User: access.User, Password: access.Password, Database: access.Database}
	a.perf.mu.Lock()
	a.perf.of(root).logins[id] = l
	a.perf.mu.Unlock()
	return l, nil
}

// addresses tells whose each address on Docker's networks is.
func (s perfScope) addresses(ctx context.Context) map[string]perf.Peer {
	out := map[string]perf.Peer{}
	if ips, err := s.cl.ExplorerIPs(ctx); err == nil {
		for _, ip := range ips {
			out[perf.Address(ip)] = perf.Peer{Name: "datacc", Kind: perf.Tool}
		}
	}
	for _, c := range s.list {
		p := perf.Peer{Name: c.Name, Kind: perf.Other}
		if c.Project == s.config.Project && c.Service != "" {
			p = perf.Peer{Name: c.Service, Kind: perf.Service}
		}
		for _, ip := range c.IPs {
			out[perf.Address(ip)] = p
		}
	}
	// A pooler's connections are its clients': told by name where it has one alone.
	for _, c := range s.list {
		if c.Project != s.config.Project || !isPooler(c.Image) {
			continue
		}
		tables, err := s.cl.ExecOutputAPI(ctx, c.ID, []string{"cat", "/proc/net/tcp", "/proc/net/tcp6"}, nil)
		if err != nil {
			continue
		}
		pool := perf.Peer{Name: c.Service, Kind: perf.Pool}
		for _, ip := range perf.Clients(tables) {
			name := ""
			if p := out[ip]; p.Kind == perf.Service {
				name = p.Name
			}
			if !slices.Contains(pool.Uses, name) {
				pool.Uses = append(pool.Uses, name)
			}
		}
		slices.Sort(pool.Uses)
		if len(pool.Uses) == 1 && pool.Uses[0] != "" {
			pool = perf.Peer{Name: pool.Uses[0], Kind: perf.Service, Via: c.Service}
		}
		for _, ip := range c.IPs {
			out[perf.Address(ip)] = pool
		}
	}
	return out
}

// outside tells who is behind the connections that come from no container: a service in the IDE, found
// by the port its program listens on.
func (s perfScope) outside(server docker.Container) perf.Peer {
	host := perf.Peer{Kind: perf.Host}
	var ports []int
	for _, p := range server.Ports {
		if p.Public > 0 {
			ports = append(ports, p.Public)
		}
	}
	listens := map[int]string{}
	for _, svc := range s.config.Services {
		if svc.LocalPort > 0 {
			listens[svc.LocalPort] = svc.Name
		}
	}
	if len(ports) == 0 || len(listens) == 0 {
		return host
	}
	names, known := perf.HostUsers(ports, listens)
	if !known {
		return host
	}
	if len(names) == 1 {
		return perf.Peer{Name: names[0], Kind: perf.Service, IDE: true}
	}
	host.Uses = names
	return host
}

// who tells whose the connections are. addresses are older than the connections: with one that is not
// among them the containers are looked at again, for one that started meanwhile is not this computer.
func (s perfScope) who(ctx context.Context, addresses map[string]perf.Peer, server docker.Container, a perf.Activity) perf.Who {
	w := perf.Who{Addr: addresses, Self: perf.Peer{Name: server.Service, Kind: perf.Tool}, Host: perf.Peer{Kind: perf.Host}}
	if !w.Unknown(a) {
		return w
	}
	if list, err := running(ctx, s.cl); err == nil {
		s.list = list
		// The older ones stay: a container that ended meanwhile still has its connection in a.
		w.Addr = maps.Clone(addresses)
		maps.Copy(w.Addr, s.addresses(ctx))
	}
	if w.Unknown(a) {
		w.Host = s.outside(server)
	}
	return w
}

// PerfRead reads what the workspace's services do now. values: the queries keep the values in them.
func (a *App) PerfRead(root string, values bool) (PerfView, error) {
	ctx, cancel := context.WithTimeout(run.Look(a.ctx), 15*time.Second) // the window reads it again and again
	defer cancel()
	view := PerfView{Servers: []PerfServer{}, Requests: map[string]PerfRequests{}}
	s, err := a.perfScope(ctx, root)
	if run.Asleep(err) {
		return view, nil // no server runs
	}
	if err != nil {
		return view, err
	}
	addresses := s.addresses(ctx)
	var servers []docker.Container
	a.perf.mu.Lock()
	for _, c := range s.list {
		if isPostgres(c, s.config.Project) && time.Since(a.perf.of(root).idle[c.ID]) > perfPause {
			servers = append(servers, c)
		}
	}
	a.perf.mu.Unlock()
	slices.SortFunc(servers, func(a, b docker.Container) int { return strings.Compare(a.Service+a.Name, b.Service+b.Name) })
	view.Servers = make([]PerfServer, len(servers))
	var wg sync.WaitGroup
	for i, c := range servers {
		wg.Go(func() {
			out := PerfServer{ID: c.ID, Service: c.Service}
			l, err := a.perfLogin(ctx, s, root, c.ID)
			var got perf.Activity
			if err == nil {
				got, err = perf.Read(ctx, s.cl.ExecOutputAPI, l)
			}
			if errors.Is(err, perf.ErrNoServer) {
				a.perf.mu.Lock()
				a.perf.of(root).idle[c.ID] = time.Now()
				a.perf.mu.Unlock()
				return
			}
			if err != nil {
				out.Error = i18n.Error(err.Error())
				out.View = perf.Look(got, perf.Who{}, false)
				view.Servers[i] = out
				return
			}
			who := s.who(ctx, addresses, c, got)
			out.View = perf.Look(got, who, values)
			out.Version, out.Limited, out.Statistics = got.VersionName(), !got.Super, got.Statistics()
			view.Servers[i] = out
			a.perfSeen(root, c.ID, got, who)
		})
	}
	wg.Go(func() { view.Traffic, view.Requests = a.perfTraffic(ctx, root, s, addresses) })
	wg.Wait()
	view.Servers = slices.DeleteFunc(view.Servers, func(s PerfServer) bool { return s.ID == "" })
	return view, a.labStill(root)
}

func (a *App) perfSeen(root, id string, got perf.Activity, who perf.Who) perf.Owners {
	a.perf.mu.Lock()
	defer a.perf.mu.Unlock()
	p := a.perf.of(root)
	if p.owners[id] == nil {
		p.owners[id] = perf.Owners{}
	}
	p.owners[id].See(got, who)
	return p.owners[id].Clone()
}

// perfServer is one server of the workspace, by its container.
func (a *App) perfServer(ctx context.Context, root, id string) (perfScope, docker.Container, perf.Login, error) {
	s, err := a.perfScope(ctx, root)
	if err != nil {
		return s, docker.Container{}, perf.Login{}, err
	}
	i := slices.IndexFunc(s.list, func(c docker.Container) bool { return c.ID == id && isPostgres(c, s.config.Project) })
	if i < 0 {
		return s, docker.Container{}, perf.Login{}, errors.New("this PostgreSQL does not run any more")
	}
	l, err := a.perfLogin(ctx, s, root, id)
	return s, s.list[i], l, err
}

// PerfTop reads the queries that took the most time in a server, or a service's own where they can be
// told from the others'.
func (a *App) PerfTop(root, id, service string) (PerfTop, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	out := PerfTop{TopList: perf.TopList{Rows: []perf.Top{}}, Split: perf.Split{With: []string{}, Also: []string{}}}
	s, server, l, err := a.perfServer(ctx, root, id)
	if err != nil {
		return out, err
	}
	got, err := perf.Read(ctx, s.cl.ExecOutputAPI, l)
	if err != nil {
		return out, err
	}
	out.Statistics = got.Statistics()
	owners := a.perfSeen(root, id, got, s.who(ctx, s.addresses(ctx), server, got))
	mayUse(owners, s.config, s.state, server.Service)
	if service != "" {
		out.Split = owners.Of(service)
	}
	setup, err := perf.ReadSetup(ctx, s.cl.ExecOutputAPI, l)
	if err != nil {
		return out, err
	}
	out.CanTurnOff = setup.CanTurnOff()
	if _, err := setup.On(); err != nil {
		out.Refused = i18n.Error(err.Error())
	}
	if out.Statistics != "on" || service != "" && !out.Split.Exact {
		return out, a.labStill(root)
	}
	list, err := perf.ReadTop(ctx, s.cl.ExecOutputAPI, l, got, out.Split.Accounts)
	if err != nil {
		return out, err
	}
	for i, r := range list.Rows {
		list.Rows[i].Service = owners.Name(perf.Account{User: r.User, Database: r.Database})
	}
	out.TopList = list
	return out, a.labStill(root)
}

// mayUse adds the services that are set up to use an account and have no connection now: what they
// asked before is in the same sums. One that names no user may use any.
func mayUse(o perf.Owners, c *config.Config, st state.State, server string) {
	for _, m := range lab.Inspect(c, st).Services {
		svc := c.Service(m.Name)
		if !m.Enabled || isPooler(svc.Image) || len(o.Of(m.Name).Accounts) > 0 ||
			!slices.ContainsFunc(m.Links, func(l lab.Link) bool { return l.Target == server && l.Source != "depends_on" }) {
			continue
		}
		users := map[string]bool{}
		for _, p := range svc.Env.With(st.Env[m.Name]) {
			if u := perf.UserIn(p.Key, p.Value); u != "" {
				users[u] = true
			}
		}
		for account := range o {
			if len(users) == 0 || users[account.User] {
				o.Add(account, m.Name, perf.Service)
			}
		}
	}
}

// PerfReset starts a server's counting again.
func (a *App) PerfReset(root, id string) error {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	s, _, l, err := a.perfServer(ctx, root, id)
	if err != nil {
		return err
	}
	got, err := perf.Read(ctx, s.cl.ExecOutputAPI, l)
	if err != nil {
		return err
	}
	return perf.ResetTop(ctx, s.cl.ExecOutputAPI, l, got)
}

// PerfStatistics turns a server's query statistics on or off, restarting it where that is needed.
func (a *App) PerfStatistics(root, id string, on bool) (string, error) {
	_, server, l, err := a.perfServer(a.ctx, root, id)
	if err != nil {
		return "", err
	}
	title := map[bool]string{true: "Query statistics on: ", false: "Query statistics off: "}[on] + server.Service
	return a.start(title, server.Service, false, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		if s.Root != root {
			return errLabMoved()
		}
		ctx = run.PinDocker(ctx)
		cl := a.contexts.ActiveClient()
		if cl == nil {
			return errors.New("Docker is not reachable")
		}
		setup, err := perf.ReadSetup(ctx, cl.ExecOutputAPI, l)
		if err != nil {
			return err
		}
		way := setup.Off
		if on {
			way = setup.On
		}
		change, err := way()
		if err != nil {
			return err
		}
		if err := perf.Apply(ctx, cl.ExecOutputAPI, l, change.Before); err != nil {
			return err
		}
		if change.Restart {
			if err := s.Restart(ctx, out, server.Service); err != nil {
				return err
			}
			wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if err := perf.Ready(wait, cl.ExecOutputAPI, l); err != nil {
				return fmt.Errorf("PostgreSQL did not answer after its restart: %w", err)
			}
		}
		return perf.Apply(ctx, cl.ExecOutputAPI, l, change.After)
	})
}

// --- the gateway's requests ---------------------------------------------------------------------------

const (
	trafficSpan = time.Minute
	trafficRows = 5001
)

type seenRequest struct {
	at      time.Time
	service string
	ms      float64
}

// traffic is the last minute of a gateway's access log.
type traffic struct {
	gateway, cursor string
	from            time.Time // since when it is whole
	rows            []seenRequest
	logs            bool
	looked          time.Time
}

func (t *traffic) add(sample StudioSample, limited bool, name func(addr string) string) {
	for _, r := range sample.Requests {
		t.logs = true
		if s := name(r.ServiceAddr); s != "" {
			t.rows = append(t.rows, seenRequest{r.StartUTC, s, r.DurationMS})
		}
	}
	if sample.Cursor != "" {
		t.cursor = sample.Cursor
	}
	if limited && len(sample.Requests) > 0 {
		// Those before were cut off: the sums begin here.
		t.from = sample.Requests[0].StartUTC
		t.rows = slices.DeleteFunc(t.rows, func(r seenRequest) bool { return r.at.Before(t.from) })
	}
}

func (t *traffic) sums(now time.Time) map[string]PerfRequests {
	if old := now.Add(-trafficSpan); t.from.Before(old) {
		t.from = old
	}
	t.rows = slices.DeleteFunc(t.rows, func(r seenRequest) bool { return r.at.Before(t.from) })
	out := map[string]PerfRequests{}
	for _, r := range t.rows {
		s := out[r.service]
		s.PerMinute++
		s.MeanMS += r.ms
		out[r.service] = s
	}
	minutes := max(now.Sub(t.from), time.Second).Minutes()
	for name, s := range out {
		out[name] = PerfRequests{PerMinute: s.PerMinute / minutes, MeanMS: s.MeanMS / s.PerMinute}
	}
	return out
}

func (a *App) perfTraffic(ctx context.Context, root string, s perfScope, addresses map[string]perf.Peer) (string, map[string]PerfRequests) {
	none := map[string]PerfRequests{}
	if s.config.Gateway.Kind != config.Traefik {
		return "", none
	}
	id, err := studioGateway(s.list, s.config.Project, s.config.GatewayName())
	if err != nil {
		return "", none
	}
	store, _ := generate.ReadStudio(s.config)
	now := time.Now()
	a.perf.mu.Lock()
	t := a.perf.of(root).traffic
	a.perf.mu.Unlock()
	if t.gateway != id {
		t = traffic{gateway: id, from: now.Add(-trafficSpan)}
	}
	if !store.Current.Access && !t.logs && now.Sub(t.looked) < perfPause {
		return "off", none
	}
	// Away for more than the span: only its end matters.
	since := now.Add(-trafficSpan)
	if at, err := time.Parse(time.RFC3339Nano, t.cursor); err == nil && at.After(since) {
		since = at.Add(time.Nanosecond) // the engine gives the line of that time too
	} else {
		t.rows, t.from = nil, since
	}
	logs, err := s.cl.ContainerLogsSince(ctx, id, trafficRows, since)
	if err != nil {
		return "", none
	}
	hosts, ports := s.config.HostNames(), map[string]string{}
	for _, svc := range s.config.Services {
		if svc.LocalPort > 0 {
			ports[strconv.Itoa(svc.LocalPort)] = svc.Name
		}
	}
	limited := strings.Count(logs, "\n") >= trafficRows
	t.add(studioSample(logs), limited, func(addr string) string { return servedBy(addr, addresses, hosts, ports) })
	t.looked = now
	sums := t.sums(now)
	a.perf.mu.Lock()
	a.perf.of(root).traffic = t
	a.perf.mu.Unlock()
	if !t.logs && !store.Current.Access {
		return "off", none
	}
	return "on", sums
}

// servedBy is the service at an address the gateway sent a request to: a container's, by its name or
// its address, or on this computer the one with that port.
func servedBy(addr string, addresses map[string]perf.Peer, hosts, ports map[string]string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	if name := hosts[host]; name != "" {
		return name
	}
	if p, ok := addresses[perf.Address(host)]; ok {
		if p.Kind == perf.Service {
			return p.Name
		}
		return ""
	}
	return ports[port]
}
