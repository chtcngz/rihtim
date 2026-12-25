package explorer

import (
	"context"
	"crypto/hmac"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// The proxy the explorers are shown through. It listens on 127.0.0.1 only, on a port the system
// picks, and serves each session under /api/explorer-proxy/{id}.{MAC}/, where the tool serves its UI
// too (its base path). Every request must:
//
//   - name 127.0.0.1:<port> or localhost:<port> as its Host: a page of another site whose name was
//     pointed at 127.0.0.1 (DNS rebinding) is refused;
//   - come from the proxy's own origin (Origin, Sec-Fetch-Site), but for the iframe's own load, a
//     navigation: another site's page can neither read nor write through it (CSRF);
//   - carry the session's path, whose MAC is checked against the token made at start. Rıhtım's
//     window is another site than the proxy (wails://, http://wails.localhost), so the iframe is a
//     third party there, where a SameSite=Strict cookie is never sent and WebKit takes none at
//     all: the path is what proves the token on every request. Its first load carries the token
//     itself (?rihtim_token=…), which is checked and then kept in an HttpOnly SameSite=Strict
//     cookie, sent where the window allows it; a token given (cookie, header, query) must be right.
//
// The answers lose X-Frame-Options and a Content-Security-Policy that forbids frames, so the tool shows in the iframe,
// and their cookies, which the proxy keeps for the session (the window would not keep them). A
// tool that serves at its root gets its requests with the base path taken off, and one that takes
// a token of its own (TokenAuther) gets it in its header from the proxy alone. Their pages get a
// script of Rıhtım's, for its shortcuts (panelkeys.go).

const (
	proxyPrefix = "/api/explorer-proxy/"
	tokenParam  = "rihtim_token"
	tokenCookie = "rihtim_explorer"
	tokenHeader = "X-Rihtim-Explorer-Token"
)

type proxyServer struct {
	srv  *http.Server
	ln   net.Listener
	port int
}

func (p *proxyServer) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = p.srv.Shutdown(ctx)
}

// ensureProxy starts the proxy, on 127.0.0.1 and a free port, the first time an explorer opens.
func (m *Manager) ensureProxy() (*proxyServer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proxy != nil {
		return m.proxy, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &proxyServer{ln: ln, port: ln.Addr().(*net.TCPAddr).Port}
	p.srv = &http.Server{Handler: m.Handler(p.port), ReadHeaderTimeout: 15 * time.Second}
	go func() { _ = p.srv.Serve(ln) }()
	m.proxy = p
	return p, nil
}

// Handler is the proxy's handler for a proxy listening on 127.0.0.1:port.
func (m *Manager) Handler(port int) http.Handler {
	ps := strconv.Itoa(port)
	hosts := map[string]bool{"127.0.0.1:" + ps: true, "localhost:" + ps: true}
	origins := map[string]bool{"http://127.0.0.1:" + ps: true, "http://localhost:" + ps: true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hosts[strings.ToLower(r.Host)] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if !sameOrigin(r, origins) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, proxyPrefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		segment, _, _ := strings.Cut(rest, "/")
		id, mac, ok := strings.Cut(segment, ".")
		if !ok || !hmac.Equal([]byte(mac), []byte(m.mac(id))) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// A token given anywhere must be the right one.
		if !m.tokenOK(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		m.mu.Lock()
		s := m.sessions[id]
		var h http.Handler
		if s != nil {
			h = s.proxy
		}
		m.mu.Unlock()
		if s == nil {
			http.Error(w, i18n.T("this explorer was closed"), http.StatusNotFound)
			return
		}
		if h == nil {
			http.Error(w, i18n.T("the explorer is not ready yet"), http.StatusServiceUnavailable)
			return
		}
		// The first load: keep the token in the cookie, then go on without it in the address.
		if r.URL.Query().Has(tokenParam) {
			http.SetCookie(w, &http.Cookie{
				Name: tokenCookie, Value: m.tokenHex, Path: proxyPrefix,
				HttpOnly: true, SameSite: http.SameSiteStrictMode,
			})
			q := r.URL.Query()
			q.Del(tokenParam)
			to := r.URL.Path
			if enc := q.Encode(); enc != "" {
				to += "?" + enc
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		if rest == segment {
			http.Redirect(w, r, r.URL.Path+"/", http.StatusTemporaryRedirect)
			return
		}
		if rest == segment+panelKeysPath {
			servePanelKeys(w)
			return
		}
		if rest == segment+savePath {
			m.saveFile(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// sameOrigin: the request comes from the proxy's own pages, or is a navigation (the iframe's own
// load, from Rıhtım's window); anything else another site sends is refused.
func sameOrigin(r *http.Request, origins map[string]bool) bool {
	if o := r.Header.Get("Origin"); o != "" && !origins[strings.ToLower(o)] {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	default: // same-site, cross-site
		nav := r.Header.Get("Sec-Fetch-Mode") == "navigate"
		return nav && (r.Method == http.MethodGet || r.Method == http.MethodHead)
	}
}

// tokenOK: no token given (the path's MAC stands for it), or the right one. The first that is
// given counts: the query (the first load, which a cookie of an earlier run must not spoil), the
// header, the cookie.
func (m *Manager) tokenOK(r *http.Request) bool {
	given, ok := "", false
	if q := r.URL.Query(); q.Has(tokenParam) {
		given, ok = q.Get(tokenParam), true
	} else if v := r.Header.Get(tokenHeader); v != "" {
		given, ok = v, true
	} else if c, err := r.Cookie(tokenCookie); err == nil {
		given, ok = c.Value, true
	}
	return !ok || subtle.ConstantTimeCompare([]byte(given), []byte(m.tokenHex)) == 1
}

// newReverseProxy forwards a session's requests (WebSockets and streams too) to its tool.
func newReverseProxy(s *session) http.Handler {
	upstream := s.upstream
	return &httputil.ReverseProxy{
		Transport: retryTransport{http.DefaultTransport},
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			// The tool serves at its root (relative paths): the base path is the proxy's.
			pr.Out.URL.Path = stripBase(pr.In.URL.Path, s.basePath)
			pr.Out.URL.RawPath = ""
			if pr.In.URL.RawPath != "" {
				pr.Out.URL.RawPath = stripBase(pr.In.URL.RawPath, s.basePath)
			}
			// The tool sees the proxy's own address, as the browser does: its redirects and its
			// checks of Origin against Host hold.
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Prefix", s.basePath)
			pr.Out.Header.Del(tokenHeader)
			// A page comes unpacked: the panel's keys are put into it.
			if wantsPage(pr.In) {
				pr.Out.Header.Del("Accept-Encoding")
			}
			if s.auth[0] != "" {
				pr.Out.Header.Set(s.auth[0], s.auth[1])
			}
			q := pr.Out.URL.Query()
			if q.Has(tokenParam) {
				q.Del(tokenParam)
				pr.Out.URL.RawQuery = q.Encode()
			}
			// The window's cookies are not the tool's: it gets those the proxy keeps for it.
			pr.Out.Header.Del("Cookie")
			for _, c := range s.jar.Cookies(pr.Out.URL) {
				pr.Out.AddCookie(c)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if cs := resp.Cookies(); len(cs) > 0 {
				s.jar.SetCookies(resp.Request.URL, cs)
			}
			h := resp.Header
			h.Del("Set-Cookie")
			h.Del("X-Frame-Options")
			// Kept where it does not speak of frames: the pages of a Kafka and a NATS have one.
			if strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors") {
				h.Del("Content-Security-Policy")
			}
			h.Del("Content-Security-Policy-Report-Only")
			return addPanelKeys(resp, s.basePath)
		},
		FlushInterval: -1, // streams (server-sent events, gRPC-web) as they come
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, i18n.F("the explorer's tool does not answer: %v", err), http.StatusBadGateway)
		},
	}
}

// savePath takes the files a tool's page saves (datacc's save=, frontend/explorer.js): a window that is
// no browser may drop a download without a word, and a NATS' stream can be deleted once its snapshot was
// saved.
const savePath = "/__rihtim/save"

// ErrNotSaved: the developer chose no place for the file.
var ErrNotSaved = errors.New("not saved")

func (m *Manager) saveFile(w http.ResponseWriter, r *http.Request) {
	// A form of another page could be sent here, this type not without being asked about first.
	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/octet-stream" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if m.OnSave == nil {
		http.Error(w, "no place to save to", http.StatusNotImplemented)
		return
	}
	switch err := m.OnSave(r.URL.Query().Get("name"), r.Body); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, ErrNotSaved):
		http.Error(w, "not saved", http.StatusConflict)
	default:
		http.Error(w, "not saved", http.StatusInternalServerError)
	}
}

// A Docker port can briefly drop an idle upstream socket. Retry only
// idempotent reads. Never replay a write after an ambiguous response.
type retryTransport struct{ base http.RoundTripper }

func (a retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for i := 0; ; i++ {
		res, err := a.base.RoundTrip(req.Clone(req.Context()))
		if err == nil || req.Method != http.MethodGet || i >= 2 || req.Context().Err() != nil {
			return res, err
		}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(time.Duration(i+1) * 180 * time.Millisecond):
		}
	}
}

// stripBase is a path under the base path as the tool serves it, at its root.
func stripBase(path, base string) string {
	rest := strings.TrimPrefix(path, base)
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}
	return rest
}
