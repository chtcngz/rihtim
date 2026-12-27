package ownengine

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// ports brings the containers' published ports to Windows. WSL does it by itself on most computers;
// where it does not (some of its network modes), Rıhtım listens in its place.
type ports struct {
	proxy *Proxy
	// dial opens a port in the engine's distribution.
	dial func(port int) (net.Conn, error)
	// busy tells whether something listens on it already: WSL.
	busy func(port int) bool
	// grace is how long WSL is given to do it.
	grace time.Duration

	mu   sync.Mutex
	open map[int]net.Listener
}

// published are the TCP ports the running containers have on this computer.
func (p *ports) published(ctx context.Context) ([]int, error) {
	var list []struct {
		Ports []struct {
			IP         string
			PublicPort int
			Type       string
		}
	}
	if err := p.proxy.get(ctx, "/containers/json", &list); err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	for _, c := range list {
		for _, x := range c.Ports {
			if x.Type != "tcp" || x.PublicPort == 0 {
				continue
			}
			switch x.IP {
			case "0.0.0.0", "127.0.0.1", "::", "::1", "":
				seen[x.PublicPort] = true
			}
		}
	}
	out := make([]int, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

// sync listens on what WSL did not take, and lets go of what no container publishes any more.
func (p *ports) sync(want []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open == nil {
		p.open = map[int]net.Listener{}
	}
	wanted := map[int]bool{}
	for _, n := range want {
		wanted[n] = true
	}
	for n, l := range p.open {
		if !wanted[n] {
			l.Close()
			delete(p.open, n)
		}
	}
	for _, n := range want {
		if p.open[n] != nil || p.busy(n) {
			continue
		}
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(n)))
		if err != nil {
			continue
		}
		p.open[n] = l
		go p.serve(l, n)
	}
}

func (p *ports) serve(l net.Listener, port int) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			to, err := p.dial(port)
			if err != nil {
				c.Close()
				return
			}
			channel.Join(c.(*net.TCPConn), to)
		}()
	}
}

// watch follows the containers until ctx ends.
func (p *ports) watch(ctx context.Context) {
	defer p.sync(nil)
	again := make(chan struct{}, 1)
	poke := func() {
		select {
		case again <- struct{}{}:
		default:
		}
	}
	go func() {
		for ctx.Err() == nil {
			p.events(ctx, poke)
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		}
	}()
	poke()
	for {
		select {
		case <-ctx.Done():
			return
		case <-again:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(p.grace):
		}
		if want, err := p.published(ctx); err == nil {
			p.sync(want)
		}
	}
}

// events pokes at every container that starts or ends.
func (p *ports) events(ctx context.Context, poke func()) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, `http://docker/events?filters=`+
		`%7B%22type%22%3A%5B%22container%22%5D%2C%22event%22%3A%5B%22start%22%2C%22die%22%5D%7D`, nil)
	if err != nil {
		return
	}
	r, err := p.proxy.client.Do(req)
	if err != nil {
		return
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return
	}
	poke() // what happened before they were followed
	for d := json.NewDecoder(r.Body); ; poke() {
		var one struct{}
		if err := d.Decode(&one); err != nil {
			_, _ = io.Copy(io.Discard, r.Body)
			return
		}
	}
}
