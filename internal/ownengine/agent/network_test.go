//go:build !windows

package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
)

func signed(t *testing.T, name string) []byte {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestRootsOfWindows(t *testing.T) {
	dir := t.TempDir()
	was := []string{usualRoots, addedRoots, everyRoot}
	t.Cleanup(func() { usualRoots, addedRoots, everyRoot = was[0], was[1], was[2] })
	usualRoots, addedRoots, everyRoot = filepath.Join(dir, "usual"), filepath.Join(dir, "added"), filepath.Join(dir, "run", "every")
	world, company := signed(t, "world"), signed(t, "company")
	if err := os.WriteFile(usualRoots, world, 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &Supervisor{}}
	s.Engine.set(Running, "")
	give := func(b ...[]byte) {
		t.Helper()
		if err := s.setRoots(bytes.NewReader(bytes.Join(b, nil))); err != nil {
			t.Fatal(err)
		}
	}
	give(world, company, company)
	if n := s.Network(); len(n.Roots) != 1 || n.Roots[0] != "CN=company" || !n.NewRoots {
		t.Errorf("%+v", n)
	}
	if b, _ := os.ReadFile(addedRoots); len(certificates(b)) != 1 {
		t.Errorf("%s", b)
	}
	if b, _ := os.ReadFile(everyRoot); len(certificates(b)) != 2 {
		t.Errorf("%s", b)
	}
	s.rootsUsed() // a new dockerd read them
	give(world, company)
	if s.Network().NewRoots {
		t.Error("nothing is new")
	}
	give(world)
	if n := s.Network(); len(n.Roots) != 0 || !n.NewRoots {
		t.Errorf("one that Windows no longer trusts stays: %+v", n)
	}
}

// Windows' side of the channel, in these tests.
func windowsSide(sess channel.Session, reach func(k channel.Kind, address string, c net.Conn) error) {
	go sess.Serve(func(k channel.Kind, _ int, c net.Conn) {
		address := ""
		if k == channel.TCP || k == channel.UDP {
			address, _ = channel.To(c)
		}
		if err := reach(k, address, c); err != nil {
			_ = channel.Reached(c, err)
			c.Close()
		}
	})
}

// dockerd's connection goes the engine's own way, and by Windows where that leads nowhere.
func TestDialAsksWindowsLast(t *testing.T) {
	s := &Server{Engine: &Supervisor{}}
	var asked []string
	windowsSide(attached(t, s), func(_ channel.Kind, a string, c net.Conn) error {
		asked = append(asked, a)
		if a != "nowhere.invalid:443" {
			return errors.New("no")
		}
		_ = channel.Reached(c, nil)
		_, _ = io.WriteString(c, "by windows")
		return c.Close()
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.dial(t.Context(), l.Addr().String())
	if err != nil || len(asked) != 0 {
		t.Fatal(err, asked)
	}
	c.Close()
	l.Close()
	if _, err := s.dial(t.Context(), l.Addr().String()); err == nil || len(asked) != 0 {
		t.Error("a port that refuses is no blocked network", err, asked)
	}
	if c, err = s.dial(t.Context(), "nowhere.invalid:443"); err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(c); string(b) != "by windows" {
		t.Errorf("%s", b)
	}
	if _, err = s.dial(t.Context(), "other.invalid:443"); err == nil {
		t.Error("nobody reaches it")
	}
}

func TestNamesAreAskedOfWindows(t *testing.T) {
	s := &Server{Engine: &Supervisor{}}
	q := []byte{0, 9, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 1, 'a', 0, 0, 1, 0, 1}
	if a := s.ask(q); len(a) != len(q) || a[3]&0xf != 2 {
		t.Errorf("without Windows and without another name server: %v", a)
	}
	windowsSide(attached(t, s), func(k channel.Kind, _ string, c net.Conn) error {
		b, _ := channel.Framed(c)
		_ = channel.Frame(c, append(b, 0xff))
		return c.Close()
	})
	u, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	defer l.Close()
	go s.serveNames(u, l)
	for _, at := range []net.Addr{u.LocalAddr(), l.Addr()} {
		c, err := net.Dial(at.Network(), at.String())
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		b := make([]byte, 100)
		if at.Network() == "tcp" {
			_ = channel.Frame(c, q)
			b, err = channel.Framed(c)
		} else {
			var n int
			_, _ = c.Write(q)
			n, err = c.Read(b)
			b = b[:n]
		}
		if err != nil || len(b) != len(q)+1 || b[1] != 9 {
			t.Errorf("%s: %v %v", at.Network(), b, err)
		}
		c.Close()
	}
}

func TestWayIsKeptWhereTheContainersCannotFollow(t *testing.T) {
	s := &Server{Engine: &Supervisor{}, route: func(bool) error { return errors.New("no iptables") }}
	if s.setWay(true) == nil || s.Network().ByWindows {
		t.Error("it says it is by Windows")
	}
	var got []bool
	s.route = func(by bool) error { got = append(got, by); return nil }
	if err := errors.Join(s.setWay(true), s.setWay(false)); err != nil || len(got) != 2 || !got[0] || got[1] {
		t.Error(err, got)
	}
}

func TestCheck(t *testing.T) {
	s := &Server{Engine: &Supervisor{}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if k := s.check(ctx, "", l.Addr().String(), true); !k.Direct.OK || k.Names != (outside.Seen{}) {
		t.Errorf("%+v", k)
	}
	if k := s.check(ctx, "", "", true); k.Direct.OK || k.Direct.Error == "" {
		t.Errorf("%+v", k)
	}
}

// dockerd's proxy: answered by Windows while the way is by it, and here otherwise.
func TestWebProxyOfTheGate(t *testing.T) {
	s := &Server{Engine: &Supervisor{}}
	windowsSide(attached(t, s), func(_ channel.Kind, _ string, c net.Conn) error {
		_, _ = io.ReadAtLeast(c, make([]byte, 100), 10)
		_, _ = io.WriteString(c, "HTTP/1.0 200 OK\r\n\r\nby windows")
		return c.Close()
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go s.serveWeb(l)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "by itself") }))
	defer page.Close()
	by, _ := url.Parse("http://" + l.Addr().String())
	c := http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return by, nil }, DisableKeepAlives: true}, Timeout: 5 * time.Second}
	for _, want := range []string{"by itself", "by windows"} {
		if err := s.setWay(want == "by windows"); err != nil {
			t.Fatal(err)
		}
		r, err := c.Get(page.URL)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if string(b) != want {
			t.Errorf("%s, want %s", b, want)
		}
	}
}

// Where the way through Windows could not be set up, dockerd has no proxy, and neither has the check.
func TestCheckGoesAsDockerdDoes(t *testing.T) {
	web := httptest.NewTLSServer(http.NotFoundHandler())
	defer web.Close()
	host := web.Listener.Addr().String()
	if k := (&Server{}).check(t.Context(), host, host, false); !k.Direct.OK || k.Web.Issuer != "O=Acme Co" {
		t.Errorf("%+v", k)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if k := (&Server{gate: true}).check(ctx, host, host, false); k.Web.Issuer != "" {
		t.Errorf("not by the gate: %+v", k)
	}
}
