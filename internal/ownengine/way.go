package ownengine

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
)

// The engine reaches the world by its own way (WSL's network), which is the quicker one, or by way of
// Windows, where the helper opens each connection as any program of Windows does. The second is what a
// VPN and a web proxy leave open, whichever they are.

// Ways to choose from.
const (
	WayAuto    = "auto"
	WayWindows = "windows"
	WayDirect  = "direct"
)

// Why the way is by Windows, where the choice is Rıhtım's.
const (
	forProxy   = "proxy"
	forVPN     = "vpn"
	forBlocked = "blocked" // Windows reached what the engine did not
)

// Around is the computer's network, as Windows has it.
type Around struct {
	// Adapters of a VPN, as far as can be told: those that are no hardware and no virtual machine's.
	VPN []string `json:"vpn,omitempty"`
	// What Windows sends by those.
	Routes []netip.Prefix `json:"routes,omitempty"`
	// Mark changes with anything that matters: addresses, name servers, the proxy setting.
	Mark string `json:"-"`
}

// Net is what the helper needs of the computer's network; replaced in tests.
type Net struct {
	Around func() (Around, error)
	Proxy  func(*url.URL) (*url.URL, error)
	// Forget is told that the network is another one now.
	Forget func()
	// Roots are the certificates this computer trusts beside the world's usual ones (PEM).
	Roots    func() ([]byte, error)
	Resolver outside.Resolver
	Dial     func(ctx context.Context, network, address string) (net.Conn, error)
	// Every is how often it is looked at.
	Every time.Duration
}

// NetworkState is what the window shows of it.
type NetworkState struct {
	Way       string `json:"way"` // the choice
	ByWindows bool   `json:"byWindows"`
	Why       string `json:"why,omitempty"`
	Around
	Proxy string `json:"proxy,omitempty"` // without its password
	agent.Network
	Check *NetworkCheck `json:"check,omitempty"`
	Error string        `json:"error,omitempty"`
}

// What a check comes to.
const (
	NetworkOffline     = "offline"     // Windows does not get there either
	NetworkLogin       = "proxy-login" // the proxy wants to know who asks
	NetworkCertificate = "certificate"
	NetworkNames       = "names"
	NetworkEngine      = "engine" // Windows gets there, the engine does not
)

// NetworkCheck is one address looked at from both sides.
type NetworkCheck struct {
	At   time.Time `json:"at"`
	Host string    `json:"host"`
	Code string    `json:"code"` // "" where the engine gets there
	// From Windows: the name, and a web request through its proxy.
	Names outside.Seen `json:"names"`
	Web   outside.Seen `json:"web"`
	// From the engine.
	Engine agent.Checked `json:"engine"`
	// Docker's networks that have the same addresses as the VPN's: "172.17.0.0/16 = 172.16.0.0/12".
	Overlaps []string `json:"overlaps,omitempty"`
}

const checkHost = "registry-1.docker.io"

type way struct {
	net   Net
	dir   string
	web   outside.Web
	names outside.Names

	mu     sync.Mutex
	state  NetworkState
	poke   chan struct{}
	enough context.CancelFunc // ends a try under way: somebody chose meanwhile
}

func newWay(n Net, dir string) *way {
	if n.Around == nil {
		n.Around = func() (Around, error) { return Around{}, nil }
	}
	if n.Proxy == nil {
		n.Proxy = func(*url.URL) (*url.URL, error) { return nil, nil }
	}
	if n.Forget == nil {
		n.Forget = func() {}
	}
	if n.Roots == nil {
		n.Roots = func() ([]byte, error) { return nil, nil }
	}
	if n.Resolver == nil {
		n.Resolver = net.DefaultResolver
	}
	if n.Dial == nil {
		n.Dial = (&net.Dialer{Timeout: 20 * time.Second}).DialContext
	}
	if n.Every == 0 {
		n.Every = 3 * time.Second
	}
	w := &way{net: n, dir: dir, poke: make(chan struct{}, 1)}
	w.web = outside.Web{Dial: w.dial, Proxy: n.Proxy}
	w.names = outside.Names{Resolver: n.Resolver, Proxy: n.Proxy, OnlyV4: func() bool { return w.now().ByWindows },
		Fixed: map[string]netip.Addr{"host.docker.internal": netip.MustParseAddr(channel.HostIP), "gateway.docker.internal": netip.MustParseAddr(channel.HostIP)}}
	w.state = NetworkState{Way: WayAuto}
	if b, err := os.ReadFile(w.file("network-way")); err == nil && validWay(strings.TrimSpace(string(b))) {
		w.state.Way = strings.TrimSpace(string(b))
	}
	return w
}

func validWay(s string) bool { return s == WayAuto || s == WayWindows || s == WayDirect }

func (w *way) file(name string) string { return filepath.Join(w.dir, name) }

func (w *way) now() NetworkState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}

func (w *way) again() {
	select {
	case w.poke <- struct{}{}:
	default:
	}
}

func (w *way) choose(s string) error {
	if !validWay(s) {
		return fmt.Errorf("no such way: %s", s)
	}
	if err := files.Replace(w.file("network-way"), []byte(s+"\n"), 0o600); err != nil {
		return err
	}
	w.mu.Lock()
	w.state.Way = s
	if w.enough != nil {
		w.enough()
	}
	w.mu.Unlock()
	w.again()
	return nil
}

// dial opens a TCP connection of Windows. The containers' name for this computer is its own localhost.
func (w *way) dial(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if host == channel.HostIP || strings.EqualFold(host, "host.docker.internal") {
		if c, err := w.net.Dial(ctx, "tcp", net.JoinHostPort("127.0.0.1", port)); err == nil {
			return c, nil
		}
		return w.net.Dial(ctx, "tcp", net.JoinHostPort("::1", port))
	}
	return w.net.Dial(ctx, "tcp", address)
}

// tcp is a connection a container opened to an address of the world.
func (w *way) tcp(c net.Conn) {
	address, err := channel.To(c)
	if err != nil {
		c.Close()
		return
	}
	host, port, _ := net.SplitHostPort(address)
	name, made := "", false
	if ip, err := netip.ParseAddr(host); err == nil {
		name, made = w.names.NameOf(ip)
	}
	named := address
	if name != "" {
		named = net.JoinHostPort(name, port)
	}
	scheme := map[string]string{"80": "http", "443": "https"}[port]
	by := (*url.URL)(nil)
	if scheme != "" || made {
		if scheme == "" {
			scheme = "https"
		}
		by, _ = w.net.Proxy(&url.URL{Scheme: scheme, Host: strings.TrimSuffix(strings.TrimSuffix(named, ":80"), ":443"), Path: "/"})
	}
	if by != nil && scheme == "http" {
		// A proxy takes such requests one by one, and most do not let port 80 through otherwise.
		if channel.Reached(c, nil) == nil {
			w.web.Serve(c)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var to net.Conn
	if by != nil {
		if to, err = w.web.Open(ctx, scheme, named); err != nil && !made {
			to, err = w.dial(ctx, address) // not everything is behind the proxy
		}
	} else {
		to, err = w.dial(ctx, address)
	}
	if err != nil {
		_ = channel.Reached(c, err)
		c.Close()
		return
	}
	if channel.Reached(c, nil) != nil {
		to.Close()
		c.Close()
		return
	}
	w.needed()
	channel.Join(c, to)
}

func (w *way) udp(c net.Conn) {
	defer c.Close()
	address, err := channel.To(c)
	if err != nil {
		return
	}
	if host, port, _ := net.SplitHostPort(address); host == channel.HostIP {
		address = net.JoinHostPort("127.0.0.1", port)
	}
	to, err := w.net.Dial(context.Background(), "udp", address)
	if channel.Reached(c, err) != nil || err != nil {
		return
	}
	go func() {
		defer to.Close()
		for {
			b, err := channel.Framed(c)
			if err != nil {
				return
			}
			_, _ = to.Write(b)
		}
	}()
	b := make([]byte, 64<<10)
	for {
		n, err := to.Read(b)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // nobody listens there: the next one may still arrive
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if channel.Frame(c, b[:n]) != nil {
			return
		}
	}
}

func (w *way) name(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	q, err := channel.Framed(c)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if a, err := w.names.Answer(ctx, q); err == nil {
		_ = channel.Frame(c, a)
	}
}

// needed is told of a connection Windows opened that the engine asked for: while the engine goes its
// own way it does so only where that led nowhere.
func (w *way) needed() {
	w.mu.Lock()
	tell := w.state.Way == WayAuto && !w.state.ByWindows && w.state.Why == ""
	if tell {
		w.state.Why = forBlocked
	}
	w.mu.Unlock()
	if tell {
		w.again()
	}
}

// watch keeps the engine on the way that works, for as long as its connection lasts.
func (h *Helper) watchNetwork(ctx context.Context) {
	w := h.way
	mark, told := "", false // whether the engine was told what there is now
	var roots []byte
	sent := false
	for {
		a, err := w.net.Around()
		if err != nil {
			slog.Warn("Windows' network could not be looked at", "part", "engine-network", "err", err)
		}
		changed := !told || a.Mark != mark
		mark = a.Mark
		if changed {
			w.net.Forget()
			if pem, err := w.net.Roots(); err != nil {
				slog.Warn("Windows' certificates could not be read", "part", "engine-network", "err", err)
			} else if !sent || string(pem) != string(roots) {
				if err := h.send(ctx, http.MethodPost, "/network/roots", pem, nil); err == nil {
					roots, sent = pem, true
				} else if ctx.Err() == nil {
					slog.Warn("Windows' certificates did not reach the engine", "part", "engine-network", "err", err)
				}
			}
		}
		err = h.decide(ctx, a, changed)
		if told = err == nil; !told && ctx.Err() == nil {
			slog.Warn("the engine's way to the network could not be set", "part", "engine-network", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-w.poke:
		case <-time.After(w.net.Every):
		}
	}
}

func (h *Helper) decide(ctx context.Context, a Around, changed bool) error {
	w := h.way
	before := w.now()
	by, why := false, ""
	proxy, err := w.net.Proxy(&url.URL{Scheme: "https", Host: checkHost, Path: "/"})
	if err != nil {
		slog.Warn("Windows' proxy setting could not be read", "part", "engine-network", "err", err)
	}
	switch {
	case before.Way == WayDirect:
	case before.Way == WayWindows:
		by = true
	case proxy != nil:
		by, why = true, forProxy
	case len(a.VPN) > 0:
		by, why = true, forVPN
	case !changed && before.Why == forBlocked:
		by, why = true, forBlocked
	case !changed && !before.ByWindows:
	default:
		if h.blocked(ctx) {
			by, why = true, forBlocked
		}
	}
	shown := ""
	if proxy != nil {
		shown = proxy.Redacted()
	}
	if changed || by != before.ByWindows {
		if err := h.ask(ctx, http.MethodPost, "/network/way?windows="+map[bool]string{true: "true", false: "false"}[by], nil); err != nil {
			w.mu.Lock()
			w.state.Error = err.Error()
			w.mu.Unlock()
			return err
		}
	}
	w.mu.Lock()
	w.state.ByWindows, w.state.Why, w.state.Around, w.state.Proxy, w.state.Error = by, why, a, shown, ""
	w.mu.Unlock()
	if changed || by != before.ByWindows || why != before.Why {
		slog.Info("the engine's way to the network", "part", "engine-network", "way", before.Way, "byWindows", by, "why", why, "adapter", strings.Join(a.VPN, ", "), "proxy", shown)
		w.keep()
	}
	return nil
}

// blocked tells whether Windows reaches the internet and the engine by itself does not.
func (h *Helper) blocked(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	h.way.mu.Lock()
	h.way.enough = cancel
	h.way.mu.Unlock()
	list, err := h.way.net.Resolver.LookupIPAddr(ctx, checkHost)
	if err != nil {
		return false
	}
	at := firstV4(list)
	if at == "" {
		return false
	}
	c, err := h.way.net.Dial(ctx, "tcp", at)
	if err != nil {
		return false
	}
	c.Close()
	var seen agent.Checked
	if err := h.ask(ctx, http.MethodGet, "/network/check?only=direct&address="+url.QueryEscape(at), &seen); err != nil {
		return false
	}
	return !seen.Direct.OK && ctx.Err() == nil
}

func firstV4(list []net.IPAddr) string {
	for _, x := range list {
		if x.IP.To4() != nil {
			return net.JoinHostPort(x.IP.String(), "443")
		}
	}
	return ""
}

// networkState is what there is to tell now.
func (h *Helper) networkState(ctx context.Context) NetworkState {
	s := h.way.now()
	var n agent.Network
	if h.ask(ctx, http.MethodGet, "/network", &n) == nil {
		s.Network = n
	}
	return s
}

// checkNetwork looks at host from both sides, and keeps what it saw.
func (h *Helper) checkNetwork(ctx context.Context, host string) *NetworkCheck {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	w := h.way
	k := &NetworkCheck{At: time.Now(), Host: host}
	var list []net.IPAddr
	k.Names = outside.Timed(func() (err error) { list, err = w.net.Resolver.LookupIPAddr(ctx, host); return })
	var both sync.WaitGroup
	both.Go(func() {
		k.Web = outside.Look(ctx, host, func(r *http.Request) (*url.URL, error) { return w.net.Proxy(r.URL) }, nil)
	})
	both.Go(func() {
		if err := h.ask(ctx, http.MethodGet, "/network/check?host="+url.QueryEscape(host)+"&address="+url.QueryEscape(firstV4(list)), &k.Engine); err != nil {
			k.Engine.Web.Error = err.Error()
		}
	})
	both.Go(func() { k.Overlaps = overlaps(h.dockerNetworks(ctx), w.now().Routes) })
	both.Wait()
	k.Code = verdict(k)
	w.mu.Lock()
	w.state.Check = k
	w.mu.Unlock()
	for _, x := range []struct {
		what string
		outside.Seen
	}{{"windows names", k.Names}, {"windows web", k.Web}, {"engine direct", k.Engine.Direct}, {"engine names", k.Engine.Names}, {"engine web", k.Engine.Web}} {
		slog.Info("network check", "part", "engine-network", "step", x.what, "host", host, "ok", x.OK, "ms", x.MS, "err", x.Error, "issuer", x.Issuer)
	}
	slog.Info("network check done", "part", "engine-network", "code", k.Code, "overlaps", len(k.Overlaps))
	w.keep()
	return k
}

func verdict(k *NetworkCheck) string {
	say := strings.ToLower(k.Engine.Web.Error)
	switch {
	case k.Engine.Web.OK:
		return ""
	case strings.Contains(say, "user name and password") || strings.Contains(strings.ToLower(k.Web.Error), "proxy authentication required"):
		return NetworkLogin
	case !k.Web.OK:
		return NetworkOffline
	case strings.Contains(say, "x509") || strings.Contains(say, "certificate"):
		return NetworkCertificate
	case !k.Engine.Names.OK && strings.Contains(say, "no such host"):
		return NetworkNames
	}
	return NetworkEngine
}

func (h *Helper) dockerNetworks(ctx context.Context) (out []netip.Prefix) {
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
		return h.session().Dial(channel.Docker, 0)
	}}}
	var list []struct {
		IPAM struct{ Config []struct{ Subnet string } }
	}
	if request(ctx, &c, http.MethodGet, "/networks", nil, &list) != nil {
		return nil
	}
	for _, n := range list {
		for _, s := range n.IPAM.Config {
			if p, err := netip.ParsePrefix(s.Subnet); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

func overlaps(docker, vpn []netip.Prefix) (out []string) {
	for _, d := range docker {
		for _, v := range vpn {
			if v.Bits() > 1 && d.Overlaps(v) { // 0.0.0.0/1 is a VPN's way to say everything
				out = append(out, d.String()+" = "+v.String())
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// keep writes what is known to network.json, for a report of a problem.
func (w *way) keep() {
	if w.dir == "" {
		return
	}
	b, err := json.MarshalIndent(w.now(), "", "  ")
	if err == nil {
		err = files.Replace(w.file("network.json"), b, 0o600)
	}
	if err != nil {
		slog.Warn("network.json was not written", "part", "engine-network", "err", err)
	}
}

// signedBy tells the certificates of list that one of roots signed.
func signedBy(roots, list []*x509.Certificate) (out []*x509.Certificate) {
	for _, c := range list {
		for _, r := range roots {
			if string(c.RawIssuer) == string(r.RawSubject) && !c.Equal(r) && c.CheckSignatureFrom(r) == nil {
				out = append(out, c)
				break
			}
		}
	}
	return out
}
