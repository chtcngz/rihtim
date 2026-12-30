package docker

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/files"
)

const (
	ContextLocal  = "local"
	ContextUnix   = "unix"
	ContextNpipe  = "npipe"
	ContextSSH    = "ssh"
	ContextTCPTLS = "tcp+tls"
	ContextTCP    = "tcp"
)

// DockerContext describes a local or remote Docker Engine connection profile.
type DockerContext struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Environment string `json:"environment,omitempty"` // local | staging | production

	SSHKeyPath               string `json:"sshKeyPath,omitempty"`
	SSHUser                  string `json:"sshUser,omitempty"`
	SSHPort                  int    `json:"sshPort,omitempty"`
	RemoteSocket             string `json:"remoteSocket,omitempty"`
	SSHInsecureIgnoreHostKey bool   `json:"sshInsecureIgnoreHostKey,omitempty"`

	TLSCAPath   string `json:"tlsCAPath,omitempty"`
	TLSCertPath string `json:"tlsCertPath,omitempty"`
	TLSKeyPath  string `json:"tlsKeyPath,omitempty"`
	TLSVerify   bool   `json:"tlsVerify,omitempty"`

	Builtin bool `json:"builtin,omitempty"`
}

// ContextTestResult reports the outcome of pinging a DockerContext.
type ContextTestResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Version   string `json:"version,omitempty"`
	OS        string `json:"os,omitempty"`
	Name      string `json:"name,omitempty"`
	Error     string `json:"error,omitempty"`
}

type contextStore struct {
	ActiveID string          `json:"activeId"`
	Contexts []DockerContext `json:"contexts"`
}

// ContextManager persists Docker connection profiles and tracks the active environment.
type ContextManager struct {
	path string

	mu        sync.RWMutex
	activeID  string
	contexts  []DockerContext
	clients   map[string]*Client
	listeners []func(DockerContext)
}

var (
	defaultMgrMu sync.RWMutex
	defaultMgr   *ContextManager
)

// DefaultContextsPath returns the user's contexts.json path under the config directory.
func DefaultContextsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "rihtim", "contexts.json")
}

// DefaultManager returns the process-wide ContextManager, initializing it on first use.
func DefaultManager() *ContextManager {
	defaultMgrMu.RLock()
	m := defaultMgr
	defaultMgrMu.RUnlock()
	if m != nil {
		return m
	}
	defaultMgrMu.Lock()
	defer defaultMgrMu.Unlock()
	if defaultMgr == nil {
		defaultMgr = NewContextManager(DefaultContextsPath())
	}
	return defaultMgr
}

// SetDefaultManager overrides the process-wide ContextManager.
func SetDefaultManager(m *ContextManager) {
	defaultMgrMu.Lock()
	defaultMgr = m
	defaultMgrMu.Unlock()
}

// NewContextManager loads or initializes a ContextManager backed by path.
func NewContextManager(path string) *ContextManager {
	m := &ContextManager{
		path:    path,
		clients: map[string]*Client{},
	}
	m.load()
	return m
}

func builtinLocalContext() DockerContext {
	return DockerContext{
		ID:          ContextLocal,
		Name:        "Local Engine",
		Host:        defaultHost,
		Type:        ContextLocal,
		Description: "Default local Docker daemon or DOCKER_HOST",
		Environment: "local",
		Builtin:     true,
	}
}

func (m *ContextManager) load() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var st contextStore
	if m.path != "" {
		if data, err := os.ReadFile(m.path); err == nil {
			_ = json.Unmarshal(data, &st)
		}
	}
	hasLocal := false
	for i := range st.Contexts {
		st.Contexts[i] = normalizeContext(st.Contexts[i])
		if st.Contexts[i].ID == ContextLocal {
			st.Contexts[i].Builtin = true
			if st.Contexts[i].Type == "" {
				st.Contexts[i].Type = ContextLocal
			}
			hasLocal = true
		}
	}
	if !hasLocal {
		st.Contexts = append([]DockerContext{builtinLocalContext()}, st.Contexts...)
	}
	m.contexts = st.Contexts
	m.activeID = st.ActiveID
	if !m.existsLocked(m.activeID) {
		m.activeID = ContextLocal
	}
	if m.path != "" {
		if _, err := os.Stat(m.path); errors.Is(err, os.ErrNotExist) {
			_ = m.saveLocked()
		}
	}
}

func (m *ContextManager) existsLocked(id string) bool {
	for _, c := range m.contexts {
		if c.ID == id {
			return true
		}
	}
	return false
}

func (m *ContextManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(contextStore{
		ActiveID: m.activeID,
		Contexts: m.contexts,
	}, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(m.path, append(data, '\n'), 0o600)
}

// List returns all saved Docker contexts.
func (m *ContextManager) List() []DockerContext {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DockerContext, len(m.contexts))
	copy(out, m.contexts)
	return out
}

// Active returns the currently selected DockerContext.
func (m *ContextManager) Active() DockerContext {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.contexts {
		if c.ID == m.activeID {
			return c
		}
	}
	return builtinLocalContext()
}

// ActiveID returns the active context ID.
func (m *ContextManager) ActiveID() string {
	return m.Active().ID
}

// Get looks up a context by ID.
func (m *ContextManager) Get(id string) (DockerContext, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.contexts {
		if c.ID == id {
			return c, true
		}
	}
	return DockerContext{}, false
}

// Client returns a pooled Client for the given context ID (or the active context when id == "").
func (m *ContextManager) Client(id string) *Client {
	if id == "" {
		id = m.ActiveID()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cl, ok := m.clients[id]; ok {
		return cl
	}
	var cfg DockerContext
	found := false
	for _, c := range m.contexts {
		if c.ID == id {
			cfg = c
			found = true
			break
		}
	}
	if !found {
		cfg = builtinLocalContext()
	}
	cl := NewClient(cfg)
	m.clients[id] = cl
	return cl
}

// ActiveClient returns the Client for the active context.
func (m *ContextManager) ActiveClient() *Client {
	return m.Client(m.ActiveID())
}

// Use makes a context the active one for this process only: nothing is saved, nobody is told.
func (m *ContextManager) Use(id string) error {
	if _, ok := m.Get(id); !ok {
		return fmt.Errorf("unknown docker context %q", id)
	}
	m.mu.Lock()
	m.activeID = id
	m.mu.Unlock()
	return nil
}

// Switch changes the active context and notifies registered listeners.
func (m *ContextManager) Switch(id string) (DockerContext, error) {
	m.mu.Lock()
	var target DockerContext
	found := false
	for _, c := range m.contexts {
		if c.ID == id {
			target = c
			found = true
			break
		}
	}
	if !found {
		m.mu.Unlock()
		return DockerContext{}, fmt.Errorf("unknown docker context %q", id)
	}
	changed := m.activeID != id
	m.activeID = id
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return DockerContext{}, err
	}
	listeners := append([]func(DockerContext){}, m.listeners...)
	m.mu.Unlock()

	if changed {
		for _, fn := range listeners {
			fn(target)
		}
	}
	return target, nil
}

// Upsert validates, saves, or updates a DockerContext.
func (m *ContextManager) Upsert(c DockerContext) (DockerContext, error) {
	c = normalizeContext(c)
	if strings.TrimSpace(c.Name) == "" {
		return DockerContext{}, errors.New("environment name is required")
	}
	if c.ID != ContextLocal && strings.TrimSpace(c.Host) == "" {
		return DockerContext{}, errors.New("docker host endpoint is required")
	}
	if c.Type != ContextLocal {
		if err := validateContextHost(c); err != nil {
			return DockerContext{}, err
		}
	}

	m.mu.Lock()
	if c.ID == "" {
		c.ID = m.uniqueIDLocked(c.Name)
	}
	if c.ID == ContextLocal {
		c.Builtin = true
		if c.Type == "" {
			c.Type = ContextLocal
		}
		if c.Host == "" {
			c.Host = defaultHost
		}
	}
	replaced := false
	for i := range m.contexts {
		if m.contexts[i].ID == c.ID {
			if m.contexts[i].Builtin {
				c.Builtin = true
			}
			m.contexts[i] = c
			replaced = true
			break
		}
	}
	if !replaced {
		m.contexts = append(m.contexts, c)
	}
	if old := m.clients[c.ID]; old != nil {
		_ = old.Close()
		delete(m.clients, c.ID)
	}
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return DockerContext{}, err
	}
	isActive := m.activeID == c.ID
	listeners := append([]func(DockerContext){}, m.listeners...)
	m.mu.Unlock()

	if isActive {
		for _, fn := range listeners {
			fn(c)
		}
	}
	return c, nil
}

// Delete removes a user-defined DockerContext. Builtin contexts cannot be deleted.
func (m *ContextManager) Delete(id string) error {
	if id == ContextLocal {
		return errors.New("cannot delete the builtin local environment")
	}
	m.mu.Lock()
	idx := -1
	for i, c := range m.contexts {
		if c.ID == id {
			if c.Builtin {
				m.mu.Unlock()
				return errors.New("cannot delete a builtin environment")
			}
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return fmt.Errorf("unknown docker context %q", id)
	}
	m.contexts = append(m.contexts[:idx], m.contexts[idx+1:]...)
	if old := m.clients[id]; old != nil {
		_ = old.Close()
		delete(m.clients, id)
	}
	switchedToLocal := false
	var activeCtx DockerContext
	if m.activeID == id {
		m.activeID = ContextLocal
		switchedToLocal = true
		for _, c := range m.contexts {
			if c.ID == ContextLocal {
				activeCtx = c
				break
			}
		}
	}
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	listeners := append([]func(DockerContext){}, m.listeners...)
	m.mu.Unlock()

	if switchedToLocal {
		for _, fn := range listeners {
			fn(activeCtx)
		}
	}
	return nil
}

// OnChange registers a callback invoked whenever the active context changes or is updated.
func (m *ContextManager) OnChange(fn func(DockerContext)) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	m.listeners = append(m.listeners, fn)
	m.mu.Unlock()
}

// Close closes all pooled clients.
func (m *ContextManager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*Client{}
	m.mu.Unlock()
	for _, cl := range clients {
		_ = cl.Close()
	}
}

func (m *ContextManager) uniqueIDLocked(name string) string {
	base := slugify(name)
	if base == "" {
		base = "env"
	}
	if !m.existsLocked(base) {
		return base
	}
	var b [3]byte
	_, _ = rand.Read(b[:])
	candidate := base + "-" + hex.EncodeToString(b[:])
	if !m.existsLocked(candidate) {
		return candidate
	}
	return fmt.Sprintf("%s-%d", base, len(m.contexts)+1)
}

func slugify(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func normalizeContext(c DockerContext) DockerContext {
	c.ID = strings.TrimSpace(c.ID)
	c.Name = strings.TrimSpace(c.Name)
	c.Host = strings.TrimSpace(c.Host)
	c.Type = strings.TrimSpace(c.Type)
	c.Environment = strings.TrimSpace(c.Environment)
	c.SSHKeyPath = strings.TrimSpace(c.SSHKeyPath)
	c.SSHUser = strings.TrimSpace(c.SSHUser)
	c.RemoteSocket = strings.TrimSpace(c.RemoteSocket)
	c.TLSCAPath = strings.TrimSpace(c.TLSCAPath)
	c.TLSCertPath = strings.TrimSpace(c.TLSCertPath)
	c.TLSKeyPath = strings.TrimSpace(c.TLSKeyPath)

	if c.Type == "" {
		c.Type = inferContextType(c.Host, c.TLSCAPath != "" || c.TLSCertPath != "" || c.TLSVerify)
	}
	if c.Environment == "" {
		if c.Type == ContextLocal || c.ID == ContextLocal {
			c.Environment = "local"
		} else {
			c.Environment = "production"
		}
	}
	if c.Type == ContextSSH && c.RemoteSocket == "" {
		c.RemoteSocket = "/var/run/docker.sock"
	}
	if c.Type == ContextTCPTLS && c.TLSCAPath != "" {
		c.TLSVerify = true
	}
	return c
}

func inferContextType(host string, hasTLS bool) string {
	if host == "" {
		return ContextLocal
	}
	u, err := url.Parse(host)
	if err != nil {
		return ContextTCP
	}
	switch strings.ToLower(u.Scheme) {
	case "unix":
		return ContextUnix
	case "npipe":
		return ContextNpipe
	case "ssh":
		return ContextSSH
	case "tcp+tls", "https":
		return ContextTCPTLS
	case "tcp", "http":
		if hasTLS {
			return ContextTCPTLS
		}
		return ContextTCP
	default:
		return ContextLocal
	}
}

func validateContextHost(c DockerContext) error {
	u, err := url.Parse(c.Host)
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("invalid docker host %q (expected unix://, npipe://, ssh://, tcp+tls://, or tcp://)", c.Host)
	}
	switch strings.ToLower(u.Scheme) {
	case "unix":
		if u.Path == "" {
			return errors.New("unix:// host requires a socket path")
		}
	case "npipe":
		if u.Path == "" {
			return errors.New("npipe:// host requires a pipe path")
		}
	case "ssh", "tcp", "http", "tcp+tls", "https":
		if u.Host == "" {
			return fmt.Errorf("%s:// host requires hostname or IP", u.Scheme)
		}
	default:
		return fmt.Errorf("unsupported docker host scheme %q", u.Scheme)
	}
	return nil
}
