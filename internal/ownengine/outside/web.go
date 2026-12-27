// Package outside is how Rıhtım's own Docker engine reaches the world. A company's VPN lets through
// what Windows' programs send and may drop what comes from a virtual machine, and its web proxy is
// known to Windows alone. So what leaves the engine can be sent by the helper, a program of Windows as
// any other. Nothing here knows which VPN or proxy it is.
//
// Both sides use it: the agent when the engine's own way out works, the helper otherwise.
package outside

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Dial opens a TCP connection to host:port.
type Dial func(ctx context.Context, address string) (net.Conn, error)

// Web is a web proxy: dockerd sends it what it pulls. Where the network has a proxy of its own, it
// passes that on to it.
type Web struct {
	Dial Dial
	// Proxy tells the network's proxy for an address; nil for none.
	Proxy func(*url.URL) (*url.URL, error)
}

// ProxyError is a proxy of the network that did not let something through.
type ProxyError struct {
	Status int
	Text   string
	// How it wants to know who asks: Basic, NTLM, Negotiate…
	Auth []string
}

func (e *ProxyError) Error() string {
	if e.Status == http.StatusProxyAuthRequired {
		return "the network's proxy wants a user name and password (" + strings.Join(e.Auth, ", ") + ")"
	}
	return "the network's proxy answered " + e.Text
}

const openTimeout = 20 * time.Second

func (w *Web) proxyFor(scheme, address string) *url.URL {
	if w.Proxy == nil {
		return nil
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil
	}
	if scheme == "https" && port == "443" || scheme == "http" && port == "80" {
		address = host // as a browser asks, and as a list of exceptions has it written
		if strings.Contains(host, ":") {
			address = "[" + host + "]"
		}
	}
	p, err := w.Proxy(&url.URL{Scheme: scheme, Host: address, Path: "/"})
	if err != nil {
		log.Print("the proxy setting could not be read: ", err)
		return nil
	}
	return p
}

// Open reaches address (host:port) for what scheme says is spoken there, through the network's proxy
// where it has one.
func (w *Web) Open(ctx context.Context, scheme, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	by := w.proxyFor(scheme, address)
	if by == nil {
		return w.Dial(ctx, address)
	}
	return through(ctx, w.Dial, by, address)
}

type dialer Dial

func (d dialer) Dial(_, address string) (net.Conn, error) { return d(context.Background(), address) }
func (d dialer) DialContext(ctx context.Context, _, address string) (net.Conn, error) {
	return d(ctx, address)
}

// at is a proxy's host:port.
func at(p *url.URL) string {
	if p.Port() != "" {
		return p.Host
	}
	port := map[string]string{"https": "443", "socks5": "1080", "socks5h": "1080"}[p.Scheme]
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(p.Hostname(), port)
}

func through(ctx context.Context, dial Dial, by *url.URL, address string) (net.Conn, error) {
	if strings.HasPrefix(by.Scheme, "socks") {
		var auth *proxy.Auth
		if by.User != nil {
			pass, _ := by.User.Password()
			auth = &proxy.Auth{User: by.User.Username(), Password: pass}
		}
		d, err := proxy.SOCKS5("tcp", at(by), auth, dialer(dial))
		if err != nil {
			return nil, err
		}
		return d.(proxy.ContextDialer).DialContext(ctx, "tcp", address)
	}
	c, err := dial(ctx, at(by))
	if err != nil {
		return nil, fmt.Errorf("the network's proxy is not reached: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })
	defer stop()
	if by.Scheme == "https" {
		t := tls.Client(c, &tls.Config{ServerName: by.Hostname()})
		if err := t.HandshakeContext(ctx); err != nil {
			c.Close()
			return nil, fmt.Errorf("the network's proxy: %w", err)
		}
		c = t
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: address}, Host: address, Header: http.Header{}}
	if by.User != nil {
		pass, _ := by.User.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(by.User.Username()+":"+pass)))
	}
	if err := req.Write(c); err != nil {
		c.Close()
		return nil, err
	}
	in := bufio.NewReader(c)
	r, err := http.ReadResponse(in, req)
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("the network's proxy did not answer: %w", err)
	}
	if r.StatusCode != http.StatusOK {
		c.Close()
		e := &ProxyError{Status: r.StatusCode, Text: r.Status}
		for _, a := range r.Header.Values("Proxy-Authenticate") {
			kind, _, _ := strings.Cut(a, " ")
			e.Auth = append(e.Auth, kind)
		}
		return nil, e
	}
	if in.Buffered() > 0 { // it spoke first
		b, _ := in.Peek(in.Buffered())
		return &begun{Conn: c, head: b}, nil
	}
	return c, nil
}

// begun is a connection some of which was read already.
type begun struct {
	net.Conn
	head []byte
}

func (b *begun) Read(p []byte) (int, error) {
	if len(b.head) > 0 {
		n := copy(p, b.head)
		b.head = b.head[n:]
		return n, nil
	}
	return b.Conn.Read(p)
}

func (b *begun) CloseWrite() error { return closeWrite(b.Conn) }

func closeWrite(c net.Conn) error {
	if w, ok := c.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return c.Close()
}

// ServeHTTP answers as a proxy. It also takes what was meant for a web server and sent here on the
// way (Host tells which).
func (w *Web) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		w.pass(rw, r)
		return
	}
	to, err := w.Open(r.Context(), "https", r.Host)
	c, buf, bad := http.NewResponseController(rw).Hijack()
	if bad != nil {
		if to != nil {
			to.Close()
		}
		return
	}
	_ = c.SetDeadline(time.Time{})
	if err != nil {
		// Docker shows the status line's words and nothing else of it.
		fmt.Fprintf(c, "HTTP/1.1 502 %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", line(err))
		c.Close()
		return
	}
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		c.Close()
		to.Close()
		return
	}
	var from net.Conn = c
	if n := buf.Reader.Buffered(); n > 0 {
		b, _ := buf.Reader.Peek(n)
		from = &begun{Conn: c, head: append([]byte(nil), b...)}
	}
	channel.Join(from, to)
}

// line is an error on one line.
func line(err error) string {
	s := strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, err.Error())
	return s[:min(len(s), 400)]
}

func (w *Web) pass(rw http.ResponseWriter, r *http.Request) {
	if r.URL.Host == "" {
		r.URL.Host, r.URL.Scheme = r.Host, "http"
	}
	if r.URL.Host == "" {
		http.Error(rw, "Rıhtım: no address", http.StatusBadRequest)
		return
	}
	t := &http.Transport{DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 5 * time.Minute,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, openTimeout)
			defer cancel()
			return w.Dial(ctx, address)
		},
		Proxy: func(r *http.Request) (*url.URL, error) { return w.proxyFor(r.URL.Scheme, at(r.URL)), nil }}
	(&httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.Header.Del("Proxy-Connection")
			p.Out.Header.Del("Proxy-Authorization")
		},
		Transport: t, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			http.Error(rw, "Rıhtım: "+err.Error(), http.StatusBadGateway)
		},
	}).ServeHTTP(rw, r)
}

// Serve answers one connection made to the proxy, until it ends.
func (w *Web) Serve(c net.Conn) {
	l := channel.NewListener()
	s := &http.Server{Handler: w, ReadHeaderTimeout: time.Minute, ErrorLog: log.New(io.Discard, "", 0),
		ConnState: func(_ net.Conn, st http.ConnState) {
			if st == http.StateClosed || st == http.StateHijacked {
				l.Close()
			}
		}}
	go l.Put(c)
	if err := s.Serve(l); err != nil && !errors.Is(err, net.ErrClosed) {
		c.Close()
	}
}
