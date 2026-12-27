// Package pageprobe stands between the gateway and a service that serves a web page, while Rıhtım's
// Frontend tab collects the page's errors: it passes every request on, puts a small script at the
// start of the pages it sees, and hands on what that script tells. Neither the project nor its image
// changes. It runs in a container of its own (cmd/relay); internal/browser is the app's side of it.
package pageprobe

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Port is where it listens in its container.
const Port = 8080

// Hello is its first line, once it listens; a Batch a line follows.
const Hello = "ready"

const (
	folder     = "/__rihtim/"
	scriptName = "browser.js"
	reportName = "browser"
	maxReport  = 128 << 10
	// The start of a page is looked through this far for its head.
	maxHead = 64 << 10
)

//go:embed probe.js
var script []byte

// worker stands in for a page's service worker, which would show the page from its own store, without
// the script. The browser asks for the worker again at every visit, so the page's own is back at the
// first one after the collecting; what it stored stays.
const worker = `self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
`

// Report is one thing a page told: an error (kind error, promise or console), a request that failed
// (http; status 0: no answer), a file that did not load (load), or that a page opened (page). Of its
// speed: requests that come again at once (repeat), one that took long (slow), a picture far larger
// than it is shown (image), and a while in which the page did not react (freeze).
// wait: a request that is not answered yet; visit: what opening the page took.
type Report struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Stack  string `json:"stack"`
	Method string `json:"method"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	MS     int    `json:"ms"`
	Count  int    `json:"count"`

	Times    int    `json:"times,omitempty"`    // repeat: how many at once,
	Distinct int    `json:"distinct,omitempty"` // and of how many addresses
	Wait     int    `json:"wait,omitempty"`     // slow: until the answer began, in ms; 0: not told
	Size     int    `json:"size,omitempty"`     // slow, image: in bytes; 0: not told
	Natural  string `json:"natural,omitempty"`  // image: its pixels,
	Shown    string `json:"shown,omitempty"`    // and those it is shown with

	Visit *Visit `json:"visit,omitempty"`
}

// Visit is one opening of a page, in ms from its start.
type Visit struct {
	Shown    int `json:"shown"`    // until its largest part was there
	Load     int `json:"load"`     // until all it began with was loaded
	Requests int `json:"requests"` // until a moment after that
	Size     int `json:"size"`     // their bytes, as they were sent
	Frozen   int `json:"frozen"`   // how long it did not react
}

// Batch is what a page told at once. A page's text is anybody's: it is to be shown, never trusted.
type Batch struct {
	Origin  string   `json:"origin"`
	Page    string   `json:"page"`
	Reports []Report `json:"reports"`
}

// Handler passes requests on to target. route is the service's at the gateway, "" for /: the script's
// own address in the page must have it, or it would lead to another service.
func Handler(target *url.URL, route string, tell func(Batch)) http.Handler {
	// To one service on the same network: no proxy, and what comes compressed goes on that way.
	way := http.DefaultTransport.(*http.Transport).Clone()
	way.Proxy, way.DisableCompression, way.MaxIdleConnsPerHost = nil, true, 64
	proxy := &httputil.ReverseProxy{
		Transport: way,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
			// The gateway wrote them, and Rewrite takes them away.
			for _, k := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				if v, ok := r.In.Header[k]; ok {
					r.Out.Header[k] = v
				}
			}
			if navigates(r.In) {
				// As plain text, and whole: a page the browser kept has no script in it.
				for _, k := range []string{"Accept-Encoding", "If-None-Match", "If-Modified-Since", "Range"} {
					r.Out.Header.Del(k)
				}
			}
		},
		ModifyResponse: func(r *http.Response) error {
			if navigates(r.Request) {
				inject(r, route)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) },
		ErrorLog:     log.New(io.Discard, "", 0),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, folder+scriptName):
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(script)
		case strings.HasSuffix(r.URL.Path, folder+reportName):
			take(w, r, tell)
		case r.Header.Get("Service-Worker") == "script":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = io.WriteString(w, worker)
		default:
			proxy.ServeHTTP(w, r)
		}
	})
}

func take(w http.ResponseWriter, r *http.Request, tell func(Batch)) {
	// Another site's page may post here too, but its browser says where it comes from.
	if site := r.Header.Get("Sec-Fetch-Site"); r.Method != http.MethodPost || site != "" && site != "same-origin" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var b Batch
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReport)).Decode(&b) != nil || len(b.Reports) > 64 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	tell(b)
	w.WriteHeader(http.StatusNoContent)
}

// navigates tells a page's own request from its scripts': only what the browser shows as a page gets
// the script, not a piece of HTML a script asks for.
func navigates(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" {
		return d == "document" || d == "iframe"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

var (
	headTag = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
	topTag  = regexp.MustCompile(`(?i)^\s*(<!doctype[^>]*>)?\s*(<html(\s[^>]*)?>)?`)
	nonce   = regexp.MustCompile(`'nonce-([^']+)'`)
)

func inject(r *http.Response, route string) {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "text/html") || r.Header.Get("Content-Encoding") != "" || r.Body == nil {
		return
	}
	base := html.EscapeString(strings.TrimSuffix(route, "/") + folder)
	tag := `<script src="` + base + scriptName + `" data-to="` + base + reportName + `"`
	// A page that allows its scripts by a nonce tells it in its header.
	if m := nonce.FindStringSubmatch(r.Header.Get("Content-Security-Policy")); m != nil {
		tag += ` nonce="` + html.EscapeString(m[1]) + `"`
	}
	r.Body = &page{body: r.Body, tag: tag + "></script>"}
	r.ContentLength = -1
	for _, k := range []string{"Content-Length", "Etag", "Last-Modified"} {
		r.Header.Del(k)
	}
	// Allows the page's own profiler, which tells where it was while it did not react.
	r.Header.Add("Document-Policy", "js-profiling")
	// Not kept: it would be shown with the script after the collecting ends.
	r.Header.Set("Cache-Control", "no-store")
}

// page is a page's text with the script's tag in it. Only its start is waited for, so one sent piece
// by piece is still shown piece by piece.
type page struct {
	body io.ReadCloser
	tag  string
	rest io.Reader
}

func (p *page) Close() error { return p.body.Close() }

func (p *page) Read(b []byte) (int, error) {
	if p.rest == nil {
		var start []byte
		buf := make([]byte, 4096)
		at := -1
		var err error
		for at < 0 && err == nil && len(start) < maxHead {
			var n int
			n, err = p.body.Read(buf)
			start = append(start, buf[:n]...)
			if m := headTag.FindIndex(start); m != nil {
				at = m[1]
			}
		}
		if at < 0 {
			at = topTag.FindIndex(start)[1]
		}
		rest := io.Reader(p.body)
		if err != nil {
			rest = failing{err}
		}
		p.rest = io.MultiReader(bytes.NewReader(start[:at]), strings.NewReader(p.tag), bytes.NewReader(start[at:]), rest)
	}
	return p.rest.Read(b)
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// linger is how long it goes on once it is ended: Traefik takes changed routes within 2 s, and when
// Rıhtım itself ended, nobody waited for the switch, whose round can take several.
var linger = 12 * time.Second

// Run is the container's program: it serves until in ends, which is the end of the Rıhtım that
// started it however it ended.
func Run(in io.Reader, out io.Writer, target, route string) error {
	return run(in, out, target, route, fmt.Sprintf(":%d", Port))
}

func run(in io.Reader, out io.Writer, target, route, address string) error {
	if _, _, err := net.SplitHostPort(target); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	lines := json.NewEncoder(out)
	srv := &http.Server{
		Handler: Handler(&url.URL{Scheme: "http", Host: target}, route, func(b Batch) {
			mu.Lock()
			defer mu.Unlock()
			_ = lines.Encode(b)
		}),
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	if _, err := fmt.Fprintln(out, Hello, ln.Addr()); err != nil {
		ln.Close()
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, in)
		time.Sleep(linger)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			srv.Close()
		}
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
