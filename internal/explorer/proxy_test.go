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
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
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
	// pulls: what was pulled; pullErr: per source, the pull's error; tags: src -> ref named;
	// digests: the engine's image's RepoDigests; remote: per source, the registry's digest.
	pulls   []string
	pullErr map[string]error
	tags    map[string]string
	digests []string
	remote  map[string]string
	// authToken: the AUTH_TOKEN the last tool was started with.
	authToken string
	// listed: the containers the engine lists (their filter kept in filters); others: their details.
	listed  []docker.Container
	filters []map[string][]string
	others  map[string]docker.ContainerDetails
	// files: "container:/path" -> its text; exec: what a command in a container prints (nil: it has none).
	files map[string]string
	exec  func(id string, cmd, env []string) string
	// images: the ones the engine has beside hasImg; loads: the one an archive holds ("": no load);
	// untagged: the ones removed.
	images   []string
	loads    string
	untagged []string
}

func (f *fakeEngine) ContainersFilteredAPI(_ context.Context, _ bool, filters map[string][]string) ([]docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filters = append(f.filters, filters)
	return f.listed, nil
}

func (f *fakeEngine) ReadTextAPI(_ context.Context, id, path string, _ int64) (string, error) {
	if text, ok := f.files[id+":"+path]; ok {
		return text, nil
	}
	return "", errors.New("no such file")
}

func (f *fakeEngine) FindFilesAPI(context.Context, string, string, []string) []string { return nil }
func (f *fakeEngine) ExecOutputAPI(_ context.Context, id string, cmd, env []string) (string, error) {
	if f.exec == nil {
		return "", errors.New("no such program")
	}
	return f.exec(id, cmd, env), nil
}

func (f *fakeEngine) ContainerDetailsAPI(_ context.Context, id string) (docker.ContainerDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == f.target.ID {
		return f.target, nil
	}
	if d, ok := f.others[id]; ok {
		return d, nil
	}
	if f.running[id] {
		return docker.ContainerDetails{ID: id, Running: true}, nil
	}
	return docker.ContainerDetails{}, errors.New("no such container")
}
func (f *fakeEngine) ImageExists(_ context.Context, ref string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hasImg || slices.Contains(f.images, ref)
}
func (f *fakeEngine) ImageLoad(_ context.Context, r io.Reader) ([]string, error) {
	if f.loads == "" {
		return nil, errors.New("not here")
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images = append(f.images, f.loads)
	return []string{f.loads}, nil
}
func (f *fakeEngine) ImageTags(_ context.Context, repo string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.images), nil
}
func (f *fakeEngine) ImagePull(_ context.Context, ref string, progress func(docker.PullProgress)) error {
	f.mu.Lock()
	f.pulls = append(f.pulls, ref)
	err, ok := f.pullErr[ref]
	f.mu.Unlock()
	if !ok {
		return errors.New("offline")
	}
	if err == nil && progress != nil {
		progress(docker.PullProgress{Ref: ref, Layers: 2, Done: 1, Current: 1 << 20, Total: 4 << 20, Status: "Downloading"})
		progress(docker.PullProgress{Ref: ref, Layers: 2, Done: 2, Current: 4 << 20, Total: 4 << 20, Status: "Pull complete"})
	}
	return err
}
func (f *fakeEngine) ImageTag(_ context.Context, src, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tags == nil {
		f.tags = map[string]string{}
	}
	f.tags[src] = ref
	return nil
}
func (f *fakeEngine) ImageInfoAPI(ctx context.Context, ref string) (docker.ImageInfo, error) {
	if !f.ImageExists(ctx, ref) {
		return docker.ImageInfo{}, errors.New("no such image")
	}
	return docker.ImageInfo{ID: "id of " + ref, Tags: []string{ref}, Digests: f.digests}, nil
}
func (f *fakeEngine) SaveImages(context.Context, []string, string, docker.Compression, func(int64)) error {
	return errors.New("nothing to save")
}
func (f *fakeEngine) RegistryDigest(_ context.Context, ref string) (string, error) {
	if d, ok := f.remote[ref]; ok {
		return d, nil
	}
	return "", errors.New("dial tcp: lookup registry: no such host")
}
func (f *fakeEngine) RunHelper(_ context.Context, spec docker.HelperSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	for _, e := range spec.Env {
		if v, ok := strings.CutPrefix(e, "AUTH_TOKEN="); ok {
			f.authToken = v
		}
	}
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
func (f *fakeEngine) RemoveImageAPI(_ context.Context, ref string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.untagged = append(f.untagged, ref)
	return nil
}
func (f *fakeEngine) InternalContainers(context.Context) ([]string, error) {
	return f.orphans, nil
}

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// toolHandler stands for datacc: it serves at its root (the proxy takes its base path off), its API
// wants the session's AUTH_TOKEN in X-Auth-Token, its page forbids framing; a cookie the proxy keeps
// for it, and a WebSocket echo.
func toolHandler(token *string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, proxyPrefix) {
			http.Error(w, "the base path reached the tool: "+r.URL.Path, http.StatusNotFound)
			return
		}
		switch {
		case r.URL.Path == "/ws":
			c, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			mt, msg, err := c.ReadMessage()
			if err == nil {
				_ = c.WriteMessage(mt, append([]byte("echo:"), msg...))
			}
		case r.URL.Path == "/login":
			http.SetCookie(w, &http.Cookie{Name: "tool_session", Value: "sess-1", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			fmt.Fprint(w, "logged in")
		case strings.HasPrefix(r.URL.Path, "/api/"):
			if *token == "" || r.Header.Get("X-Auth-Token") != *token {
				http.Error(w, `{"error":{"code":"UNAUTHORIZED"}}`, http.StatusUnauthorized)
				return
			}
			if strings.Contains(r.Header.Get("Cookie"), tokenCookie) {
				http.Error(w, "the proxy's cookie leaked", http.StatusTeapot)
				return
			}
			c, _ := r.Cookie("tool_session")
			sess := ""
			if c != nil {
				sess = c.Value
			}
			fmt.Fprintf(w, "ok %s host=%s session=%s", r.URL.Path, r.Host, sess)
		default:
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			fmt.Fprint(w, `<html><script src="./assets/app.js"></script>tool</html>`)
		}
	}
}

func newTestManager(t *testing.T) (*Manager, *fakeEngine) {
	t.Helper()
	eng := &fakeEngine{hasImg: true, running: map[string]bool{}}
	tool := httptest.NewServer(toolHandler(&eng.authToken))
	t.Cleanup(tool.Close)
	eng.tool = tool
	eng.target = target("postgres:16", map[string]string{"POSTGRES_PASSWORD": "pw"})
	m, err := NewManager(func() (Engine, error) { return eng, nil })
	if err != nil {
		t.Fatal(err)
	}
	m.Pulls.LoggedIn = func() []string { return nil } // not this computer's docker login
	m.datacc = fstest.MapFS{}                         // nor the datacc this copy of the repository may have built in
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
	if spec.Network != "shop_default" || spec.Port != "8080" || spec.Image != dataccImage || s.Tool != "datacc" {
		t.Fatalf("spec: %+v, tool %q", spec, s.Tool)
	}
	env := strings.Join(spec.Env, "\n")
	for _, want := range []string{"PG_HOST=shop-db-1", "PG_PASSWORD=pw", "AUTH_TOKEN="} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q:\n%s", want, env)
		}
	}
	if len(eng.authToken) < 32 {
		t.Fatalf("auth token %q", eng.authToken)
	}
	u, _ := url.Parse(s.URL)
	if u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, proxyPrefix+s.ID+".") || !strings.HasSuffix(u.Path, "/") {
		t.Fatalf("url %s", s.URL)
	}
	// datacc's API through the proxy: the base path taken off, its token added by the proxy alone.
	resp := do(t, "POST", "http://"+u.Host+u.Path+"api/query", map[string]string{"Origin": "http://" + u.Host})
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || !strings.HasPrefix(string(body), "ok /api/query") {
		t.Fatalf("api: %d %s", resp.StatusCode, body)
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

// The tool's own port answers no one without the session's token, which only the proxy has.
func TestToolPortWantsTheProxysToken(t *testing.T) {
	m, eng := newTestManager(t)
	openReady(t, m)
	resp, err := http.Get(eng.tool.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the tool answered %d without its token", resp.StatusCode)
	}
}

func TestProxySecurity(t *testing.T) {
	m, _ := newTestManager(t)
	s := openReady(t, m)
	u, _ := url.Parse(s.URL)
	base := "http://" + u.Host + u.Path // no token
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
	base := "http://" + u.Host + u.Path

	resp := do(t, "GET", base, nil)
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "tool</html>") {
		t.Fatalf("body %q", body)
	}
	for _, h := range []string{"X-Frame-Options", "Content-Security-Policy"} {
		if resp.Header.Get(h) != "" {
			t.Errorf("%s kept", h)
		}
	}
	// The tool's cookies stay with the proxy, which sends them back.
	resp = do(t, "POST", base+"login", map[string]string{"Origin": "http://" + u.Host})
	if resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("the tool's cookie reached the window: %q", resp.Header.Get("Set-Cookie"))
	}
	// A token the window sends is never the tool's: the proxy's is.
	resp = do(t, "POST", base+"api/query", map[string]string{"Origin": "http://" + u.Host, "Cookie": tokenCookie + "=" + m.tokenHex, "X-Auth-Token": "forged"})
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok /api/query host="+u.Host+" session=sess-1" {
		t.Fatalf("query: %d %q", resp.StatusCode, body)
	}

	// WebSockets go through, from the proxy's own origin only.
	ws := "ws://" + u.Host + u.Path + "ws"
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

// A tool's container removed behind Rıhtım's back: the session is told dead, and the panel opens anew.
func TestAlive(t *testing.T) {
	m, eng := newTestManager(t)
	s := openReady(t, m)
	if !m.Alive(t.Context(), s.ID) {
		t.Fatal("an open session's tool does not run")
	}
	eng.mu.Lock()
	clear(eng.running)
	eng.mu.Unlock()
	if m.Alive(t.Context(), s.ID) || m.Alive(t.Context(), "nobody") {
		t.Error("a tool that is gone runs")
	}
}

func TestStripBase(t *testing.T) {
	cases := map[[2]string]string{
		{"/api/explorer-proxy/a.b/api/query", "/api/explorer-proxy/a.b"}:   "/api/query",
		{"/api/explorer-proxy/a.b/", "/api/explorer-proxy/a.b"}:            "/",
		{"/api/explorer-proxy/a.b", "/api/explorer-proxy/a.b"}:             "/",
		{"/api/explorer-proxy/a.b/assets/x.js", "/api/explorer-proxy/a.b"}: "/assets/x.js",
	}
	for in, want := range cases {
		if got := stripBase(in[0], in[1]); got != want {
			t.Errorf("stripBase(%q) = %q, want %q", in[0], got, want)
		}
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
	m.Pulls.LoggedIn = func() []string { return nil }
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
		if !strings.Contains(s.Error, "tools/datacc.tar.gz") {
			t.Fatalf("error %q", s.Error)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no error status")
	}
	if len(eng.specs) != 0 {
		t.Fatal("a tool was started without its image")
	}
}
