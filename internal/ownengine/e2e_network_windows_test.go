package ownengine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// inspector is a company's proxy that opens what goes through it: every site has a certificate of the
// company's own.
type inspector struct {
	ca  *x509.Certificate
	key *ecdsa.PrivateKey
	mu  sync.Mutex
	saw []string
}

func newInspector(t *testing.T) *inspector {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Rihtim Test Company"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ = x509.ParseCertificate(der)
	return &inspector{ca: c, key: key}
}

func (p *inspector) sees(what string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Contains(p.saw, what)
}

func (p *inspector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.saw = append(p.saw, r.Method+" "+r.Host)
	p.mu.Unlock()
	host := r.Host
	on := &httputil.ReverseProxy{ErrorLog: log.New(io.Discard, "", 0), Transport: &http.Transport{}, Rewrite: func(o *httputil.ProxyRequest) {
		o.Out.URL.Host, o.Out.Host = host, o.In.Host
		if o.Out.URL.Scheme == "" {
			o.Out.URL.Scheme = "https"
		}
	}}
	if r.Method != http.MethodConnect {
		on.ServeHTTP(w, r)
		return
	}
	c, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
	name, _, _ := net.SplitHostPort(host)
	site := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, site, p.ca, &p.key.PublicKey, p.key)
	if err != nil {
		c.Close()
		return
	}
	l := channel.NewListener()
	go l.Put(tls.Server(c, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der, p.ca.Raw}, PrivateKey: p.key}}}))
	_ = (&http.Server{Handler: on, ErrorLog: log.New(io.Discard, "", 0), ConnState: func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			l.Close()
		}
	}}).Serve(l)
}

func power(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-Command", script).CombinedOutput()
	if err != nil {
		t.Errorf("%s: %v %s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// internet changes Windows' proxy setting, as its Settings do; nil takes a value away.
func internet(t *testing.T, values map[string]any) {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	for name, v := range values {
		switch v := v.(type) {
		case nil:
			_ = k.DeleteValue(name)
		case string:
			err = k.SetStringValue(name, v)
		case int:
			err = k.SetDWordValue(name, uint32(v))
		}
		if err != nil {
			t.Error(name, err)
		}
	}
}

// networks tries the engine in networks as companies have them: one that lets out nothing but Windows'
// own programs, one with a proxy that opens what goes through it, one with a VPN.
func networks(t *testing.T, ok func(want, stdin string, args ...string) string, alpine string) {
	ctx := t.Context()
	state := func() NetworkState { s, _ := Network(ctx); return s }
	until := func(what string, is func(NetworkState) bool) {
		t.Helper()
		at := time.Now()
		for time.Since(at) < 45*time.Second {
			if is(state()) {
				t.Logf("%s after %s", what, time.Since(at).Round(100*time.Millisecond))
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
		t.Errorf("not: %s: %+v", what, state())
	}
	const file = "https://download.docker.com/linux/static/stable/x86_64/docker-29.10.2.tgz"
	load := func(how string) {
		t.Helper()
		at := time.Now()
		ok("", "", "run", "--rm", alpine, "wget", "-T", "20", "-qO", "/dev/null", file)
		t.Logf("a container downloads 79 MB %s: %s", how, time.Since(at).Round(100*time.Millisecond))
	}
	pull := func(image string) {
		t.Helper()
		at := time.Now()
		ok("", "", "pull", "-q", "mirror.gcr.io/library/"+image)
		t.Logf("%s pulled in %s", image, time.Since(at).Round(100*time.Millisecond))
	}
	defer func() {
		if t.Failed() {
			dir := t.TempDir()
			_ = Report(context.Background(), dir)
			for _, f := range []string{"network.json", "rihtim-agent.log", "dockerd.log"} {
				b, _ := os.ReadFile(filepath.Join(dir, f))
				t.Logf("%s\n%s", f, b[max(0, len(b)-6000):])
			}
		}
	}()

	t.Log(power(t, "Get-NetAdapter -IncludeHidden | Where-Object Status -eq Up | Format-Table Name,InterfaceDescription,HardwareInterface,InterfaceType -AutoSize | Out-String -Width 200"))
	a, err := around()
	t.Logf("%+v %v", a, err)
	if len(a.VPN) != 0 {
		t.Error("taken for a VPN: ", a.VPN)
	}
	until("its own way", func(s NetworkState) bool { return s.Way == WayAuto && !s.ByWindows })
	load("by its own way")
	if err := SetWay(ctx, WayWindows); err != nil {
		t.Error(err)
	}
	until("by Windows, as chosen", func(s NetworkState) bool { return s.ByWindows })
	load("by way of Windows")
	pull("python:3.13-slim")
	ok("Address", "", "run", "--rm", alpine, "nslookup", "download.docker.com")
	at := time.Now()
	_, _ = cli(t, "", "run", "--rm", alpine, "nslookup", "no-such-service")
	t.Logf("a name that is nobody's: %s", time.Since(at).Round(100*time.Millisecond))
	if err := SetWay(ctx, WayAuto); err != nil {
		t.Error(err)
	}
	until("its own way again", func(s NetworkState) bool { return !s.ByWindows })

	// Nothing of a virtual machine gets out, and nothing tells of it.
	const wsl = "'{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}'"
	power(t, "New-NetFirewallHyperVRule -Name rihtim-test -DisplayName rihtim-test -Direction Outbound -Action Block -VMCreatorId "+wsl+" | Out-Null")
	shut := true
	opened := func() {
		if shut {
			shut = false
			power(t, "Remove-NetFirewallHyperVRule -Name rihtim-test")
		}
	}
	defer opened()
	if out, err := runWSL(ctx, nil, "-d", Distro, "-u", "root", "-e", "sh", "-c", "env -u http_proxy wget -T 5 -qO- http://dl-cdn.alpinelinux.org/ | head -c 20"); strings.Contains(out, "<") {
		t.Error("the way out is not shut: ", out, err)
	}
	pull("busybox:1.36.1")
	until("by Windows, found by trying", func(s NetworkState) bool { return s.ByWindows && s.Why == forBlocked })
	load("by way of Windows, the other one shut")
	k, err := CheckNetwork(ctx, "")
	t.Logf("%+v %v", k, err)
	if err != nil || k.Code != "" || k.Engine.Direct.OK {
		t.Error("the check does not see it")
	}

	// The network's proxy, with certificates only this computer's Windows trusts.
	p := newInspector(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	script := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		fmt.Fprintf(w, "function FindProxyForURL(url, host) { return host == 'direct.example' ? 'DIRECT' : 'PROXY %s'; }", l.Addr())
	}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/proxy.pac" {
			script(w, r)
			return
		}
		p.ServeHTTP(w, r)
	}))
	ca := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.ca.Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	power(t, "certutil -addstore Root '"+ca+"'")
	defer power(t, "certutil -delstore Root 'Rihtim Test Company'")
	internet(t, map[string]any{"ProxyServer": l.Addr().String(), "ProxyOverride": "<local>", "ProxyEnable": 1})
	defer internet(t, map[string]any{"ProxyServer": nil, "ProxyOverride": nil, "ProxyEnable": 0, "AutoConfigURL": nil})
	until("the proxy is seen, and the certificate", func(s NetworkState) bool {
		return s.Why == forProxy && s.NewRoots && slices.Contains(s.Roots, "CN=Rihtim Test Company")
	})
	k, _ = CheckNetwork(ctx, "")
	t.Logf("%+v", k)
	if k.Code != "" || !strings.Contains(k.Engine.Web.Issuer, "Rihtim Test Company") {
		t.Error("the check does not see the proxy")
	}
	if err := Stop(ctx); err != nil {
		t.Error(err)
	}
	if err := Start(ctx, "t2"); err != nil {
		t.Error(err)
	}
	until("the engine knows the certificate", func(s NetworkState) bool { return s.Why == forProxy && s.ByWindows && !s.NewRoots })
	pull("busybox:1.37.0")
	if !p.sees("CONNECT mirror.gcr.io:443") {
		t.Error("the proxy was not asked: ", p.saw)
	}
	ok("", "", "run", "--rm", alpine, "wget", "-T", "20", "-qO", "/dev/null", "http://dl-cdn.alpinelinux.org/")
	if !p.sees("GET dl-cdn.alpinelinux.org") {
		t.Error("the container's request did not go through the proxy: ", p.saw)
	}
	out, _ := cli(t, "", "run", "--rm", alpine, "wget", "-T", "20", "-qO", "/dev/null", "https://dl-cdn.alpinelinux.org/")
	t.Logf("a container without the company's certificate: %s", out)

	// The same proxy, named by a script.
	internet(t, map[string]any{"ProxyEnable": 0, "ProxyServer": nil, "AutoConfigURL": "http://" + l.Addr().String() + "/proxy.pac"})
	until("the setting is read", func(NetworkState) bool { proxies.forget(); return proxies.setting().Script != "" })
	for host, want := range map[string]string{"direct.example": "", "a.example": l.Addr().String()} {
		got := ""
		if u, err := proxies.find(&url.URL{Scheme: "https", Host: host, Path: "/"}); err != nil {
			t.Error(err)
		} else if u != nil {
			got = u.Host
		}
		if got != want {
			t.Errorf("the script gives %q for %s", got, host)
		}
	}
	pull("busybox:1.35.0")
	internet(t, map[string]any{"AutoConfigURL": nil})
	opened()
	until("its own way, the network being open again", func(s NetworkState) bool { return !s.ByWindows })

	// A VPN, as far as Windows can tell: an adapter of one, whose other end is nowhere.
	guard := filepath.Join(os.Getenv("ProgramFiles"), "WireGuard", "wireguard.exe")
	if _, err := os.Stat(guard); err != nil {
		t.Log("no WireGuard here: a VPN's adapter was not tried")
		return
	}
	conf := filepath.Join(t.TempDir(), "rihtimvpn.conf")
	text := "[Interface]\nPrivateKey = aFgJr2vPzCw0Rr3m2gq8Zr6l4n9hQb1m5cVtT0y7S0k=\nAddress = 10.77.0.2/24\n[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 192.0.2.9:51820\nAllowedIPs = 10.77.0.0/24, 172.17.4.0/24\n"
	if err := os.WriteFile(conf, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(guard, "/installtunnelservice", conf).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	until("the VPN is seen", func(s NetworkState) bool { return s.Why == forVPN && s.ByWindows && len(s.VPN) == 1 })
	t.Logf("%+v", state())
	load("with a VPN")
	if k, err = CheckNetwork(ctx, ""); err != nil || k.Code != "" || !slices.Contains(k.Overlaps, "172.17.0.0/16 = 172.17.4.0/24") {
		t.Errorf("%+v %v", k, err)
	}
	if out, err := exec.Command(guard, "/uninstalltunnelservice", "rihtimvpn").CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
	until("the VPN is gone", func(s NetworkState) bool { return !s.ByWindows })
}
