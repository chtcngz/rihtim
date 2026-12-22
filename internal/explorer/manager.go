package explorer

import (
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Engine is what the Manager needs of the Docker engine (a *docker.Client).
type Engine interface {
	ContainerDetailsAPI(ctx context.Context, id string) (docker.ContainerDetails, error)
	ImageExists(ctx context.Context, ref string) bool
	ImageLoad(ctx context.Context, archive io.Reader) ([]string, error)
	ImagePull(ctx context.Context, ref string, progress func(docker.PullProgress)) error
	RunHelper(ctx context.Context, spec docker.HelperSpec) (string, error)
	HelperHostPort(ctx context.Context, id, port string) (int, error)
	RemoveHelper(ctx context.Context, id string)
	InternalContainers(ctx context.Context) ([]string, error)
	HelperLogs(ctx context.Context, id string) (io.ReadCloser, error)
	ImageSize(ctx context.Context, ref string) (int64, bool)
	RemoveImageAPI(ctx context.Context, ref string, force bool) error
	// ContainersFilteredAPI lists the containers the engine's filters keep (label, network…).
	ContainersFilteredAPI(ctx context.Context, withSize bool, filters map[string][]string) ([]docker.Container, error)
	// ImageRepoDigests are the digests the image was pulled by (none: loaded from a file without
	// them, or built here).
	ImageRepoDigests(ctx context.Context, ref string) ([]string, error)
	// RegistryDigest is the tag's digest in its registry now, asked by the engine (its network and
	// credentials), without pulling anything.
	RegistryDigest(ctx context.Context, ref string) (string, error)
	// ImageTag names the image src as ref too.
	ImageTag(ctx context.Context, src, ref string) error
}

// Session phases, as the panel shows them.
const (
	PhasePreparing = "preparing" // inspecting the service, finding its network
	PhaseImage     = "image"     // loading the tool's image from its archive
	PhaseStarting  = "starting"  // the tool's container starting
	PhaseWaiting   = "waiting"   // waiting for the tool to answer
	PhaseReady     = "ready"     // URL is set: the panel shows it
	PhaseLogin     = "login"     // the tool needs a login the developer gives (Open again with it)
	PhaseError     = "error"
	PhaseClosed    = "closed"
)

// SessionInfo is a session as the window sees it (explorer:status events, OpenExplorer).
type SessionInfo struct {
	ID       string `json:"id"`
	Type     string `json:"type"`     // postgres, redis, kafka
	Tool     string `json:"tool"`     // datacc, Redpanda Console
	Image    string `json:"image"`    // the tool's image
	Target   string `json:"target"`   // the service's container name
	TargetID string `json:"targetId"` // and id
	Phase    string `json:"phase"`
	Text     string `json:"text"`
	URL      string `json:"url,omitempty"` // once ready: the iframe's address
	Error    string `json:"error,omitempty"`
	// PhaseLogin: the mechanisms the service offers (Kafka SASL), where known.
	Mechanisms []string `json:"mechanisms,omitempty"`
	// Companions are the workspace's other services the tool opens too (Companioner), by name.
	Companions []string `json:"companions,omitempty"`
}

// session is an open explorer: the tool's container and its place behind the proxy.
type session struct {
	info     SessionInfo
	segment  string // the path segment: id.MAC(token, id)
	basePath string // /api/explorer-proxy/<segment>
	cancel   context.CancelFunc
	helper   string // the tool's container
	eng      Engine // the engine it runs on (another may be chosen meanwhile)
	upstream *url.URL
	jar      http.CookieJar
	strip    bool      // the tool serves at its root: the base path is taken off its requests
	auth     [2]string // header, token (TokenAuther): added to each request to the tool
	proxy    http.Handler
}

// Manager opens and closes the explorers, runs the proxy they are shown through, and cleans up the
// tools' containers.
type Manager struct {
	// Engine is the engine to run the tools on: an error where it cannot (none, or not on this
	// computer, whose loopback the tools' ports are published on).
	Engine func() (Engine, error)
	// Dirs are the folders an archive's relative path is looked up in, in order (DefaultDirs).
	Dirs []string
	// OnStatus is told of each change of a session.
	OnStatus func(SessionInfo)
	// OnPull is told how a pull of a tool's image goes: where from, how far (the Tools screen).
	OnPull func(PullStatus)
	// LoggedIn are the registries `docker login` signed in to, other than Docker Hub
	// (docker.LoggedInRegistries): the tools' images are pulled through them, never from Docker Hub
	// itself, where there is one.
	LoggedIn func() []string

	providers []ExplorerProvider
	token     []byte // 32 random bytes, made at start: the proxy's secret
	tokenHex  string

	mu       sync.Mutex
	sessions map[string]*session // by id
	proxy    *proxyServer
	loading  map[string]*sync.Mutex // image -> its load, one at a time
	resolved map[string]string      // image -> the tag loaded in its place (an archive of another tag)
	registry string                 // the registry (and path) the tools are pulled through, chosen
}

// NewManager makes a Manager with the providers given (Providers() where none) and a fresh
// session token from crypto/rand.
func NewManager(engine func() (Engine, error), providers ...ExplorerProvider) (*Manager, error) {
	if len(providers) == 0 {
		providers = Providers()
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("session token: %w", err)
	}
	return &Manager{
		Engine:    engine,
		Dirs:      DefaultDirs(),
		providers: providers,
		token:     token,
		tokenHex:  hex.EncodeToString(token),
		sessions:  map[string]*session{},
		loading:   map[string]*sync.Mutex{},
		resolved:  map[string]string{},
		LoggedIn:  docker.LoggedInRegistries,
	}, nil
}

// DefaultDirs: RIHTIM_TOOLS_DIR's parent where it is set, the executable's folder (and a macOS
// bundle's Resources), then the working folder.
func DefaultDirs() []string {
	var dirs []string
	if d := strings.TrimSpace(os.Getenv("RIHTIM_TOOLS_DIR")); d != "" {
		dirs = append(dirs, filepath.Dir(filepath.Clean(d)))
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dir := filepath.Dir(exe)
		dirs = append(dirs, dir, filepath.Join(dir, "..", "Resources"))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	return dirs
}

// Detect names the explorer of a listed container ("": none): docker.SetExplorerDetector.
func (m *Manager) Detect(c docker.Container) string {
	return DetectType(m.providers, TargetOfListed(c))
}

func toolName(p ExplorerProvider) string {
	image, _ := p.ImageSpec()
	switch {
	case strings.Contains(image, "datacc"):
		return "datacc"
	case image == agentImage:
		return "Rihtim Kafka"
	case strings.Contains(image, "console"):
		return "Redpanda Console"
	}
	return image
}

// Open starts an explorer for a running container: it returns at once, the session preparing; its
// progress, then its URL (or what went wrong), come through OnStatus.
// login, where given, is one the developer typed (after a PhaseLogin).
func (m *Manager) Open(ctx context.Context, containerID string, login *Login) (SessionInfo, error) {
	return m.open(ctx, containerID, login, false)
}

func (m *Manager) OpenKafka(ctx context.Context, containerID string, login *Login) (SessionInfo, error) {
	return m.open(ctx, containerID, login, true)
}

func (m *Manager) open(ctx context.Context, containerID string, login *Login, native bool) (SessionInfo, error) {
	eng, err := m.Engine()
	if err != nil {
		return SessionInfo{}, err
	}
	if native && containerID == "" {
		if login == nil || login.Bootstrap == "" {
			return SessionInfo{}, errors.New("bootstrap address required")
		}
		target := Target{Name: login.Bootstrap, ID: "external-" + randomHex(12)}
		network := strings.TrimSpace(login.Network)
		if network == "" {
			network = "bridge"
		}
		if strings.ContainsAny(network, "/:") || network == "host" || network == "none" {
			return SessionInfo{}, errors.New("select a Docker bridge network")
		}
		return m.startSession(eng, agentProvider{login: login}, target, network)
	}
	target, err := eng.ContainerDetailsAPI(ctx, containerID)
	if err != nil {
		return SessionInfo{}, err
	}
	if !target.Running {
		return SessionInfo{}, fmt.Errorf("%s is not running", target.Name)
	}
	p := detect(m.providers, target)
	if p == nil {
		return SessionInfo{}, fmt.Errorf("%s runs no service Rıhtım has an explorer for", target.Name)
	}
	if native {
		if p.Type() != "kafka" {
			return SessionInfo{}, errors.New("select a Kafka container")
		}
		p = agentProvider{}
	}
	if lt, ok := p.(LoginTaker); ok && login != nil {
		p = lt.WithLogin(*login)
	}
	network, err := pickNetwork(target)
	if err != nil {
		return SessionInfo{}, err
	}
	return m.startSession(eng, p, target, network)
}
func (m *Manager) startSession(eng Engine, p ExplorerProvider, target Target, network string) (SessionInfo, error) {
	if _, err := m.ensureProxy(); err != nil {
		return SessionInfo{}, err
	}
	id := randomHex(12)
	segment := id + "." + m.mac(id)
	s := &session{
		info: SessionInfo{
			ID: id, Type: p.Type(), Tool: toolName(p), Image: imageOf(p), Target: target.Name, TargetID: target.ID,
			Phase: PhasePreparing, Text: "Preparing the UI…",
		},
		segment:  segment,
		basePath: proxyPrefix + segment,
		eng:      eng,
	}
	s.jar, _ = cookiejar.New(nil)
	_, pathed := p.(BasePather)
	s.strip = !pathed
	runCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	m.mu.Lock()
	m.sessions[id] = s
	info := s.info
	m.mu.Unlock()
	m.emit(s)
	go m.prepare(runCtx, eng, p, s, target, network)
	return info, nil
}

// prepare loads the tool's image where the engine has not got it, starts the tool on the target's
// network and waits for it to answer.
func (m *Manager) prepare(ctx context.Context, eng Engine, p ExplorerProvider, s *session, target Target, network string) {
	fail := func(err error) {
		if ctx.Err() != nil {
			return // closed meanwhile
		}
		m.mu.Lock()
		helper := s.helper
		s.helper = ""
		var need *LoginNeeded
		if errors.As(err, &need) {
			// Not an error: the panel asks for the login.
			s.info.Phase, s.info.Error, s.info.Text, s.info.Mechanisms = PhaseLogin, "", need.Reason, need.Mechanisms
		} else {
			s.info.Phase, s.info.Error, s.info.Text = PhaseError, err.Error(), "The UI could not be opened"
		}
		m.mu.Unlock()
		if helper != "" {
			eng.RemoveHelper(context.Background(), helper)
		}
		m.emit(s)
	}
	image, err := m.ensureImage(ctx, eng, p, s)
	if err != nil {
		fail(err)
		return
	}
	cfg, err := p.BuildContainerConfig(target, network)
	if err != nil {
		fail(err)
		return
	}
	env := append([]string{}, cfg.Env...)
	if c, ok := p.(Companioner); ok {
		more, names := m.companions(ctx, eng, p, c, target, network)
		env = append(env, more...)
		m.mu.Lock()
		s.info.Companions = names
		m.mu.Unlock()
	}
	if bp, ok := p.(BasePather); ok {
		env = append(env, bp.BasePathEnv(s.basePath)...)
	}
	if ta, ok := p.(TokenAuther); ok {
		token := randomHex(24)
		more, header := ta.AuthToken(token)
		env = append(env, more...)
		s.auth = [2]string{header, token}
	}
	m.setPhase(s, PhaseStarting, "Starting "+toolName(p)+"…")
	spec := docker.HelperSpec{
		Name:    "rihtim-explorer-" + p.Type() + "-" + s.info.ID,
		Image:   image,
		Env:     env,
		Cmd:     cfg.Cmd,
		Network: network,
		Port:    p.InternalPort(),
		Labels: map[string]string{
			"com.rihtim.explorer.type":   p.Type(),
			"com.rihtim.explorer.target": target.ID,
			ownerLabel:                   thisOwner(),
		},
	}
	if imageOf(p) == agentImage {
		spec.Memory = 256 << 20
		spec.NanoCPUs = 1_000_000_000
	}
	helper, err := eng.RunHelper(ctx, spec)
	if err != nil {
		fail(fmt.Errorf("start %s: %w", toolName(p), err))
		return
	}
	logs := &logTail{}
	if rc, err := eng.HelperLogs(ctx, helper); err == nil {
		go func() { defer rc.Close(); _, _ = io.Copy(logs, rc) }()
	}
	// What it said before it stopped: a refused login asks for another one; anything else is
	// told with its last lines.
	explain := func(err error) error {
		out := logs.String()
		low := strings.ToLower(out)
		if _, ok := p.(LoginTaker); ok && (strings.Contains(low, "sasl_authentication_failed") || strings.Contains(low, "authentication failed")) {
			return &LoginNeeded{Reason: "The broker refused the login: invalid username or password."}
		}
		if last := lastLines(out, 6); last != "" {
			return fmt.Errorf("%w\n\n%s", err, last)
		}
		return err
	}
	m.mu.Lock()
	s.helper = helper
	closed := ctx.Err() != nil
	m.mu.Unlock()
	if closed {
		eng.RemoveHelper(context.Background(), helper)
		return
	}
	hostPort, err := eng.HelperHostPort(ctx, helper, p.InternalPort())
	if err != nil {
		fail(err)
		return
	}
	upstream := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(hostPort)}
	m.setPhase(s, PhaseWaiting, "Waiting for "+toolName(p)+" to answer…")
	toolBase := upstream.String() + s.toolPath()
	if err := waitReady(ctx, eng, helper, toolBase+"/", 2*time.Minute); err != nil {
		fail(explain(fmt.Errorf("%s did not answer: %w", toolName(p), err)))
		return
	}
	if imageOf(p) == agentImage {
		if err := verifyAgent(ctx, toolBase, s.auth); err != nil {
			if ap, ok := p.(agentProvider); ok && ap.login != nil && (ap.login.Bootstrap != "" || ap.login.TLSPort != "" || ap.login.Registry != "") {
				err = fmt.Errorf("check the connection settings: %v", err)
			}
			fail(err)
			return
		}
	}
	if v, ok := p.(Verifier); ok {
		m.setPhase(s, PhaseWaiting, "Connecting to "+target.Name+"…")
		if err := v.Verify(ctx, &http.Client{Timeout: 10 * time.Second}, toolBase); err != nil {
			fail(explain(err))
			return
		}
	}
	m.mu.Lock()
	if ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	s.upstream = upstream
	s.proxy = newReverseProxy(s)
	s.info.Phase, s.info.Text = PhaseReady, ""
	s.info.URL = fmt.Sprintf("http://127.0.0.1:%d%s/?%s=%s", m.proxy.port, s.basePath, tokenParam, m.tokenHex)
	m.mu.Unlock()
	m.emit(s)
}

// companions are the connections of the target's workspace's other services the tool opens too:
// the running containers of its compose project (else of its network, but the default bridge),
// on the tool's network, one of each kind the provider takes but its own, the first by name.
// Nothing found, or the engine not answering, is no error: the tool opens the target alone.
func (m *Manager) companions(ctx context.Context, eng Engine, p ExplorerProvider, c Companioner, target Target, network string) ([]string, []string) {
	var filters map[string][]string
	if proj := target.Labels["com.docker.compose.project"]; proj != "" {
		filters = map[string][]string{"label": {"com.docker.compose.project=" + proj}}
	} else if network != "bridge" {
		filters = map[string][]string{"network": {network}}
	} else {
		return nil, nil
	}
	list, err := eng.ContainersFilteredAPI(ctx, false, filters)
	if err != nil {
		return nil, nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	var env, names []string
	taken := map[string]bool{p.Type(): true}
	for _, ct := range list {
		if ct.ID == target.ID || ct.State != "running" {
			continue
		}
		kind := DetectType(m.providers, TargetOfListed(ct))
		if kind == "" || taken[kind] {
			continue
		}
		details, err := eng.ContainerDetailsAPI(ctx, ct.ID)
		if err != nil || !details.Running {
			continue
		}
		if _, on := details.Networks[network]; !on {
			continue
		}
		// The listed container told its image and ports; its environment may say otherwise.
		if DetectType(m.providers, details) != kind {
			continue
		}
		more, ok := c.CompanionEnv(kind, details, network)
		if !ok {
			continue
		}
		taken[kind] = true
		env = append(env, more...)
		names = append(names, details.Name)
	}
	return env, names
}

// toolPath is where the tool serves its UI: under the base path, or at its root (strip).
func (s *session) toolPath() string {
	if s.strip {
		return ""
	}
	return s.basePath
}

// ensureImage makes sure the engine has the tool's image: loaded from its archive, as it is read,
// the first time; pulled only where there is no archive (an engine that is online).
func (m *Manager) ensureImage(ctx context.Context, eng Engine, p ExplorerProvider, s *session) (string, error) {
	image, archive := p.ImageSpec()
	m.mu.Lock()
	lock := m.loading[image]
	if lock == nil {
		lock = &sync.Mutex{}
		m.loading[image] = lock
	}
	m.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	if image == agentImage {
		path := m.archive(archive)
		ref, err := bundledAgent(path)
		if err != nil {
			return "", err
		}
		if !eng.ImageExists(ctx, ref) {
			m.setPhase(s, PhaseImage, "Loading Kafka agent…")
			if _, err := loadArchive(ctx, eng, path); err != nil {
				return "", err
			}
			if !eng.ImageExists(ctx, ref) {
				return "", errors.New("unexpected Kafka agent archive version")
			}
		}
		return ref, nil
	}
	if eng.ImageExists(ctx, image) {
		return image, nil
	}
	m.mu.Lock()
	other := m.resolved[image]
	m.mu.Unlock()
	if other != "" && eng.ImageExists(ctx, other) {
		return other, nil
	}
	path := m.archive(archive)
	if path == "" {
		m.setPhase(s, PhaseImage, "No image archive found, pulling "+image+"…")
		err := m.pull(ctx, eng, image, func(st PullStatus) {
			m.setPhase(s, PhaseImage, st.Text)
		})
		if err != nil {
			return "", fmt.Errorf("the engine has no %s and %s was not found next to Rıhtım (offline install: put it there): %w", image, archive, err)
		}
		return image, nil
	}
	m.setPhase(s, PhaseImage, "Loading "+image+" from "+filepath.Base(path)+"…")
	loaded, err := loadArchive(ctx, eng, path)
	if err != nil {
		return "", fmt.Errorf("load %s: %w", path, err)
	}
	if eng.ImageExists(ctx, image) {
		return image, nil
	}
	return m.resolveLoaded(image, path, loaded)
}

// resolveLoaded: the image just loaded, or another tag of it (kept for the next times).
func (m *Manager) resolveLoaded(image, path string, loaded []string) (string, error) {
	return m.resolveLoadedOn(nil, image, path, loaded)
}

// resolveLoadedOn is resolveLoaded where another tag of the image loaded is named as the image too
// on eng (a newer version from a file: datacc:0.6.0 for datacc:latest), so that it is the one run
// from now on; kept as the other tag where it cannot be.
func (m *Manager) resolveLoadedOn(eng Engine, image, path string, loaded []string) (string, error) {
	repo := image[:strings.LastIndex(image, ":")]
	for _, ref := range loaded {
		if ref == image {
			return ref, nil
		}
	}
	for _, ref := range loaded {
		if strings.HasPrefix(ref, repo+":") {
			if eng != nil && eng.ImageTag(context.Background(), ref, image) == nil {
				m.mu.Lock()
				delete(m.resolved, image)
				m.mu.Unlock()
				return image, nil
			}
			m.mu.Lock()
			m.resolved[image] = ref
			m.mu.Unlock()
			return ref, nil
		}
	}
	return "", fmt.Errorf("%s holds %v, not %s", path, loaded, image)
}

// loadArchive streams an archive to the engine: a .tar.gz is unpacked on the way (gzip stream), so
// that neither the archive nor the image is ever held in memory.
func loadArchive(ctx context.Context, eng Engine, path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".tgz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}
	return eng.ImageLoad(ctx, r)
}

// archive is the archive's path where it is there ("": nowhere).
func (m *Manager) archive(rel string) string {
	if filepath.IsAbs(rel) {
		if fileExists(rel) {
			return rel
		}
		return ""
	}
	if d := strings.TrimSpace(os.Getenv("RIHTIM_TOOLS_DIR")); d != "" {
		if p := filepath.Join(d, filepath.Base(rel)); fileExists(p) {
			return p
		}
	}
	for _, dir := range m.Dirs {
		if p := filepath.Join(dir, rel); fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// waitReady asks the tool for its page until it answers (any answer but a 5xx), its container has
// gone (it failed and was removed), or the time is up.
func waitReady(ctx context.Context, eng Engine, helper, u string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; ; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if resp, err := client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
		}
		if i%8 == 7 {
			if _, err := eng.ContainerDetailsAPI(ctx, helper); err != nil && ctx.Err() == nil {
				return errors.New("its container stopped")
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("no answer in %s", timeout)
			}
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Close ends a session: its tool's container is stopped and removed, its place behind the proxy
// gone.
func (m *Manager) Close(id string) {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	var helper string
	if s != nil {
		s.cancel()
		helper = s.helper
		s.helper = ""
		s.info.Phase, s.info.URL = PhaseClosed, ""
	}
	m.mu.Unlock()
	if s == nil {
		return
	}
	if helper != "" {
		s.eng.RemoveHelper(context.Background(), helper)
	}
	m.emit(s)
}

// CloseAll ends every session (the app closing, or another engine chosen).
func (m *Manager) CloseAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) { defer wg.Done(); m.Close(id) }(id)
	}
	wg.Wait()
}

// Shutdown ends every session and stops the proxy.
func (m *Manager) Shutdown() {
	m.CloseAll()
	m.mu.Lock()
	p := m.proxy
	m.proxy = nil
	m.mu.Unlock()
	if p != nil {
		p.close()
	}
}

// CleanupOrphans removes the internal containers (InternalLabel) a run that crashed left behind,
// keeping this run's own and those of another Rıhtım still running.
func (m *Manager) CleanupOrphans(ctx context.Context) (int, error) {
	eng, err := m.Engine()
	if err != nil {
		return 0, err
	}
	ids, err := eng.InternalContainers(ctx)
	if err != nil {
		return 0, err
	}
	ours, err := othersTools(ctx, eng)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	for _, s := range m.sessions {
		if s.helper != "" {
			ours[s.helper] = true
		}
	}
	m.mu.Unlock()
	n := 0
	for _, id := range ids {
		if !ours[id] {
			eng.RemoveHelper(ctx, id)
			n++
		}
	}
	return n, nil
}

// Sessions are the open sessions.
func (m *Manager) Sessions() []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.info)
	}
	return out
}

func (m *Manager) setPhase(s *session, phase, text string) {
	m.mu.Lock()
	s.info.Phase, s.info.Text = phase, text
	m.mu.Unlock()
	m.emit(s)
}

func (m *Manager) emit(s *session) {
	m.mu.Lock()
	info := s.info
	m.mu.Unlock()
	if m.OnStatus != nil {
		m.OnStatus(info)
	}
}

// mac is the session id's MAC under the token: the session's path carries it, so that each request
// is checked against the token even where the window cannot keep the proxy's cookie.
func (m *Manager) mac(id string) string {
	h := hmac.New(sha256.New, m.token)
	h.Write([]byte(id))
	return hex.EncodeToString(h.Sum(nil))
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on the systems Rıhtım runs on
	}
	return hex.EncodeToString(b)
}

// logTail keeps the last 16 KiB written to it.
type logTail struct {
	mu  sync.Mutex
	buf []byte
}

func (l *logTail) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if over := len(l.buf) - 16<<10; over > 0 {
		l.buf = l.buf[over:]
	}
	return len(p), nil
}

func (l *logTail) String() string {
	// Its last lines may still be on their way when the container stopped.
	time.Sleep(200 * time.Millisecond)
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.buf)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// --- the tools' images: prepared ahead of time (the Tools screen) -----------------------------------

// ToolImage is a tool's image and where it stands.
type ToolImage struct {
	Tool      string   `json:"tool"`  // datacc
	Image     string   `json:"image"` // getccapps/datacc:latest
	For       []string `json:"for"`   // postgres, redis
	Installed bool     `json:"installed"`
	Ref       string   `json:"ref"`               // the tag the engine has it under (another tag's archive)
	Size      int64    `json:"size"`              // bytes, where installed
	Archive   string   `json:"archive,omitempty"` // the archive next to Rıhtım, where there is one
	Expected  string   `json:"expected"`          // where that archive is looked for
}

// ToolImages are the tools' images, one each, and whether the engine has them.
func (m *Manager) ToolImages(ctx context.Context) ([]ToolImage, error) {
	eng, err := m.Engine()
	if err != nil {
		return nil, err
	}
	var out []ToolImage
	idx := map[string]int{}
	for _, p := range m.providers {
		image, archive := p.ImageSpec()
		if i, ok := idx[image]; ok {
			out[i].For = append(out[i].For, p.Type())
			continue
		}
		t := ToolImage{Tool: toolName(p), Image: image, For: []string{p.Type()}, Ref: image, Archive: m.archive(archive), Expected: archive}
		m.mu.Lock()
		other := m.resolved[image]
		m.mu.Unlock()
		if size, ok := eng.ImageSize(ctx, image); ok {
			t.Installed, t.Size = true, size
		} else if size, ok := eng.ImageSize(ctx, other); other != "" && ok {
			t.Installed, t.Size, t.Ref = true, size, other
		}
		idx[image] = len(out)
		out = append(out, t)
	}
	return out, nil
}

func (m *Manager) toolImage(image string) error {
	for _, p := range m.providers {
		if i, _ := p.ImageSpec(); i == image {
			return nil
		}
	}
	return fmt.Errorf("%s is not a tool's image", image)
}

// LoadImageFile loads a tool's image from an archive the developer chose (docker save's .tar, or
// .tar.gz), streamed into the engine.
func (m *Manager) LoadImageFile(ctx context.Context, image, path string) (string, error) {
	if err := m.toolImage(image); err != nil {
		return "", err
	}
	eng, err := m.Engine()
	if err != nil {
		return "", err
	}
	loaded, err := loadArchive(ctx, eng, path)
	if err != nil {
		return "", fmt.Errorf("load %s: %w", filepath.Base(path), err)
	}
	return m.resolveLoadedOn(eng, image, path, loaded)
}

// PullImage downloads a tool's image from its registry (an engine that is online): its newest
// version under its tag, where the engine has an older one.
func (m *Manager) PullImage(ctx context.Context, image string) error {
	if err := m.toolImage(image); err != nil {
		return err
	}
	eng, err := m.Engine()
	if err != nil {
		return err
	}
	return m.pull(ctx, eng, image, nil)
}

// RemoveImage removes a tool's image from the engine (it is loaded again when next needed).
func (m *Manager) RemoveImage(ctx context.Context, image string) error {
	if err := m.toolImage(image); err != nil {
		return err
	}
	eng, err := m.Engine()
	if err != nil {
		return err
	}
	m.mu.Lock()
	other := m.resolved[image]
	delete(m.resolved, image)
	m.mu.Unlock()
	if other != "" {
		_ = eng.RemoveImageAPI(ctx, other, false)
	}
	if err := eng.RemoveImageAPI(ctx, image, false); err != nil && other == "" {
		return err
	}
	return nil
}

func imageOf(p ExplorerProvider) string {
	image, _ := p.ImageSpec()
	return image
}

// ToolUpdate tells whether the registry has a newer image of a tool than the engine's.
type ToolUpdate struct {
	Image    string `json:"image"`
	Registry string `json:"registry,omitempty"` // the registry asked ("docker.io": Docker Hub)
	Local    string `json:"local,omitempty"`    // the digest the engine's image was pulled by
	Remote   string `json:"remote,omitempty"`   // the tag's digest in the registry now
	Newer    bool   `json:"newer"`
	// Unknown: the engine's image has no digest to compare with (loaded from a file that kept
	// none): it may be older or not.
	Unknown bool   `json:"unknown,omitempty"`
	Error   string `json:"error,omitempty"` // the registry could not be asked (offline)
}

// CheckUpdates asks the registry, for each tool's image the engine has, whether a newer one is
// there under its tag. Offline, each says so in its Error: nothing fails.
func (m *Manager) CheckUpdates(ctx context.Context) ([]ToolUpdate, error) {
	eng, err := m.Engine()
	if err != nil {
		return nil, err
	}
	var out []ToolUpdate
	seen := map[string]bool{}
	for _, p := range m.providers {
		image, _ := p.ImageSpec()
		if seen[image] {
			continue
		}
		seen[image] = true
		ref := image
		m.mu.Lock()
		other := m.resolved[image]
		m.mu.Unlock()
		if !eng.ImageExists(ctx, image) {
			if other == "" || !eng.ImageExists(ctx, other) {
				continue // not installed: Download gets the newest anyway
			}
			ref = other
		}
		local, err := eng.ImageRepoDigests(ctx, ref)
		if err != nil {
			out = append(out, ToolUpdate{Image: image, Error: err.Error()})
			continue
		}
		u := ToolUpdate{Image: image}
		for _, reg := range m.Sources().From {
			remote, err := eng.RegistryDigest(ctx, sourceRef(reg, image))
			u = compareDigests(image, local, remote, err)
			u.Registry = reg
			if err == nil {
				break
			}
		}
		out = append(out, u)
	}
	return out, nil
}

// compareDigests: the image is up to date where one of its digests is the registry's.
func compareDigests(image string, local []string, remote string, remoteErr error) ToolUpdate {
	u := ToolUpdate{Image: image}
	for _, d := range local {
		if _, digest, ok := strings.Cut(d, "@"); ok && u.Local == "" {
			u.Local = digest
		}
	}
	if remoteErr != nil {
		u.Error = firstLine(remoteErr.Error())
		return u
	}
	u.Remote = remote
	if len(local) == 0 {
		u.Unknown = true
		return u
	}
	u.Newer = true
	for _, d := range local {
		if strings.HasSuffix(d, "@"+remote) {
			u.Newer = false
		}
	}
	return u
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// --- where the tools' images are pulled from ---------------------------------------------------------

// PullSources are where the tools' images are pulled from: the registry chosen, else those
// `docker login` signed in to, tried in order, else Docker Hub.
type PullSources struct {
	Chosen   string   `json:"chosen,omitempty"`   // chosen on the Tools screen (host[:port][/path])
	LoggedIn []string `json:"loggedIn,omitempty"` // signed in to with docker login
	From     []string `json:"from"`               // what a pull tries, in order ("docker.io": Docker Hub)
}

// PullStatus is how a pull of a tool's image goes.
type PullStatus struct {
	Image    string `json:"image"`  // the tool's image (getccapps/datacc:latest)
	Source   string `json:"source"` // what is pulled (nexus:8082/getccapps/datacc:latest)
	Registry string `json:"registry"`
	LoggedIn bool   `json:"loggedIn"` // with a docker login of that registry
	Phase    string `json:"phase"`    // pulling, done, error
	docker.PullProgress
	Text  string `json:"text"`
	Error string `json:"error,omitempty"`
}

// SetRegistry chooses the registry the tools' images are pulled through ("": the ones docker
// login signed in to, else Docker Hub). It may carry a path: nexus.corp/dockerhub.
func (m *Manager) SetRegistry(registry string) {
	r := strings.TrimSpace(registry)
	r = strings.TrimPrefix(strings.TrimPrefix(r, "https://"), "http://")
	m.mu.Lock()
	m.registry = strings.TrimRight(r, "/")
	m.mu.Unlock()
}

// Sources are where a pull of a tool's image goes, in order.
func (m *Manager) Sources() PullSources {
	m.mu.Lock()
	chosen := m.registry
	m.mu.Unlock()
	var logged []string
	if m.LoggedIn != nil {
		logged = m.LoggedIn()
	}
	ps := PullSources{Chosen: chosen, LoggedIn: logged}
	switch {
	case chosen != "":
		ps.From = []string{chosen}
	case len(logged) > 0:
		ps.From = logged
	default:
		ps.From = []string{"docker.io"}
	}
	return ps
}

// sourceRef is the image as a registry serves it: nexus:8082 + getccapps/datacc:latest.
func sourceRef(registry, image string) string {
	if registry == "" || docker.IsDockerHub(registry) {
		return image
	}
	return registry + "/" + image
}

// pull pulls a tool's image through its sources, the first that has it, and names it as the image
// (so it is what is run). It never falls back to Docker Hub where a registry is chosen or logged in to.
func (m *Manager) pull(ctx context.Context, eng Engine, image string, report func(PullStatus)) error {
	src := m.Sources()
	logged := map[string]bool{}
	for _, r := range src.LoggedIn {
		logged[r] = true
	}
	tell := func(st PullStatus) {
		st.Text = pullText(st)
		if report != nil {
			report(st)
		}
		if m.OnPull != nil {
			m.OnPull(st)
		}
	}
	var errs []string
	for _, reg := range src.From {
		ref := sourceRef(reg, image)
		host, _, _ := strings.Cut(reg, "/")
		base := PullStatus{Image: image, Source: ref, Registry: reg, LoggedIn: logged[host]}
		st := base
		st.Phase = "pulling"
		tell(st)
		err := eng.ImagePull(ctx, ref, func(p docker.PullProgress) {
			st := base
			st.Phase, st.PullProgress = "pulling", p
			tell(st)
		})
		if err == nil && ref != image {
			if terr := eng.ImageTag(ctx, ref, image); terr != nil {
				err = fmt.Errorf("tag %s as %s: %w", ref, image, terr)
			}
		}
		if err == nil {
			m.mu.Lock()
			delete(m.resolved, image)
			m.mu.Unlock()
			st := base
			st.Phase = "done"
			tell(st)
			return nil
		}
		errs = append(errs, err.Error())
		st = base
		st.Phase, st.Error = "error", err.Error()
		tell(st)
	}
	return errors.New(strings.Join(errs, "; "))
}

// pullText says a pull's status in a line.
func pullText(st PullStatus) string {
	from := st.Registry
	if docker.IsDockerHub(from) {
		from = "Docker Hub"
	}
	switch st.Phase {
	case "done":
		return "Pulled " + st.Source
	case "error":
		return "Could not pull from " + from + ": " + st.Error
	}
	t := "Pulling " + st.Source
	if st.Layers > 0 {
		t += fmt.Sprintf(" · %d/%d layers", st.Done, st.Layers)
	}
	if st.Total > 0 {
		t += fmt.Sprintf(" · %s / %s", mb(st.Current), mb(st.Total))
	}
	return t + "…"
}

func mb(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }
