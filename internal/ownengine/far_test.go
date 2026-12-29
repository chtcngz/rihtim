package ownengine

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	link "gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// farEnd is a company behind a WireGuard tunnel: a name server that alone knows its names, a web server
// and a registry with certificates of the company's own. It is a network stack in this program, so
// nothing of it can be reached but through the tunnel. For a VPN that takes all of the traffic it is the
// whole internet: every address answers as the company does.
type farEnd struct {
	ca  *x509.Certificate
	key *ecdsa.PrivateKey

	private, client *ecdh.PrivateKey
	port            uint16
	inside          *wire
	everything      bool // it answers for every name

	mu  sync.Mutex
	saw []string
}

const (
	farMTU  = 1280 // as small as a company's gets
	farZone = "sirket.example"
	farDNS  = "10.77.1.53"
	farHost = "10.77.1.10"
	farAll  = "203.0.113.80"
)

func newFarEnd(t *testing.T) *farEnd {
	t.Helper()
	f := &farEnd{}
	var err error
	if f.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Rihtim Test Far End"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &f.key.PublicKey, f.key)
	if err != nil {
		t.Fatal(err)
	}
	f.ca, _ = x509.ParseCertificate(der)
	for _, k := range []**ecdh.PrivateKey{&f.private, &f.client} {
		if *k, err = ecdh.X25519().GenerateKey(rand.Reader); err != nil {
			t.Fatal(err)
		}
	}
	inside, s := newWire(t)
	plain, safe := channel.NewListener(), channel.NewListener()
	quiet := log.New(io.Discard, "", 0)
	go (&http.Server{Handler: f, ErrorLog: quiet}).Serve(plain)
	go (&http.Server{Handler: f, ErrorLog: quiet}).Serve(tls.NewListener(safe, &tls.Config{GetCertificate: f.certificate}))
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s, 0, 256, func(r *tcp.ForwarderRequest) {
		to := map[uint16]*channel.Listener{80: plain, 443: safe}[r.ID().LocalPort]
		if to == nil {
			r.Complete(true)
			return
		}
		var q waiter.Queue
		ep, bad := r.CreateEndpoint(&q)
		r.Complete(false)
		if bad == nil {
			go to.Put(gonet.NewTCPConn(&q, ep))
		}
	}).HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, func(r *udp.ForwarderRequest) bool {
		if r.ID().LocalPort != 53 {
			return false
		}
		var q waiter.Queue
		ep, bad := r.CreateEndpoint(&q)
		if bad != nil {
			return false
		}
		go f.names(gonet.NewUDPConn(&q, ep))
		return true
	}).HandlePacket)
	f.open(t, inside)
	return f
}

func (f *farEnd) open(t *testing.T, inside *wire) {
	t.Helper()
	c, err := net.ListenPacket("udp4", ":0") // a free port
	if err != nil {
		t.Fatal(err)
	}
	f.port = uint16(c.LocalAddr().(*net.UDPAddr).Port)
	c.Close()
	f.inside = inside
	inside.tunnel(t, fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\n",
		hex.EncodeToString(f.private.Bytes()), f.port, hex.EncodeToString(f.client.PublicKey().Bytes())))
}

// conf is the client's file.
func (f *farEnd) conf(endpoint, dns, allowed string) string {
	b := base64.StdEncoding.EncodeToString
	if dns != "" {
		dns = "DNS = " + dns + "\n"
	}
	return fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = 10.77.0.2/32\nMTU = %d\n%s[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 5\n",
		b(f.client.Bytes()), farMTU, dns, b(f.private.PublicKey().Bytes()), net.JoinHostPort(endpoint, strconv.Itoa(int(f.port))), allowed)
}

func (f *farEnd) pem() []byte {
	return []byte("-----BEGIN CERTIFICATE-----\n" + base64.StdEncoding.EncodeToString(f.ca.Raw) + "\n-----END CERTIFICATE-----\n")
}

func (f *farEnd) certificate(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := h.ServerName
	if name == "" {
		name = "nameless"
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, f.ca, &f.key.PublicKey, f.key)
	return &tls.Certificate{Certificate: [][]byte{der, f.ca.Raw}, PrivateKey: f.key}, err
}

func (f *farEnd) sees(what string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.saw, what)
}

// farImage is what its registry has: one file.
var farImage = sync.OnceValue(func() (out struct{ layer, config, manifest []byte }) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	text := "from-the-company"
	_ = w.WriteHeader(&tar.Header{Name: "company", Mode: 0o644, Size: int64(len(text))})
	_, _ = io.WriteString(w, text)
	_ = w.Close()
	out.layer = b.Bytes()
	out.config, _ = json.Marshal(map[string]any{"architecture": "amd64", "os": "linux", "config": map[string]any{"Cmd": []string{"/none"}},
		"rootfs": map[string]any{"type": "layers", "diff_ids": []string{digest(out.layer)}}})
	out.manifest, _ = json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": digest(out.config), "size": len(out.config)},
		"layers": []any{map[string]any{"mediaType": "application/vnd.oci.image.layer.v1.tar", "digest": digest(out.layer), "size": len(out.layer)}}})
	return out
})

func digest(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

func (f *farEnd) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.saw = append(f.saw, r.Host+r.URL.Path)
	f.mu.Unlock()
	give := func(kind string, b []byte) {
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Docker-Content-Digest", digest(b))
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		_, _ = w.Write(b)
	}
	i := farImage()
	switch p := r.URL.Path; {
	case p == "/v2/":
	case strings.Contains(p, "/manifests/"):
		give("application/vnd.oci.image.manifest.v1+json", i.manifest)
	case strings.HasSuffix(p, digest(i.config)):
		give("application/octet-stream", i.config)
	case strings.HasSuffix(p, digest(i.layer)):
		give("application/octet-stream", i.layer)
	case p == "/big":
		_, _ = io.CopyN(w, zeros{}, 50<<20)
	default:
		_, _ = io.WriteString(w, "from-the-company "+r.Host)
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }

func (f *farEnd) names(c net.Conn) {
	defer c.Close()
	b := make([]byte, 4<<10)
	_ = c.SetDeadline(time.Now().Add(time.Minute))
	n, err := c.Read(b)
	var m dnsmessage.Message
	if err != nil || m.Unpack(b[:n]) != nil || len(m.Questions) != 1 {
		return
	}
	q := m.Questions[0]
	name := strings.TrimSuffix(strings.ToLower(q.Name.String()), ".")
	f.mu.Lock()
	f.saw = append(f.saw, "dns "+name)
	all := f.everything
	f.mu.Unlock()
	a := dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true, RecursionAvailable: true}, Questions: m.Questions}
	at := ""
	switch {
	case name == "git."+farZone:
		at = farHost
	case strings.HasSuffix(name, farZone) || !all:
		a.RCode = dnsmessage.RCodeNameError
	default:
		at = farAll
	}
	if at != "" && q.Type == dnsmessage.TypeA {
		a.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 5}, Body: &dnsmessage.AResource{A: netip.MustParseAddr(at).As4()}}}
	}
	if out, err := a.Pack(); err == nil {
		_, _ = c.Write(out)
	}
}

// --- the tunnel's inside, as WireGuard wants it ----------------------------------------------------

type wire struct {
	link   *link.Endpoint
	events chan tun.Event
	once   sync.Once
	done   chan struct{}
	cut    atomic.Bool

	mu   sync.Mutex
	said []string
}

func (w *wire) say(format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.said = append(w.said, time.Now().Format("15:04:05.000 ")+fmt.Sprintf(format, args...))
}

// lately is the end of what it said of the tunnel.
func (w *wire) lately(n int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.said[max(0, len(w.said)-n):], "\n")
}

// newWire is one with a network stack behind it that has every address.
func newWire(t *testing.T) (*wire, *stack.Stack) {
	t.Helper()
	w := &wire{link: link.New(1024, farMTU, ""), events: make(chan tun.Event, 1), done: make(chan struct{})}
	s := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4}})
	if bad := s.CreateNIC(1, w.link); bad != nil {
		t.Fatal(bad)
	}
	s.SetPromiscuousMode(1, true)
	s.SetSpoofing(1, true)
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return w, s
}

// staying goes on receiving after Windows told that somebody it had sent to is gone, which WireGuard
// takes for the end of its socket: a computer that turns its VPN off is no news to a company.
type staying struct{ conn.Bind }

func (l staying) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	list, at, err := l.Bind.Open(port)
	for i, receive := range list {
		list[i] = func(bufs [][]byte, sizes []int, from []conn.Endpoint) (int, error) {
			for {
				n, err := receive(bufs, sizes, from)
				if err == nil || errors.Is(err, net.ErrClosed) {
					return n, err
				}
				time.Sleep(time.Millisecond)
			}
		}
	}
	return list, at, err
}

func (w *wire) tunnel(t *testing.T, how string) {
	t.Helper()
	d := device.NewDevice(w, staying{conn.NewDefaultBind()}, &device.Logger{Verbosef: w.say, Errorf: w.say})
	t.Cleanup(d.Close)
	if err := d.IpcSet(how); err != nil {
		t.Fatal(err)
	}
	if err := d.Up(); err != nil {
		t.Fatal(err)
	}
}

func (w *wire) File() *os.File           { return nil }
func (w *wire) MTU() (int, error)        { return farMTU, nil }
func (w *wire) Name() (string, error)    { return "far", nil }
func (w *wire) Events() <-chan tun.Event { return w.events }
func (w *wire) BatchSize() int           { return 1 }

func (w *wire) Close() error { w.once.Do(func() { close(w.done); close(w.events) }); return nil }

func (w *wire) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-w.done:
			cancel()
		case <-stop:
		}
	}()
	p := w.link.ReadContext(ctx)
	if p == nil {
		return 0, os.ErrClosed
	}
	defer p.DecRef()
	v := p.ToView()
	defer v.Release()
	n, err := v.Read(bufs[0][offset:])
	sizes[0] = n
	return 1, err
}

func (w *wire) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		if b = b[offset:]; len(b) == 0 || b[0]>>4 != 4 || w.cut.Load() {
			continue
		}
		p := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(slices.Clone(b))})
		w.link.InjectInbound(header.IPv4ProtocolNumber, p)
		p.DecRef()
	}
	return len(bufs), nil
}

// away has nothing come through the tunnel anymore, as when the line to the company is gone, until back.
func (f *farEnd) away() (back func()) {
	f.inside.cut.Store(true)
	return func() { f.inside.cut.Store(false) }
}
