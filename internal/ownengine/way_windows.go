package ownengine

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
	"github.com/chtcngz/rihtim/internal/run"
)

func windowsNet() Net {
	return Net{Around: around, Proxy: proxies.find, Forget: proxies.forget, Roots: windowsRoots}
}

// --- adapters --------------------------------------------------------------------------------------

// notVPN are the beginnings of the descriptions of adapters that are no hardware either.
var notVPN = []string{"hyper-v virtual", "virtualbox", "vmware", "microsoft wi-fi direct", "bluetooth", "microsoft km-test", "microsoft teredo", "microsoft isatap", "microsoft 6to4", "npcap", "parallels"}

func looksLikeVPN(kind uint32, hardware bool, about string) bool {
	about = strings.ToLower(about)
	for _, n := range notVPN {
		if strings.HasPrefix(about, n) {
			return false
		}
	}
	const ppp, virtual, tunnel = 23, 53, 131
	return kind == ppp || kind == virtual || kind == tunnel || !hardware
}

func around() (Around, error) {
	var a Around
	size := uint32(32 << 10)
	var b []byte
	for {
		b = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0])), &size)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			return a, err
		}
	}
	var mark strings.Builder
	vpn := map[uint32]bool{}
	for x := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0])); x != nil; x = x.Next {
		if x.OperStatus != windows.IfOperStatusUp || x.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		about := windows.UTF16PtrToString(x.Description)
		// WSL's own switch comes and goes with it.
		if strings.HasPrefix(strings.ToLower(about), "hyper-v virtual") {
			continue
		}
		var at []string
		for u := x.FirstUnicastAddress; u != nil; u = u.Next {
			if ip := u.Address.IP(); ip != nil && !ip.IsLinkLocalUnicast() {
				at = append(at, ip.String())
			}
		}
		if len(at) == 0 {
			continue
		}
		fmt.Fprintln(&mark, x.IfIndex, about, at)
		for d := x.FirstDnsServerAddress; d != nil; d = d.Next {
			fmt.Fprintln(&mark, d.Address.IP())
		}
		row := windows.MibIfRow2{InterfaceIndex: x.IfIndex}
		if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
			continue
		}
		if looksLikeVPN(x.IfType, row.InterfaceAndOperStatusFlags&1 != 0, about) {
			vpn[x.IfIndex] = true
			a.VPN = append(a.VPN, about)
		}
	}
	fmt.Fprintln(&mark, proxies.setting())
	if len(vpn) > 0 {
		a.Routes = routes(vpn)
		fmt.Fprintln(&mark, a.Routes)
	}
	slices.Sort(a.VPN)
	a.Mark = mark.String()
	return a, nil
}

// routes are the ranges sent by the adapters given.
func routes(by map[uint32]bool) (out []netip.Prefix) {
	var t *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET, &t); err != nil {
		return nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(t))
	for _, r := range t.Rows() {
		if !by[r.InterfaceIndex] {
			continue
		}
		to := (*windows.RawSockaddrInet4)(unsafe.Pointer(&r.DestinationPrefix.Prefix))
		p := netip.PrefixFrom(netip.AddrFrom4(to.Addr), int(r.DestinationPrefix.PrefixLength))
		if a := p.Addr(); a.IsMulticast() || a.IsLinkLocalUnicast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// --- the proxy setting -----------------------------------------------------------------------------

var (
	winhttp            = windows.NewLazySystemDLL("winhttp.dll")
	winhttpOpen        = winhttp.NewProc("WinHttpOpen")
	winhttpSetting     = winhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	winhttpFor         = winhttp.NewProc("WinHttpGetProxyForUrl")
	winhttpSetTimeouts = winhttp.NewProc("WinHttpSetTimeouts")
	globalFree         = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

// text takes over a string Windows allocated.
func text(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	globalFree.Call(uintptr(unsafe.Pointer(p)))
	return s
}

// setting is what the person, or their company, has in Windows' settings.
type setting struct {
	Detect                bool
	Script, Proxy, Except string
}

type windowsProxies struct {
	mu      sync.Mutex
	session uintptr
	found   map[string]foundProxy
	read    setting
	readAt  time.Time
}

type foundProxy struct {
	proxy *url.URL
	at    time.Time
}

var proxies = &windowsProxies{}

func (w *windowsProxies) forget() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.found, w.readAt = nil, time.Time{}
}

func (w *windowsProxies) setting() setting {
	w.mu.Lock()
	defer w.mu.Unlock()
	if time.Since(w.readAt) < time.Second {
		return w.read
	}
	var c struct {
		detect                int32
		script, proxy, except *uint16
	}
	if ok, _, _ := winhttpSetting.Call(uintptr(unsafe.Pointer(&c))); ok != 0 {
		w.read = setting{c.detect != 0, text(c.script), text(c.proxy), text(c.except)}
	} else {
		w.read = setting{}
	}
	w.readAt = time.Now()
	return w.read
}

// How long an answer of the script holds; and that there is none, which takes seconds to find out.
const (
	scriptHolds   = time.Minute
	noScriptHolds = 10 * time.Minute
)

// find is Windows' proxy for an address. What the environment names goes first, as for Go's and most
// command line programs.
func (w *windowsProxies) find(u *url.URL) (*url.URL, error) {
	if nearby(u.Hostname()) || u.Hostname() == channel.HostIP {
		return nil, nil
	}
	if p, err := http.ProxyFromEnvironment(&http.Request{URL: u}); err != nil || p != nil {
		return p, err
	}
	s := w.setting()
	if s.Detect || s.Script != "" {
		if p, known := w.script(s, u); known {
			return p, nil
		}
	}
	if s.Proxy == "" || excepted(s.Except, u.Hostname()) {
		return nil, nil
	}
	return readProxy(s.Proxy, u.Scheme), nil
}

// script asks the company's script (a PAC file); known is false where there is none to be had.
func (w *windowsProxies) script(s setting, u *url.URL) (p *url.URL, known bool) {
	key := u.Scheme + "://" + u.Host
	const none = "none"
	w.mu.Lock()
	if f, ok := w.found[key]; ok && time.Since(f.at) < scriptHolds {
		w.mu.Unlock()
		return f.proxy, true
	}
	if f, ok := w.found[none]; ok && time.Since(f.at) < noScriptHolds {
		w.mu.Unlock()
		return nil, false
	}
	if w.session == 0 {
		agent, _ := windows.UTF16PtrFromString("Rihtim")
		w.session, _, _ = winhttpOpen.Call(uintptr(unsafe.Pointer(agent)), 1, 0, 0, 0) // 1: no proxy for itself
		winhttpSetTimeouts.Call(w.session, 5000, 5000, 5000, 5000)
	}
	session := w.session
	w.mu.Unlock()

	const detect, address, dhcp, dns = 1, 2, 1, 2
	at, _ := windows.UTF16PtrFromString(u.String())
	ask := func(o struct {
		flags, how uint32
		script     *uint16
		reserved   uintptr
		zero       uint32
		login      int32
	}) (string, uint32, error) {
		var i struct {
			access        uint32
			proxy, except *uint16
		}
		ok, _, err := winhttpFor.Call(session, uintptr(unsafe.Pointer(at)), uintptr(unsafe.Pointer(&o)), uintptr(unsafe.Pointer(&i)))
		if ok == 0 {
			return "", 0, err
		}
		list := text(i.proxy)
		text(i.except)
		return list, i.access, nil
	}
	type options = struct {
		flags, how uint32
		script     *uint16
		reserved   uintptr
		zero       uint32
		login      int32
	}
	var tries []options
	if s.Detect {
		tries = append(tries, options{flags: detect, how: dhcp | dns, login: 1})
	}
	if s.Script != "" {
		if x, err := windows.UTF16PtrFromString(s.Script); err == nil {
			tries = append(tries, options{flags: address, script: x, login: 1})
		}
	}
	for _, o := range tries {
		list, access, err := ask(o)
		if err != nil {
			if o.flags == address {
				slog.Warn("the proxy script could not be used", "part", "engine-network", "script", s.Script, "err", err)
			}
			continue
		}
		if access == 3 { // named
			p = readProxy(list, u.Scheme)
		}
		w.mu.Lock()
		if w.found == nil || len(w.found) > 2000 {
			w.found = map[string]foundProxy{}
		}
		w.found[key] = foundProxy{p, time.Now()}
		w.mu.Unlock()
		return p, true
	}
	w.mu.Lock()
	if w.found == nil {
		w.found = map[string]foundProxy{}
	}
	w.found[none] = foundProxy{nil, time.Now()}
	w.mu.Unlock()
	return nil, false
}

func systemProxy(r *http.Request) (*url.URL, error) { return proxies.find(r.URL) }

// --- certificates ----------------------------------------------------------------------------------

func store(name string) (out []*x509.Certificate, err error) {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	s, err := windows.CertOpenSystemStore(0, n)
	if err != nil {
		return nil, err
	}
	defer windows.CertCloseStore(s, 0)
	var c *windows.CertContext
	for {
		if c, err = windows.CertEnumCertificatesInStore(s, c); err != nil {
			if errors.Is(err, syscall.Errno(windows.CRYPT_E_NOT_FOUND)) || errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				err = nil
			}
			return out, err
		}
		if x, err := x509.ParseCertificate(bytes.Clone(unsafe.Slice(c.EncodedCert, c.Length))); err == nil {
			out = append(out, x)
		}
	}
}

// windowsRoots are the certificates this computer trusts and Microsoft's own list of the world's does
// not have: a company's, a security program's. Those between them and a server's come too, for servers
// that do not show the whole chain, which Windows forgives and Go does not.
func windowsRoots() ([]byte, error) {
	all, err := store("ROOT")
	if err != nil {
		return nil, err
	}
	world, _ := store("AuthRoot")
	between, _ := store("CA")
	now := time.Now()
	roots := slices.DeleteFunc(all, func(c *x509.Certificate) bool {
		return now.After(c.NotAfter) || slices.ContainsFunc(world, c.Equal)
	})
	var out bytes.Buffer
	for _, c := range append(roots, signedBy(roots, between)...) {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	return out.Bytes(), nil
}

// --- the setup -------------------------------------------------------------------------------------

func (computer) Roots() ([]byte, error) { return windowsRoots() }

// ByWindows runs a command in the distribution whose web requests this program sends.
func (computer) ByWindows(ctx context.Context, args ...string) error {
	cmd := run.Command(ctx, "wsl.exe", append([]string{"-d", Distro, "-u", "root", "-e", "/" + agentPath, "by-windows"}, args...)...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	from, to, err := os.Pipe()
	if err != nil {
		return err
	}
	defer from.Close()
	said := &lastWords{}
	cmd.Stdout, cmd.Stderr = to, said
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Start()
	to.Close()
	if err != nil {
		return err
	}
	sess, err := channel.Client(channel.Pair{Reader: from, WriteCloser: in})
	if err == nil {
		defer sess.Close()
		web := outside.Web{Dial: func(ctx context.Context, address string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", address)
		}, Proxy: proxies.find}
		go sess.Serve(func(k channel.Kind, _ int, c net.Conn) {
			if k != channel.Web {
				c.Close()
				return
			}
			web.Serve(c)
		})
	}
	if err := cmd.Wait(); err != nil && !wentWell(said.String()) {
		return run.Error("wsl", args, err, said.String())
	}
	return nil
}
