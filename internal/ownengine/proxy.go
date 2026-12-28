package ownengine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Proxy is the engine's address on Windows: it passes requests on to the engine in WSL, with Windows'
// folders translated and its ports looked at.
type Proxy struct {
	// Dial opens a connection to the engine's socket.
	Dial func() (net.Conn, error)
	// Wait returns once the engine can be asked; the error tells why it cannot.
	Wait func(ctx context.Context) error
	// Use is told of every request before that, and what it gives is called at the request's end. An error
	// refuses it. May be nil.
	Use func(r *http.Request) (done func(), err error)
	// Owner tells which program of Windows holds a port ("" when none does, or the engine itself).
	Owner func(port int) string

	client *http.Client
	pass   *httputil.ReverseProxy
}

func NewProxy(dial func() (net.Conn, error), wait func(context.Context) error, owner func(int) string) *Proxy {
	p := &Proxy{Dial: dial, Wait: wait, Owner: owner}
	t := &http.Transport{
		DialContext:        func(context.Context, string, string) (net.Conn, error) { return p.Dial() },
		DisableCompression: true, MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute,
	}
	p.client = &http.Client{Transport: t}
	p.pass = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", "docker"
			r.Out.Host = r.In.Host
		},
		Transport: t, FlushInterval: -1, // logs and events, as they come
		ModifyResponse: func(r *http.Response) error {
			do := answers(r.Request)
			if do == nil || r.StatusCode != http.StatusOK {
				return nil
			}
			b, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err != nil {
				return err
			}
			setBody(&r.Body, &r.ContentLength, r.Header, do(b))
			r.TransferEncoding = nil
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				note.Warn("the connection to the engine was cut", "request", r.Method+" "+r.URL.Path, "err", err)
				refuse(w, http.StatusBadGateway, "the connection to Rıhtım's engine was cut: "+err.Error())
			}
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return p
}

func setBody(body *io.ReadCloser, length *int64, h http.Header, b []byte) {
	*body, *length = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	h.Set("Content-Length", strconv.Itoa(len(b)))
}

// refuse answers as the engine does: the docker command shows the message.
func refuse(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.Use != nil {
		done, err := p.Use(r)
		if err != nil {
			refuse(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		defer done()
	}
	if err := p.Wait(r.Context()); err != nil {
		refuse(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if r.Header.Get("Upgrade") != "" {
		p.upgrade(w, r)
		return
	}
	if do := rewrites(r); do != nil {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		setBody(&r.Body, &r.ContentLength, r.Header, do(b))
		r.TransferEncoding = nil
	}
	if m := startPath.FindStringSubmatch(r.URL.Path); m != nil && r.Method == http.MethodPost {
		if said := p.taken(r.Context(), m[1], m[2]); said != "" {
			p.drop(r.Context(), m[1], m[2])
			refuse(w, http.StatusInternalServerError, said)
			return
		}
	}
	p.pass.ServeHTTP(w, r)
}

// taken tells of a port the container wants that a program of Windows holds. The engine, in WSL, does
// not see that program: the container would start, and Windows would go on reaching the program.
func (p *Proxy) taken(ctx context.Context, version, id string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var c struct {
		State      struct{ Running bool }
		HostConfig struct {
			PortBindings map[string][]struct{ HostPort string }
		}
	}
	// One that runs holds its ports itself. What cannot be asked is left to the engine to tell.
	if err := p.get(ctx, version+"/containers/"+id+"/json", &c); err != nil || c.State.Running {
		return ""
	}
	for inside, bindings := range c.HostConfig.PortBindings {
		if !strings.HasSuffix(inside, "/tcp") {
			continue
		}
		for _, b := range bindings {
			port, err := strconv.Atoi(b.HostPort)
			if err != nil || port == 0 {
				continue
			}
			if who := p.Owner(port); who != "" {
				return fmt.Sprintf("ports are not available: exposing port TCP 0.0.0.0:%d: address already in use on Windows by %s", port, who)
			}
		}
	}
	return ""
}

// drop removes a container of "docker run --rm" whose start was refused, as the engine does: the
// command waits for that, and would wait for ever.
func (p *Proxy) drop(ctx context.Context, version, id string) {
	var c struct {
		HostConfig struct{ AutoRemove bool }
	}
	if p.get(ctx, version+"/containers/"+id+"/json", &c) != nil || !c.HostConfig.AutoRemove {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, "http://docker"+version+"/containers/"+id+"?force=1&v=1", nil)
	if err != nil {
		return
	}
	if r, err := p.client.Do(req); err == nil {
		r.Body.Close()
	}
}

// get asks the engine itself.
func (p *Proxy) get(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	r, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("the engine answered %s", r.Status)
	}
	return json.NewDecoder(r.Body).Decode(into)
}

// upgrade carries what becomes a connection of its own: attach, exec and BuildKit. The end of one
// direction is passed on, so "docker run -i" sees the end of its input.
func (p *Proxy) upgrade(w http.ResponseWriter, r *http.Request) {
	// Read before the connection is taken over; what exec is started with is small.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	setBody(&r.Body, &r.ContentLength, r.Header, body)
	r.TransferEncoding = nil
	s, err := p.Dial()
	if err != nil {
		refuse(w, http.StatusBadGateway, err.Error())
		return
	}
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		s.Close()
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := r.Write(s); err != nil {
		s.Close()
		conn.Close()
		return
	}
	channel.Join(buffered{conn, buf.Reader}, s)
}

// buffered is conn, with what was already read of it first.
type buffered struct {
	net.Conn
	r io.Reader
}

func (b buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b buffered) CloseWrite() error {
	if c, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return b.Conn.Close()
}
