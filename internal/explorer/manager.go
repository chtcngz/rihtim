package explorer

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/pull"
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
	// ImageTags are the repository's tags the engine has, as "repo:tag".
	ImageTags(ctx context.Context, repo string) ([]string, error)
	RemoveImageAPI(ctx context.Context, ref string, force bool) error
	// ContainersFilteredAPI lists the containers the engine's filters keep (label, network…).
	ContainersFilteredAPI(ctx context.Context, withSize bool, filters map[string][]string) ([]docker.Container, error)
	// RegistryDigest is the tag's digest in its registry now, asked by the engine (its network and
	// credentials), without pulling anything.
	RegistryDigest(ctx context.Context, ref string) (string, error)
	// ReadTextAPI is a text file of a container, of at most max bytes.
	ReadTextAPI(ctx context.Context, id, path string, max int64) (string, error)
	// FindFilesAPI are a container's files of that ending, in the folders.
	FindFilesAPI(ctx context.Context, id, ending string, folders []string) []string
	// ExecOutputAPI is what a command run in a container prints.
	ExecOutputAPI(ctx context.Context, id string, cmd, env []string) (string, error)
	// ImageTag names the image src as ref too.
	ImageTag(ctx context.Context, src, ref string) error
	// ImageInfoAPI is an image's id, version, names and digests.
	ImageInfoAPI(ctx context.Context, ref string) (docker.ImageInfo, error)
	// SaveImages writes images into one archive (docker save).
	SaveImages(ctx context.Context, refs []string, to string, as docker.Compression, progress func(int64)) error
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
	Type     string `json:"type"`     // postgres, redis, kafka, nats, http
	Tool     string `json:"tool"`     // datacc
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
	auth     [2]string // header, token (TokenAuther): added to each request to the tool
	proxy    http.Handler
	starts   int    // of the tool, by prepare alone: one for each login tried
	target   Target // the service, and the network the tool reaches it on; no ID until it was inspected
	network  string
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
	// Pulls pulls the tools' images: through the registries docker login signed in to, or the
	// developer's rules (Settings → Registries), the same way as every other pull.
	Pulls *pull.Service
	// KeepDir is Rıhtım's own folder for the datacc last updated to or chosen (datacc_versions.go);
	// "" keeps none.
	KeepDir string
	// CredsRoots are the open workspace's folders, where a NATS' .creds file may be.
	CredsRoots func() []string
	// OnSave saves a file a tool's page gives (proxy.go): it asks the developer where. ErrNotSaved: they
	// chose nowhere.
	OnSave func(name string, file io.Reader) error

	providers []ExplorerProvider
	relay     fs.FS // holds the chaos tests' relay (relayArchive)
	datacc    fs.FS // holds datacc's (dataccEmbedded)
	tags      func(ctx context.Context, ref string) (docker.Tags, error)
	now       func() time.Time
	token     []byte // 32 random bytes, made at start: the proxy's secret
	tokenHex  string
	refusals  Refusals

	mu       sync.Mutex
	sessions map[string]*session // by id
	proxy    *proxyServer
	loading  map[string]*sync.Mutex // image -> its load, one at a time
	resolved map[string]string      // image -> the tag loaded in its place (an archive of another tag)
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
	pulls, _ := pull.New("") // in memory: the app gives its own, with the settings file
	return &Manager{
		Engine:    engine,
		Pulls:     pulls,
		Dirs:      DefaultDirs(),
		providers: providers,
		relay:     relayFiles,
		datacc:    dataccFiles,
		tags:      docker.ImageTags,
		now:       time.Now,
		token:     token,
		tokenHex:  hex.EncodeToString(token),
		sessions:  map[string]*session{},
		loading:   map[string]*sync.Mutex{},
		resolved:  map[string]string{},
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
	t := TargetOfListed(c)
	return DetectType(m.providers, t)
}

func toolName(p ExplorerProvider) string {
	image, _ := p.ImageSpec()
	if strings.Contains(image, "datacc") {
		return "datacc"
	}
	return image
}

// Open starts an explorer for a running container: it returns at once, the session preparing; its
// progress, then its URL (or what went wrong), come through OnStatus.
// login, where given, is one the developer typed (after a PhaseLogin).
func (m *Manager) Open(ctx context.Context, containerID string, login *Login) (SessionInfo, error) {
	eng, err := m.Engine()
	if err != nil {
		return SessionInfo{}, err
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
	if lt, ok := p.(LoginTaker); ok && login != nil {
		p = lt.WithLogin(*login)
	}
	network, err := pickNetwork(target)
	if err != nil {
		return SessionInfo{}, err
	}
	return m.startSession(eng, p, target, network)
}

// externalTarget starts the id of a target that is no container of this Docker (OpenKafka).
const externalTarget = "external-"

// OpenKafka is Open for a Kafka, with the connection settings the developer chose; with no
// container, for the brokers at login's addresses (outside this Docker).
func (m *Manager) OpenKafka(ctx context.Context, containerID string, login *Login) (SessionInfo, error) {
	if containerID != "" {
		return m.Open(ctx, containerID, login)
	}
	if login == nil || login.Bootstrap == "" {
		return SessionInfo{}, errors.New("bootstrap address required")
	}
	network := strings.TrimSpace(login.Network)
	if network == "" {
		network = "bridge"
	}
	if strings.ContainsAny(network, "/:") || network == "host" || network == "none" {
		return SessionInfo{}, errors.New("select a Docker bridge network")
	}
	eng, err := m.Engine()
	if err != nil {
		return SessionInfo{}, err
	}
	target := Target{Name: login.Bootstrap, ID: externalTarget + randomHex(12)}
	return m.startSession(eng, kafkaProvider{login: login}, target, network)
}

// plainTool is datacc with no service given: its own form asks for one, or its API client opens.
type plainTool struct {
	dataccBase
	kind string
}

func (p plainTool) Type() string     { return p.kind }
func (plainTool) Detect(Target) bool { return false }
func (p plainTool) BuildContainerConfig(Target, string) (*ContainerConfig, error) {
	return &ContainerConfig{Image: dataccImage, Env: []string{startWith(p.kind)}}, nil
}

// CompanionEnv: it goes with no workspace.
func (plainTool) CompanionEnv(string, Target, string) ([]string, bool) { return nil, false }

// OpenPlain opens datacc for a NATS that is no container of this Docker, at the address typed there.
func (m *Manager) OpenPlain(kind string) (SessionInfo, error) {
	if kind != "nats" {
		return SessionInfo{}, fmt.Errorf("%s cannot be opened without a service", kind)
	}
	eng, err := m.Engine()
	if err != nil {
		return SessionInfo{}, err
	}
	return m.startSession(eng, plainTool{kind: kind}, Target{ID: externalTarget + randomHex(12), Name: "NATS"}, "bridge")
}

// hostName is the name of this computer in a container (datacc's ExtraHosts).
const hostName = "host.docker.internal"

// plainHost is a name every web server takes in an address: Tomcat refuses one with "_".
var plainHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// HTTPAt is where a service's requests are sent from datacc: the network it runs on, and the address there.
// name is the service's in the workspace. target is its container, without an ID where it has none; a
// service that runs on this computer itself (here) is asked at its port there.
func HTTPAt(target Target, name string, port int, here bool) (network, base string, err error) {
	at := func(host string) string { return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) }
	network, err = pickNetwork(target)
	if here || target.NetworkMode == "host" {
		if err != nil {
			network = "bridge"
		}
		return network, at(hostName), nil
	}
	if err != nil {
		return "", "", err
	}
	if network != "bridge" && plainHost.MatchString(name) && slices.Contains(target.Networks[network].Aliases, name) {
		return network, at(name), nil
	}
	if ip := target.Networks[network].IP; ip != "" {
		return network, at(ip), nil
	}
	host, err := hostOn(target, network)
	return network, at(host), err
}

// OpenHTTP opens datacc's API client for a service of the workspace, on a network it is reached from.
func (m *Manager) OpenHTTP(target Target, name, network string) (SessionInfo, error) {
	eng, err := m.Engine()
	if err != nil {
		return SessionInfo{}, err
	}
	if target.ID == "" {
		target = Target{ID: externalTarget + randomHex(12)}
	}
	target.Name = name
	return m.startSession(eng, plainTool{kind: "http"}, target, network)
}

// startSession makes the session and prepares it in the background.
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

// prepare starts the tool, and says how it went. A Kafka that asks for a login is given the ones its
// workspace holds, one after another; the developer is asked where none is let in.
func (m *Manager) prepare(ctx context.Context, eng Engine, p ExplorerProvider, s *session, target Target, network string) {
	err := m.start(ctx, eng, p, s, target, network)
	var asked *LoginNeeded
	if k, ok := p.(kafkaProvider); ok && errors.As(err, &asked) {
		for _, c := range m.kafkaLogins(ctx, eng, k, target, asked) {
			m.dropHelper(s)
			err = m.start(ctx, eng, k.withCredential(c), s, target, network)
			var refused *LoginNeeded
			if !errors.As(err, &refused) {
				break
			}
			m.refusals.Add(target.ID, c)
			// What the service said first tells more than a guess's refusal.
			err = asked
		}
	}
	if err == nil || ctx.Err() != nil {
		return // ready, or closed meanwhile
	}
	m.dropHelper(s)
	m.mu.Lock()
	if errors.As(err, &asked) {
		// Not an error: the panel asks for the login.
		s.info.Phase, s.info.Error, s.info.Text, s.info.Mechanisms = PhaseLogin, "", asked.Reason, asked.Mechanisms
	} else {
		s.info.Phase, s.info.Error, s.info.Text = PhaseError, i18n.Error(err.Error()), "The UI could not be opened"
	}
	m.mu.Unlock()
	m.emit(s)
}

// dropHelper removes the session's tool container, where it has one.
func (m *Manager) dropHelper(s *session) {
	m.mu.Lock()
	helper := s.helper
	s.helper = ""
	m.mu.Unlock()
	if helper != "" {
		s.eng.RemoveHelper(context.Background(), helper)
	}
}

// kafkaLogins are the logins to try on a Kafka that asks for one; none where the developer typed the
// login or the address.
func (m *Manager) kafkaLogins(ctx context.Context, eng Engine, p kafkaProvider, target Target, asked *LoginNeeded) []Credential {
	if l := p.login; l != nil && (l.Username != "" || l.Bootstrap != "" || l.TLSPort != "") {
		return nil
	}
	var tried []Credential
	if a, err := kafkaListenerAccess(target, nil); err == nil && a.username != "" {
		tried = append(tried, Credential{User: a.username, Password: a.password, Mechanism: a.mechanism})
	}
	return m.refusals.Without(target.ID, LoadWorkspace(ctx, eng, target).KafkaLogins(asked.Mechanisms, tried...))
}

// start loads the tool's image where the engine has not got it, starts the tool on the target's
// network and waits for it to answer.
func (m *Manager) start(ctx context.Context, eng Engine, p ExplorerProvider, s *session, target Target, network string) error {
	image, err := m.ensureImage(ctx, eng, p, s)
	if err != nil {
		return err
	}
	if err := knowsKind(ctx, eng, image, p.Type()); err != nil {
		return err
	}
	target = m.withLogin(ctx, eng, p.Type(), target)
	if _, ok := p.(natsProvider); ok {
		p = m.natsFor(ctx, eng, target)
	}
	cfg, err := p.BuildContainerConfig(target, network)
	if err != nil {
		return err
	}
	env := append([]string{}, cfg.Env...)
	if c, ok := p.(Companioner); ok {
		more, names := m.companions(ctx, eng, p, c, target, network)
		env = append(env, more...)
		m.mu.Lock()
		s.info.Companions = names
		m.mu.Unlock()
	}
	if ta, ok := p.(TokenAuther); ok {
		token := randomHex(24)
		more, header := ta.AuthToken(token)
		env = append(env, more...)
		s.auth = [2]string{header, token}
	}
	m.mu.Lock()
	s.target, s.network = target, network
	m.mu.Unlock()
	m.setPhase(s, PhaseStarting, "Starting "+toolName(p)+"…")
	name := "rihtim-explorer-" + p.Type() + "-" + s.info.ID
	if s.starts++; s.starts > 1 {
		// The engine may still be removing the container of the login tried before, under its name.
		name += "-" + strconv.Itoa(s.starts)
	}
	spec := docker.HelperSpec{
		Name:    name,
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
	// This computer, as datacc's forms tell. Docker Desktop knows the name by itself, an engine on Linux
	// does not.
	spec.ExtraHosts = []string{hostName + ":host-gateway"}
	helper, err := eng.RunHelper(ctx, spec)
	if err != nil {
		return fmt.Errorf("start %s: %w", toolName(p), err)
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
		return ctx.Err()
	}
	hostPort, err := eng.HelperHostPort(ctx, helper, p.InternalPort())
	if err != nil {
		return err
	}
	upstream := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(hostPort)}
	m.setPhase(s, PhaseWaiting, "Waiting for "+toolName(p)+" to answer…")
	toolBase := upstream.String()
	if err := waitReady(ctx, eng, helper, toolBase+"/", 2*time.Minute); err != nil {
		return explain(fmt.Errorf("%s did not answer: %w", toolName(p), err))
	}
	if v, ok := p.(Verifier); ok {
		m.setPhase(s, PhaseWaiting, "Connecting to "+target.Name+"…")
		if err := v.Verify(ctx, toolBase, s.auth); err != nil {
			return explain(err)
		}
	}
	m.mu.Lock()
	if ctx.Err() != nil {
		m.mu.Unlock()
		return ctx.Err()
	}
	s.upstream = upstream
	s.proxy = newReverseProxy(s)
	s.info.Phase, s.info.Text = PhaseReady, ""
	s.info.URL = fmt.Sprintf("http://127.0.0.1:%d%s/?%s=%s", m.proxy.port, s.basePath, tokenParam, m.tokenHex)
	m.mu.Unlock()
	m.emit(s)
	return nil
}

// companions are the connections of the target's workspace's other services the tool opens too: one of
// each kind, the first by name of those that run a server. They come with the containers' names.
func (m *Manager) companions(ctx context.Context, eng Engine, p ExplorerProvider, c Companioner, target Target, network string) ([]string, []string) {
	var env, names []string
	taken := map[string]bool{p.Type(): true}
	served := map[string]bool{}
	for _, s := range m.siblings(ctx, eng, target, network, "") {
		// Beside a server that could not be given (its login is not known), a container of the same
		// image that runs something else is no replacement.
		if taken[s.kind] || served[s.kind] && s.role != roleServer {
			continue
		}
		served[s.kind] = served[s.kind] || s.role == roleServer
		var more []string
		ok := false
		if s.kind == "nats" {
			if host, err := hostOn(s.details, network); err == nil {
				more, ok = m.natsFor(ctx, eng, s.details).env(host), true
			}
		} else {
			more, ok = c.CompanionEnv(s.kind, m.withLogin(ctx, eng, s.kind, s.details), network)
		}
		if !ok {
			continue
		}
		taken[s.kind] = true
		env = append(env, more...)
		names = append(names, s.details.Name)
	}
	return env, names
}

// loadLock lets one load of an image go at a time.
func (m *Manager) loadLock(image string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loading[image] == nil {
		m.loading[image] = &sync.Mutex{}
	}
	return m.loading[image]
}

// ensureImage makes sure the engine has the datacc to open.
func (m *Manager) ensureImage(ctx context.Context, eng Engine, p ExplorerProvider, s *session) (string, error) {
	image := imageOf(p)
	lock := m.loadLock(image)
	lock.Lock()
	defer lock.Unlock()
	return m.ensureDatacc(ctx, eng, func(text string) { m.setPhase(s, PhaseImage, text) },
		func(st PullStatus) { m.setPhase(s, PhaseImage, st.Text) })
}

// resolveLoadedOn is the image just loaded. Another tag of it (a version from a file: datacc:0.6.0
// for datacc:latest) is named as the image too, so that it is the one run from now on; where it
// cannot be, the other tag is what is run.
func (m *Manager) resolveLoadedOn(eng Engine, image, path string, loaded []string) (string, error) {
	repo := image[:strings.LastIndex(image, ":")]
	for _, ref := range loaded {
		if ref == image {
			return ref, nil
		}
	}
	for _, ref := range loaded {
		if strings.HasPrefix(ref, repo+":") {
			if eng.ImageTag(context.Background(), ref, image) == nil {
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

// loadArchive streams an archive to the engine: a compressed one is unpacked on the way, so
// that neither the archive nor the image is ever held in memory.
func loadArchive(ctx context.Context, eng Engine, path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := docker.OpenArchive(f)
	if err != nil {
		return nil, err
	}
	defer r.Close()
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

// Alive tells whether a session's tool still answers: its container may have been removed or ended behind
// Rıhtım's back, and its address is dead then for good.
func (m *Manager) Alive(ctx context.Context, id string) bool {
	m.mu.Lock()
	s := m.sessions[id]
	var helper string
	var to *url.URL
	if s != nil {
		helper, to = s.helper, s.upstream
	}
	m.mu.Unlock()
	if helper == "" || to == nil {
		return false
	}
	d, err := s.eng.ContainerDetailsAPI(ctx, helper)
	return err == nil && d.Running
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

// CloseTypes ends the sessions of these kinds of service, in the background.
func (m *Manager) CloseTypes(kinds ...string) {
	for _, s := range m.Sessions() {
		if slices.Contains(kinds, s.Type) {
			go m.Close(s.ID)
		}
	}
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

// CleanupOrphans removes the internal containers (docker.InternalContainers) a run that crashed left behind,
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
	dropImages(ctx, eng, kafkaRepo, "")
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
	Ref       string   `json:"ref"`                // the tag the engine has it under (another tag's archive)
	Size      int64    `json:"size"`               // bytes, where installed
	Archive   string   `json:"archive,omitempty"`  // the archive next to Rıhtım, where there is one
	Expected  string   `json:"expected"`           // where that archive is looked for
	Version   string   `json:"version,omitempty"`  // the version that opens
	Embedded  string   `json:"embedded,omitempty"` // the version inside Rıhtım
	Kept      string   `json:"kept,omitempty"`     // the version in Rıhtım's folder
	Chosen    bool     `json:"chosen,omitempty"`   // an older one, chosen: it stays until an update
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
		if archive == "" {
			continue
		}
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
		if c := m.embeddedDatacc(); c != nil {
			t.Embedded = c.Version
		}
		if c := m.keptDatacc(); c != nil {
			t.Kept, t.Chosen = c.Version, c.Chosen
		}
		t.Version = m.currentVersion(ctx, eng)
		idx[image] = len(out)
		out = append(out, t)
	}
	return out, nil
}

func (m *Manager) toolImage(image string) error {
	for _, p := range m.providers {
		if i, archive := p.ImageSpec(); i == image && archive != "" {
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
	lock := m.loadLock(image)
	lock.Lock()
	defer lock.Unlock()
	newest := m.currentVersion(ctx, eng)
	if c := m.embeddedDatacc(); c != nil && !newerVersion(newest, c.Version) {
		newest = c.Version
	}
	ref, err := m.replaceDatacc(ctx, eng, func() (string, error) {
		loaded, err := loadArchive(ctx, eng, path)
		if err != nil {
			return "", fmt.Errorf("load %s: %w", filepath.Base(path), err)
		}
		return m.resolveLoadedOn(eng, image, path, loaded)
	})
	if err != nil {
		return "", err
	}
	// A newer version is an update; an older one, or one that names no version, is a choice.
	info, _ := eng.ImageInfoAPI(ctx, ref)
	chosen := newest != "" && info.Version != newest && !newerVersion(info.Version, newest)
	return ref, m.install(ctx, eng, chosen, func() (string, error) { return ref, nil })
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
	return m.updateDatacc(ctx, eng)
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
		image, archive := p.ImageSpec()
		if archive == "" || seen[image] {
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
		local, err := m.knownDigests(ctx, eng, ref)
		if err != nil {
			out = append(out, ToolUpdate{Image: image, Error: err.Error()})
			continue
		}
		reg, remote, err := m.Pulls.Digest(ctx, eng, image)
		u := compareDigests(image, local, remote, err)
		u.Registry = reg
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

// --- pulling the tools' images -----------------------------------------------------------------------

// PullStatus is how a pull of a tool's image goes (pull.Status).
type PullStatus = pull.Status

// pull pulls a tool's image through the pull service (the first of its registries that has it)
// and names it as the image, so it is what is run.
func (m *Manager) pull(ctx context.Context, eng Engine, image string, report func(PullStatus)) error {
	err := m.Pulls.Pull(ctx, eng, image, "tool", func(st PullStatus) {
		if report != nil {
			report(st)
		}
		if image != dataccImage {
			st.Image = dataccImage // a version of it, shown on its card
		}
		if m.OnPull != nil {
			m.OnPull(st)
		}
	})
	if err == nil {
		m.mu.Lock()
		delete(m.resolved, image)
		m.mu.Unlock()
	}
	return err
}
