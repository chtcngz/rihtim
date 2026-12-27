//go:build !windows

package ownengine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
)

// phonebook knows Docker Hub, at an address of these tests, and nothing else.
type phonebook struct{ outside.Resolver }

func (phonebook) LookupIPAddr(_ context.Context, h string) ([]net.IPAddr, error) {
	if h == checkHost {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}}, nil // reached by nobody (RFC 5737)
	}
	return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
}

// The way follows the network, whichever VPN or proxy it is that came or went.
func TestTheWayFollowsTheNetwork(t *testing.T) {
	d := newDistro(t, good)
	var now atomic.Value
	now.Store(Around{Mark: "home"})
	var proxy atomic.Pointer[url.URL]
	h := helperIn(t, d, Net{Resolver: phonebook{}, Every: 5 * time.Millisecond,
		Around: func() (Around, error) { return now.Load().(Around), nil },
		Proxy:  func(*url.URL) (*url.URL, error) { return proxy.Load(), nil },
		Dial:   func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("offline") }})
	way := func(by bool, why string) func() bool {
		return func() bool {
			s := h.way.now()
			return s.ByWindows == by && s.Why == why && d.srv.Network().ByWindows == by && h.Status().State == agent.Running
		}
	}
	eventually(t, "its own way at first", way(false, ""))
	now.Store(Around{Mark: "vpn", VPN: []string{"Some VPN Adapter"}})
	eventually(t, "a VPN came", way(true, forVPN))
	now.Store(Around{Mark: "home"})
	eventually(t, "it went", way(false, ""))
	proxy.Store(&url.URL{Scheme: "http", Host: "proxy:8080", User: url.UserPassword("ali", "gizli")})
	now.Store(Around{Mark: "proxy"})
	eventually(t, "a proxy was set", way(true, forProxy))
	eventually(t, "it is kept, without the password", func() bool {
		b, _ := os.ReadFile(filepath.Join(d.dir, "network.json"))
		return strings.Contains(string(b), "proxy:8080") && !strings.Contains(string(b), "gizli")
	})
	if err := h.way.choose(WayDirect); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the choice goes first", way(false, ""))
	if again := newWay(Net{}, d.dir); again.now().Way != WayDirect {
		t.Error("the choice is not kept")
	}
	if h.way.choose("teleport") == nil {
		t.Error("taken")
	}
}

// Nothing tells of a VPN, and the engine alone gets nowhere: Windows does.
func TestTheWayIsFoundByTrying(t *testing.T) {
	d := newDistro(t, good)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "world") }))
	defer web.Close()
	h := helperIn(t, d, Net{Resolver: phonebook{}, Dial: func(ctx context.Context, _, a string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", web.Listener.Addr().String())
	}})
	eventually(t, "by windows", func() bool { return h.way.now().Why == forBlocked && d.srv.Network().ByWindows })
	// A container's connection, by address.
	c, far := net.Pipe()
	go h.fromContainer(channel.TCP, 0, far)
	if err := channel.Frame(c, []byte("192.0.2.1:80")); err != nil {
		t.Fatal(err)
	}
	if why, err := channel.Framed(c); err != nil || len(why) != 0 {
		t.Fatalf("%v %s", err, why)
	}
	go fmt.Fprint(c, "GET / HTTP/1.0\r\n\r\n")
	if b, _ := io.ReadAll(c); !strings.HasSuffix(string(b), "world") {
		t.Errorf("%s", b)
	}
}

// What a container sends to a name behind the proxy goes to the proxy with that name.
func TestContainersReachWhatIsBehindTheProxy(t *testing.T) {
	asked := make(chan string, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.Method + " " + r.Host
		if r.Method != http.MethodConnect {
			io.WriteString(w, "page")
			return
		}
		c, _, _ := http.NewResponseController(w).Hijack()
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\nsecret")
		c.Close()
	}))
	defer proxy.Close()
	by, _ := url.Parse(proxy.URL)
	w := newWay(Net{Resolver: phonebook{}, Proxy: func(*url.URL) (*url.URL, error) { return by, nil }}, "")
	h := &Helper{way: w}
	q := []byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 5, 'w', 'o', 'r', 'l', 'd', 2, 'i', 'o', 0, 0, 1, 0, 1}
	c, far := net.Pipe()
	go h.fromContainer(channel.Name, 0, far)
	_ = channel.Frame(c, q)
	a, err := channel.Framed(c)
	if err != nil || len(a) < 4 {
		t.Fatal(err)
	}
	ip := netip.AddrFrom4([4]byte(a[len(a)-4:]))
	for port, want := range map[string]string{"443": "CONNECT world.io:443", "80": "GET world.io"} {
		c, far := net.Pipe()
		go h.fromContainer(channel.TCP, 0, far)
		_ = channel.Frame(c, []byte(net.JoinHostPort(ip.String(), port)))
		if why, err := channel.Framed(c); err != nil || len(why) != 0 {
			t.Fatalf("%v %s", err, why)
		}
		if port == "80" {
			go fmt.Fprint(c, "GET / HTTP/1.0\r\nHost: world.io\r\n\r\n")
		}
		b, _ := io.ReadAll(c)
		if got := <-asked; got != want || !strings.HasSuffix(string(b), map[string]string{"443": "secret", "80": "page"}[port]) {
			t.Errorf("%s: %s %s", port, got, b)
		}
	}
}

func TestDatagramsByWindows(t *testing.T) {
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		b := make([]byte, 100)
		for {
			n, from, err := l.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = l.WriteTo(append([]byte("re "), b[:n]...), from)
		}
	}()
	h := &Helper{way: newWay(Net{}, "")}
	c, far := net.Pipe()
	defer c.Close()
	go h.fromContainer(channel.UDP, 0, far)
	_, port, _ := net.SplitHostPort(l.LocalAddr().String())
	_ = channel.Frame(c, []byte(net.JoinHostPort(channel.HostIP, port))) // Windows itself
	if why, err := channel.Framed(c); err != nil || len(why) != 0 {
		t.Fatalf("%v %s", err, why)
	}
	for _, m := range []string{"one", "two"} {
		_ = channel.Frame(c, []byte(m))
		if b, err := channel.Framed(c); err != nil || string(b) != "re "+m {
			t.Errorf("%v %s", err, b)
		}
	}
}

func TestVerdict(t *testing.T) {
	ok, bad := outside.Seen{OK: true}, func(s string) outside.Seen { return outside.Seen{Error: s} }
	for want, k := range map[string]NetworkCheck{
		"":                 {Web: ok, Engine: agent.Checked{Web: ok}},
		NetworkOffline:     {Web: bad("i/o timeout"), Engine: agent.Checked{Web: bad("Bad Gateway")}},
		NetworkLogin:       {Web: bad("Proxy Authentication Required"), Engine: agent.Checked{Web: bad("the network's proxy wants a user name and password (NTLM)")}},
		NetworkCertificate: {Web: ok, Engine: agent.Checked{Web: bad("tls: failed to verify certificate: x509: certificate signed by unknown authority")}},
		NetworkNames:       {Web: ok, Engine: agent.Checked{Web: bad("lookup x: no such host")}},
		NetworkEngine:      {Web: ok, Engine: agent.Checked{Names: ok, Web: bad("i/o timeout")}},
	} {
		if got := verdict(&k); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestOverlaps(t *testing.T) {
	p := func(s ...string) (out []netip.Prefix) {
		for _, x := range s {
			out = append(out, netip.MustParsePrefix(x))
		}
		return
	}
	got := overlaps(p("172.17.0.0/16", "172.18.0.0/16", "fd00::/64"), p("0.0.0.0/0", "128.0.0.0/1", "10.0.0.0/8", "172.18.4.0/24"))
	if !slices.Equal(got, []string{"172.18.0.0/16 = 172.18.4.0/24"}) {
		t.Error(got)
	}
}

func TestTheWindowAsksForTheNetwork(t *testing.T) {
	d := newDistro(t, good)
	// A network that answers nothing: the choice does not wait for the try to end.
	h := helperIn(t, d, Net{Resolver: phonebook{}, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	eventually(t, "it runs", h.is(agent.Running))
	control := httptest.NewServer(h.Control(func() {}))
	defer control.Close()
	if code, b := call(t, "POST", control.URL+"/network/way?way=windows", ""); code != 200 {
		t.Fatal(code, b)
	}
	if code, _ := call(t, "POST", control.URL+"/network/way?way=x", ""); code != 400 {
		t.Error(code)
	}
	eventually(t, "it is by Windows", func() bool {
		_, b := call(t, "GET", control.URL+"/network", "")
		var s NetworkState
		return json.Unmarshal([]byte(b), &s) == nil && s.Way == WayWindows && s.ByWindows
	})
	if err := os.WriteFile(filepath.Join(d.dir, "dockerd.log"), []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.srv.Logs = []string{filepath.Join(d.dir, "dockerd.log"), filepath.Join(d.dir, "none")}
	if _, b := call(t, "GET", control.URL+"/logs", ""); strings.TrimSpace(b) != `{"dockerd.log":"one\ntwo\n"}` {
		t.Error(b)
	}
}

func TestSignedBy(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	make := func(name string, by *x509.Certificate, n int64) *x509.Certificate {
		c := &x509.Certificate{SerialNumber: big.NewInt(n), Subject: pkix.Name{CommonName: name}, NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
		if by == nil {
			by = c
		}
		der, err := x509.CreateCertificate(rand.Reader, c, by, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		c, _ = x509.ParseCertificate(der)
		return c
	}
	root := make("company", nil, 1)
	mid, other := make("company's web", root, 2), make("the world's", make("world", nil, 3), 4)
	if got := signedBy([]*x509.Certificate{root}, []*x509.Certificate{mid, other, root}); len(got) != 1 || !got[0].Equal(mid) {
		t.Error(got)
	}
}

func TestReport(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	to := filepath.Join(t.TempDir(), "engine")
	if err := Report(t.Context(), to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(to); err == nil {
		t.Error("a computer without the engine has nothing to tell of it")
	}
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"setup.json", "network.json"} {
		if err := os.WriteFile(filepath.Join(Dir(), f), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Report(t.Context(), to); err != nil {
		t.Fatal(err)
	}
	got := []string{}
	list, _ := os.ReadDir(to)
	for _, f := range list {
		got = append(got, f.Name())
	}
	if strings.Join(got, " ") != "engine-logs.txt network.json setup.json" { // no helper runs: that is told
		t.Error(got)
	}
}

// The window's questions, over the address the helper has on Windows, and a check of a network whose
// proxy wants a user name.
func TestCheckFromTheWindow(t *testing.T) {
	d := newDistro(t, good)
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusProxyAuthRequired) }))
	defer gate.Close()
	by, _ := url.Parse(gate.URL)
	h := helperIn(t, d, Net{Resolver: phonebook{}, Every: 5 * time.Millisecond,
		Proxy: func(*url.URL) (*url.URL, error) { return by, nil },
		Around: func() (Around, error) {
			return Around{Mark: "vpn", VPN: []string{"x"}, Routes: []netip.Prefix{netip.MustParsePrefix("172.17.4.0/24")}}, nil
		}})
	l, err := net.Listen("unix", filepath.Join(d.dir, "control"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go http.Serve(l, h.Control(func() {}))
	was := dialPipe
	dialPipe = func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", l.Addr().String())
	}
	t.Cleanup(func() { dialPipe = was })
	eventually(t, "it runs by Windows", func() bool {
		s, err := Network(t.Context())
		return err == nil && s.ByWindows && Now(t.Context()).State == agent.Running
	})
	k, err := CheckNetwork(t.Context(), " https://docker.invalid/library/x ")
	if err != nil || k.Host != "docker.invalid" || !strings.Contains(k.Names.Error, "no such host") {
		t.Errorf("%+v %v", k, err)
	}
	if k.Web.OK || k.Code != NetworkLogin {
		t.Errorf("%+v", k)
	}
	if !slices.Equal(k.Overlaps, []string{"172.17.0.0/16 = 172.17.4.0/24"}) {
		t.Error(k.Overlaps)
	}
	if err := errors.Join(SetWay(t.Context(), WayDirect), Stop(t.Context())); err != nil {
		t.Error(err)
	}
	if st := Now(t.Context()); st.State != agent.Stopped {
		t.Errorf("%+v", st)
	}
}
