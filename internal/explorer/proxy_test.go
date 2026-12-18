package explorer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/chtcngz/rihtim/internal/docker"
)

// fakeEngine runs "helpers" as one HTTP server (the tool), and keeps what was asked of it.
type fakeEngine struct {
	mu      sync.Mutex
	tool    *httptest.Server
	target  docker.ContainerDetails
	specs   []docker.HelperSpec
	running map[string]bool
	removed []string
	orphans []string
	hasImg  bool
}

func (f *fakeEngine) ContainerDetailsAPI(_ context.Context, id string) (docker.ContainerDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == f.target.ID {
		return f.target, nil
	}
	if f.running[id] {
		return docker.ContainerDetails{ID: id, Running: true}, nil
	}
	return docker.ContainerDetails{}, errors.New("no such container")
}
func (f *fakeEngine) ImageExists(context.Context, string) bool { return f.hasImg }
func (f *fakeEngine) ImageLoad(context.Context, io.Reader) ([]string, error) {
	return nil, errors.New("not here")
}
func (f *fakeEngine) ImagePull(context.Context, string) error { return errors.New("offline") }
func (f *fakeEngine) RunHelper(_ context.Context, spec docker.HelperSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	id := fmt.Sprintf("helper-%d", len(f.specs))
	f.running[id] = true
	return id, nil
}
func (f *fakeEngine) HelperHostPort(context.Context, string, string) (int, error) {
	u, _ := url.Parse(f.tool.URL)
	return strconv.Atoi(u.Port())
}
func (f *fakeEngine) RemoveHelper(_ context.Context, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.running, id)
	f.removed = append(f.removed, id)
}
func (f *fakeEngine) HelperLogs(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (f *fakeEngine) ImageSize(context.Context, string) (int64, bool) { return 42, f.hasImg }
func (f *fakeEngine) RemoveImageAPI(context.Context, string, bool) error {
	return nil
}
func (f *fakeEngine) InternalContainers(context.Context) ([]string, error) {
	return f.orphans, nil
}

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// toolHandler stands for WhoDB: a page that forbids framing, a session cookie, a CSRF cookie
// wanted back in a header, and a WebSocket echo.
func toolHandler(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/ws"):
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		mt, msg, err := c.ReadMessage()
		if err == nil {
			_ = c.WriteMessage(mt, append([]byte("echo:"), msg...))
		}
	case strings.HasSuffix(r.URL.Path, "/login"):
		http.SetCookie(w, &http.Cookie{Name: "whodb_ce_session", Value: "sess-1", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.SetCookie(w, &http.Cookie{Name: "whodb_csrf", Value: "csrf-1", Path: "/"})
		fmt.Fprint(w, "logged in")
	case strings.HasSuffix(r.URL.Path, "/api/query") && r.Header.Get("X-Csrf-Token") == "" && r.Header.Get("Cookie") == "":
		// Rıhtım's own sign-in with the connection's profile (AutoLogin).
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"Id":"db"`) {
			http.Error(w, "unknown profile", http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "whodb_ce_session", Value: "sess-1", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.SetCookie(w, &http.Cookie{Name: "whodb_csrf", Value: "csrf-1", Path: "/"})
		fmt.Fprint(w, `{"data":{"LoginWithSourceProfile":{"Status":true}}}`)
	case strings.HasSuffix(r.URL.Path, "/api/query"):
		c, err := r.Cookie("whodb_ce_session")
		if err != nil || c.Value != "sess-1" || r.Header.Get("X-Csrf-Token") != "csrf-1" {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Cookie") != "" && strings.Contains(r.Header.Get("Cookie"), tokenCookie) {
			http.Error(w, "the proxy's cookie leaked", http.StatusTeapot)
			return
		}
		fmt.Fprintf(w, "ok host=%s", r.Host)
	default:
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		fmt.Fprint(w, "<html>tool</html>")
	}
}

func newTestManager(t *testing.T) (*Manager, *fakeEngine) {
	t.Helper()
	tool := httptest.NewServer(http.HandlerFunc(toolHandler))
	t.Cleanup(tool.Close)
	eng := &fakeEngine{tool: tool, hasImg: true, running: map[string]bool{}}
	eng.target = target("postgres:16", map[string]string{"POSTGRES_PASSWORD": "pw"})
	m, err := NewManager(func() (Engine, error) { return eng, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	return m, eng
}

// openReady opens an explorer on the fake target and waits for its URL.
func openReady(t *testing.T, m *Manager) SessionInfo {
	t.Helper()
	ready := make(chan SessionInfo, 8)
	m.OnStatus = func(s SessionInfo) {
		if s.Phase == PhaseReady || s.Phase == PhaseError {
			ready <- s
		}
	}
	if _, err := m.Open(context.Background(), "abc123", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-ready:
		if s.Phase != PhaseReady {
			t.Fatalf("not ready: %+v", s)
		}
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("no ready status")
	}
	return SessionInfo{}
}

func noRedirects() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func do(t *testing.T, method, u string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, u, nil)
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := noRedirects().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestOpenStartsToolOnTargetNetwork(t *testing.T) {
	m, eng := newTestManager(t)
	s := openReady(t, m)
	if len(eng.specs) != 1 {
		t.Fatalf("helpers: %d", len(eng.specs))
	}
	spec := eng.specs[0]
	if spec.Network != "shop_default" || spec.Port != "8080" || spec.Image != whodbImage {
		t.Fatalf("spec: %+v", spec)
	}
	var base string
	for _, e := range spec.Env {
		if v, ok := strings.CutPrefix(e, "WHODB_BASE_PATH="); ok {
			base = v
		}
	}
	u, _ := url.Parse(s.URL)
	if u.Hostname() != "127.0.0.1" || u.Path != base+"/storage-unit" || base == "" {
		t.Fatalf("url %s, base path %q", s.URL, base)
	}
	// Signed in by Rıhtım: the panel's first query already carries the tool's session.
	resp := do(t, "POST", "http://"+u.Host+base+"/api/query", map[string]string{"Origin": "http://" + u.Host})
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 {
		t.Fatalf("not signed in: %d %s", resp.StatusCode, body)
	}
	m.Close(s.ID)
	if len(eng.removed) != 1 || eng.removed[0] != "helper-1" {
		t.Fatalf("removed: %v", eng.removed)
	}
	// Closed: its path answers no more.
	if resp := do(t, "GET", s.URL, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("closed session answered %d", resp.StatusCode)
	}
}

func TestProxySecurity(t *testing.T) {
	m, _ := newTestManager(t)
	s := openReady(t, m)
	u, _ := url.Parse(s.URL)
	base := "http://" + u.Host + strings.TrimSuffix(u.Path, "storage-unit") // no token
	origin := "http://" + u.Host

	// The first load: the token is checked, kept in the cookie, taken out of the address.
	resp := do(t, "GET", s.URL, map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != u.Path {
		t.Fatalf("first load: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	ck := resp.Header.Get("Set-Cookie")
	for _, want := range []string{tokenCookie + "=" + m.tokenHex, "HttpOnly", "SameSite=Strict", "Path=" + proxyPrefix} {
		if !strings.Contains(ck, want) {
			t.Fatalf("cookie %q lacks %q", ck, want)
		}
	}

	cases := []struct {
		name string
		url  string
		hdr  map[string]string
		want int
	}{
		{"page through the path", base, nil, 200},
		{"with the cookie", base, map[string]string{"Cookie": tokenCookie + "=" + m.tokenHex}, 200},
		{"localhost host", base, map[string]string{"Host": strings.Replace(u.Host, "127.0.0.1", "localhost", 1)}, 200},
		{"DNS rebinding host", base, map[string]string{"Host": "evil.example:" + u.Port()}, 403},
		{"other port in host", base, map[string]string{"Host": "127.0.0.1:1"}, 403},
		{"foreign origin", base, map[string]string{"Origin": "https://evil.example"}, 403},
		{"null origin", base, map[string]string{"Origin": "null"}, 403},
		{"own origin", base, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, 200},
		{"cross-site fetch", base, map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors"}, 403},
		{"same-site no-cors", base, map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "no-cors"}, 403},
		{"wrong token", strings.Replace(s.URL, m.tokenHex, strings.Repeat("0", 64), 1), nil, 403},
		{"wrong cookie", base, map[string]string{"Cookie": tokenCookie + "=nope"}, 403},
		{"wrong header", base, map[string]string{tokenHeader: "nope"}, 403},
		{"stale cookie, right token", s.URL, map[string]string{"Cookie": tokenCookie + "=stale"}, 303},
		{"forged MAC", strings.Replace(base, s.ID+".", s.ID+".00", 1), nil, 403},
		{"no session segment", "http://" + u.Host + "/api/explorer-proxy/", nil, 403},
		{"outside the prefix", "http://" + u.Host + "/", nil, 404},
	}
	for _, c := range cases {
		if resp := do(t, "GET", c.url, c.hdr); resp.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.name, resp.StatusCode, c.want)
		}
	}
	// A cross-site POST, even a navigation (a form), is refused.
	if resp := do(t, "POST", base+"api/query", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate"}); resp.StatusCode != 403 {
		t.Errorf("cross-site form POST: %d", resp.StatusCode)
	}
}

func TestProxyFramingCookiesAndWebSocket(t *testing.T) {
	m, _ := newTestManager(t)
	s := openReady(t, m)
	u, _ := url.Parse(s.URL)
	base := "http://" + u.Host + strings.TrimSuffix(u.Path, "storage-unit")

	resp := do(t, "GET", base, nil)
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "<html>tool</html>" {
		t.Fatalf("body %q", body)
	}
	for _, h := range []string{"X-Frame-Options", "Content-Security-Policy"} {
		if resp.Header.Get(h) != "" {
			t.Errorf("%s kept", h)
		}
	}
	// The tool's cookies stay with the proxy, which sends them back (and the CSRF one as its header).
	resp = do(t, "POST", base+"login", map[string]string{"Origin": "http://" + u.Host})
	if resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("the tool's cookie reached the window: %q", resp.Header.Get("Set-Cookie"))
	}
	resp = do(t, "POST", base+"api/query", map[string]string{"Origin": "http://" + u.Host, "Cookie": tokenCookie + "=" + m.tokenHex})
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok host="+u.Host {
		t.Fatalf("query: %d %q", resp.StatusCode, body)
	}

	// WebSockets go through, from the proxy's own origin only.
	ws := "ws://" + u.Host + strings.TrimSuffix(u.Path, "storage-unit") + "ws"
	c, _, err := websocket.DefaultDialer.Dial(ws, http.Header{"Origin": {"http://" + u.Host}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.WriteMessage(websocket.TextMessage, []byte("hi"))
	_, msg, err := c.ReadMessage()
	if err != nil || string(msg) != "echo:hi" {
		t.Fatalf("websocket: %q %v", msg, err)
	}
	if _, resp, err := websocket.DefaultDialer.Dial(ws, http.Header{"Origin": {"https://evil.example"}}); err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("foreign websocket was not refused: %v", err)
	}
}

func TestProxyListensOnLoopbackOnly(t *testing.T) {
	m, _ := newTestManager(t)
	p, err := m.ensureProxy()
	if err != nil {
		t.Fatal(err)
	}
	host, _, _ := net.SplitHostPort(p.ln.Addr().String())
	if host != "127.0.0.1" {
		t.Fatalf("listens on %s", host)
	}
}

func TestCleanupOrphansKeepsOwn(t *testing.T) {
	m, eng := newTestManager(t)
	openReady(t, m)
	eng.orphans = []string{"old-1", "helper-1", "old-2"}
	n, err := m.CleanupOrphans(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if strings.Join(eng.removed, ",") != "old-1,old-2" {
		t.Fatalf("removed %v", eng.removed)
	}
}

func TestNoArchiveOfflineSaysSo(t *testing.T) {
	m, eng := newTestManager(t)
	eng.hasImg = false
	m.Dirs = []string{t.TempDir()}
	got := make(chan SessionInfo, 8)
	m.OnStatus = func(s SessionInfo) {
		if s.Phase == PhaseError {
			got <- s
		}
	}
	if _, err := m.Open(context.Background(), "abc123", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if !strings.Contains(s.Error, "tools/whodb.tar.gz") {
			t.Fatalf("error %q", s.Error)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no error status")
	}
	if len(eng.specs) != 0 {
		t.Fatal("a tool was started without its image")
	}
}
