package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// Local domains: the proxy that gives every running container a name under .localhost
// (docker.DomainTable). It listens on this machine's loopback only, on a port of its own: a
// workspace's gateway keeps 80.

const defaultDomainsPort = 7080

// DomainsInfo is the proxy's state, for Docker's Settings tab and the links.
type DomainsInfo struct {
	On        bool   `json:"on"`
	Port      int    `json:"port"`
	Listening bool   `json:"listening"`
	Error     string `json:"error,omitempty"`
}

type domainServer struct {
	mu      sync.Mutex
	on      bool
	port    int
	err     string
	servers []*http.Server
}

// startDomains (re)starts the proxy as the settings say.
func (a *App) startDomains() DomainsInfo {
	a.mu.Lock()
	on, port := !a.settings.DomainsOff, a.settings.DomainsPort
	a.mu.Unlock()
	if port <= 0 {
		port = defaultDomainsPort
	}
	d := &a.domains
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeLocked()
	d.on, d.port, d.err = on, port, ""
	if !on {
		return d.infoLocked()
	}
	handler := docker.NewDomainProxy(func() []docker.Domain { return a.collector.Latest().Domains }, port)
	handler.Fresh = a.freshDomains
	// Browsers try ::1 as well as 127.0.0.1 for a name under .localhost: both, where there is IPv6.
	for i, addr := range []string{"127.0.0.1", "::1"} {
		l, err := net.Listen("tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		if err != nil {
			if i == 0 {
				d.err = listenError(port, err)
				break
			}
			continue
		}
		srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		d.servers = append(d.servers, srv)
		go func() { _ = srv.Serve(l) }()
	}
	return d.infoLocked()
}

// freshDomains reads the containers again, for a name a container started a moment ago has: the
// collector's last read (every few seconds, stats and all) may be from before it.
func (a *App) freshDomains(ctx context.Context) []docker.Domain {
	snap := a.collector.Latest()
	cs, err := docker.Containers(run.Look(ctx))
	if err != nil {
		return snap.Domains
	}
	return docker.DomainTable(cs, snap.HostAddress, snap.Local, snap.DomainsDirect)
}

func (d *domainServer) closeLocked() {
	for _, s := range d.servers {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = s.Shutdown(ctx)
		cancel()
	}
	d.servers = nil
}

func (d *domainServer) infoLocked() DomainsInfo {
	return DomainsInfo{On: d.on, Port: d.port, Listening: len(d.servers) > 0, Error: d.err}
}

func (d *domainServer) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeLocked()
}

// listenError says why the port could not be had, and what to do.
func listenError(port int, err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "address already in use") || strings.Contains(msg, "Only one usage"):
		return i18n.F("Port %d is taken by another program: choose another one.", port)
	case strings.Contains(msg, "access permissions"):
		return i18n.F("Port %d is reserved here (Windows keeps some ports for Hyper-V and WSL): choose another one.", port)
	case port < 1024 && strings.Contains(msg, "permission denied"):
		return i18n.F("Port %d needs administrator rights here: choose one above 1023.", port)
	}
	return msg
}

// DomainsState is the local domains' proxy as it is.
func (a *App) DomainsState() DomainsInfo {
	a.domains.mu.Lock()
	defer a.domains.mu.Unlock()
	return a.domains.infoLocked()
}

// SetDomains turns the local domains on or off and sets their port (0: the default), kept in the
// settings; the proxy starts again on it. Its error, a port that is taken, comes in the state.
func (a *App) SetDomains(on bool, port int) (DomainsInfo, error) {
	if port < 0 || port > 65535 {
		return a.DomainsState(), fmt.Errorf("a port is 1 to 65535")
	}
	if port == defaultDomainsPort {
		port = 0
	}
	a.mu.Lock()
	a.settings.DomainsOff = !on
	a.settings.DomainsPort = port
	a.mu.Unlock()
	a.saveSettings()
	return a.startDomains(), nil
}
