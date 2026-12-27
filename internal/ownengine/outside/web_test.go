package outside

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func dial(ctx context.Context, a string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", a)
}

// company is a network's proxy: login is what it wants ("" for nothing), and at counts what it let through.
func company(t *testing.T, login string) (*url.URL, *atomic.Int32) {
	n := &atomic.Int32{}
	inner := &Web{Dial: dial}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if login != "" && r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(login)) {
			w.Header().Add("Proxy-Authenticate", "Negotiate")
			w.Header().Add("Proxy-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		n.Add(1)
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	return u, n
}

// front is Rıhtım's own proxy, as dockerd has it.
func front(t *testing.T, w *Web) *url.URL {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go w.Serve(c)
		}
	}()
	return &url.URL{Scheme: "http", Host: l.Addr().String()}
}

func client(by *url.URL, roots *x509.CertPool) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = func(*http.Request) (*url.URL, error) { return by, nil }
	t.TLSClientConfig.RootCAs = roots
	t.DisableKeepAlives = true
	return &http.Client{Transport: t, Timeout: 10 * time.Second}
}

func TestWebPassesOnToTheNetworksProxy(t *testing.T) {
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.Path, b)
	})
	plain, safe := httptest.NewServer(page), httptest.NewTLSServer(page)
	defer plain.Close()
	defer safe.Close()
	roots := x509.NewCertPool()
	roots.AddCert(safe.Certificate())
	for name, login := range map[string]string{"none": "-", "open": "", "with a password": "ali:gizli"} {
		t.Run(name, func(t *testing.T) {
			w := &Web{Dial: dial}
			n := &atomic.Int32{}
			if login != "-" {
				var by *url.URL
				if by, n = company(t, login); login != "" {
					by.User = url.UserPassword("ali", "gizli")
				}
				w.Proxy = func(*url.URL) (*url.URL, error) { return by, nil }
			}
			c := client(front(t, w), roots)
			for _, s := range []string{plain.URL, safe.URL} {
				r, err := c.Post(s+"/a", "text/plain", strings.NewReader("hello"))
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(r.Body)
				r.Body.Close()
				if string(b) != "POST /a hello" {
					t.Errorf("%s: %s %s", s, r.Status, b)
				}
			}
			if want := map[bool]int32{true: 0, false: 2}[login == "-"]; n.Load() != want {
				t.Errorf("the proxy let %d through, want %d", n.Load(), want)
			}
		})
	}
}

// What docker shows of a failure is the status line: it has to say what is wrong, not "Bad Gateway".
func TestWebSaysWhy(t *testing.T) {
	by, _ := company(t, "ali:gizli")
	c := client(front(t, &Web{Dial: dial, Proxy: func(*url.URL) (*url.URL, error) { return by, nil }}), nil)
	_, err := c.Get("https://example.invalid/")
	if err == nil || !strings.Contains(err.Error(), "wants a user name and password (Negotiate, Basic)") {
		t.Error(err)
	}
	c = client(front(t, &Web{Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("no way\r\nEvil: 1") }}), nil)
	if _, err = c.Get("https://example.invalid/"); err == nil || !strings.Contains(err.Error(), "no way  Evil: 1") {
		t.Error(err)
	}
}

func TestLookTellsWhoSigned(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer s.Close()
	host := strings.TrimPrefix(s.URL, "https://")
	seen := Look(t.Context(), host, nil, x509.NewCertPool())
	if seen.OK || !strings.Contains(seen.Error, "x509") || seen.Issuer != "O=Acme Co" {
		t.Errorf("%+v", seen)
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	if seen = Look(t.Context(), host, nil, roots); !seen.OK || seen.Issuer != "O=Acme Co" {
		t.Errorf("%+v", seen)
	}
}

func TestThroughSocks(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	asked := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		in := bufio.NewReader(c)
		b := make([]byte, 3)
		_, _ = io.ReadFull(in, b)
		_, _ = c.Write([]byte{5, 0})
		b = make([]byte, 5)
		_, _ = io.ReadFull(in, b)
		name := make([]byte, int(b[4])+2)
		_, _ = io.ReadFull(in, name)
		asked <- string(name[:b[4]])
		_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		_, _ = io.WriteString(c, "hi")
	}()
	w := Web{Dial: dial, Proxy: func(*url.URL) (*url.URL, error) {
		return &url.URL{Scheme: "socks5", Host: l.Addr().String()}, nil
	}}
	c, err := w.Open(t.Context(), "https", "git.company.example:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := make([]byte, 2)
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "hi" || <-asked != "git.company.example" {
		t.Errorf("%v %s", err, b)
	}
}
