package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Client speaks directly to a Docker Engine API endpoint (local socket, npipe, SSH tunnel, or TLS/TCP).
type Client struct {
	cfg        DockerContext
	httpClient *http.Client
	transport  *http.Transport

	sshMu     sync.Mutex
	sshClient *ssh.Client
	sshLogin  chan struct{} // held by the caller that is connecting

	here sshLocal // what of an engine over SSH answers on this computer

	portsHere struct { // PortsAreHere
		sync.Mutex
		known, are bool
	}

	helperSwept atomic.Bool // log-size helpers left behind are removed, see sweepHelpers
}

// NewClient constructs a Docker Engine API Client for the given context configuration.
func NewClient(cfg DockerContext) *Client {
	c := &Client{cfg: normalizeContext(cfg), sshLogin: make(chan struct{}, 1)}
	tr := &http.Transport{
		MaxIdleConns: 16,
		// Every request goes to one host: without this, Go keeps only 2 idle connections and the
		// collector's 8 workers dial anew (a new npipe or SSH channel) for most requests.
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
		DisableCompression:  false,
		DialContext:         c.dial,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	c.transport = tr
	c.httpClient = &http.Client{Transport: watched{tr}}
	return c
}

// Context returns the Client's context configuration.
func (c *Client) Context() DockerContext {
	return c.cfg
}

// Close closes pooled HTTP and SSH connections.
func (c *Client) Close() error {
	c.here.close()
	if c.transport != nil {
		c.transport.CloseIdleConnections()
	}
	c.sshMu.Lock()
	sc := c.sshClient
	c.sshClient = nil
	c.sshMu.Unlock()
	if sc != nil {
		return sc.Close()
	}
	return nil
}

// EffectiveHost returns the resolved Docker endpoint URI used by this client.
func (c *Client) EffectiveHost() string {
	if c.cfg.Type == ContextLocal || c.cfg.Type == "" {
		if h := strings.TrimSpace(os.Getenv("DOCKER_HOST")); h != "" {
			return h
		}
		if c.cfg.Host != "" {
			return c.cfg.Host
		}
		return defaultHost
	}
	return c.cfg.Host
}

// HostAddress returns the hostname or IP reachable by the browser for published ports on this engine.
func (c *Client) HostAddress() string {
	h := c.EffectiveHost()
	u, err := url.Parse(h)
	if err != nil {
		return "localhost"
	}
	switch strings.ToLower(u.Scheme) {
	case "unix", "npipe", "":
		return "localhost"
	default:
		if hn := u.Hostname(); hn != "" && hn != "0.0.0.0" && hn != "::" {
			return hn
		}
		return "localhost"
	}
}

// CLIEnv returns environment variables needed to point docker / docker compose CLI at this context.
func (c *Client) CLIEnv() []string {
	if c.cfg.Type == ContextLocal && (c.cfg.Host == "" || c.cfg.Host == defaultHost) {
		return nil
	}
	h := c.EffectiveHost()
	if h == "" {
		return nil
	}
	if c.OverSSH() {
		if here := c.localEndpoint(); here != "" {
			h = here
		}
	}
	// The TLS settings of the developer's own DOCKER_HOST are not this engine's: with them, the CLI
	// would speak TLS to an engine that does not.
	env := []string{"DOCKER_TLS=", "DOCKER_TLS_VERIFY=", "DOCKER_CERT_PATH="}
	if strings.HasPrefix(strings.ToLower(h), "tcp+tls://") {
		env = append(env, "DOCKER_HOST=tcp://"+strings.TrimPrefix(strings.TrimPrefix(h, "tcp+tls://"), "TCP+TLS://"))
	} else {
		env = append(env, "DOCKER_HOST="+h)
	}
	if c.cfg.Type == ContextTCPTLS || c.cfg.TLSVerify {
		if c.cfg.TLSVerify {
			env = append(env, "DOCKER_TLS_VERIFY=1")
		} else {
			env[0] = "DOCKER_TLS=1" // the certificates' folder alone does not turn TLS on
		}
		if c.cfg.TLSCertPath != "" {
			env = append(env, "DOCKER_CERT_PATH="+filepath.Dir(expandHome(c.cfg.TLSCertPath)))
		} else if c.cfg.TLSCAPath != "" {
			env = append(env, "DOCKER_CERT_PATH="+filepath.Dir(expandHome(c.cfg.TLSCAPath)))
		}
	}
	return env
}

// Dial opens a raw connection to the Docker Engine socket/endpoint (also used for TTY hijack exec).
func (c *Client) Dial(ctx context.Context) (net.Conn, error) {
	return c.dial(ctx, "", "")
}

func (c *Client) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	h := c.EffectiveHost()
	u, err := url.Parse(h)
	if err != nil {
		return nil, fmt.Errorf("docker host %q: %w", h, err)
	}
	var d net.Dialer
	switch strings.ToLower(u.Scheme) {
	case "unix":
		return d.DialContext(ctx, "unix", u.Path)
	case "npipe":
		return dialPipe(ctx, strings.ReplaceAll(u.Path, "/", `\`))
	case "tcp", "http":
		if t := c.tlsFiles(); c.cfg.Type == ContextTCPTLS || t.on {
			return c.dialTLS(ctx, u.Host)
		}
		return d.DialContext(ctx, "tcp", u.Host)
	case "tcp+tls", "https":
		return c.dialTLS(ctx, u.Host)
	case "ssh":
		return c.dialSSH(ctx, u)
	default:
		return nil, fmt.Errorf("unsupported docker host scheme %q", u.Scheme)
	}
}

func (c *Client) dialTLS(ctx context.Context, addr string) (net.Conn, error) {
	tlsCfg, err := c.buildTLSConfig()
	if err != nil {
		return nil, err
	}
	dialer := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 15 * time.Second},
		Config:    tlsCfg,
	}
	return dialer.DialContext(ctx, "tcp", addr)
}

// tlsFiles are the certificates an engine is reached with.
type tlsFiles struct {
	on, verify    bool
	ca, cert, key string
}

// tlsFiles are the context's own. A DOCKER_HOST's are the ones the docker CLI reads: DOCKER_TLS_VERIFY
// or DOCKER_TLS turns TLS on, and the files are in DOCKER_CERT_PATH, else next to config.json.
func (c *Client) tlsFiles() tlsFiles {
	if (c.cfg.Type != ContextLocal && c.cfg.Type != "") || strings.TrimSpace(os.Getenv("DOCKER_HOST")) == "" {
		return tlsFiles{
			on:     c.cfg.TLSCAPath != "" || c.cfg.TLSCertPath != "",
			verify: c.cfg.TLSVerify,
			ca:     c.cfg.TLSCAPath, cert: c.cfg.TLSCertPath, key: c.cfg.TLSKeyPath,
		}
	}
	t := tlsFiles{verify: os.Getenv("DOCKER_TLS_VERIFY") != ""}
	dir := strings.TrimSpace(os.Getenv("DOCKER_CERT_PATH"))
	t.on = t.verify || os.Getenv("DOCKER_TLS") != "" || dir != ""
	if !t.on {
		return t
	}
	if dir == "" {
		dir = filepath.Dir(configPath())
	}
	file := func(name string) string {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			return ""
		}
		return p
	}
	t.ca, t.cert, t.key = file("ca.pem"), file("cert.pem"), file("key.pem")
	return t
}

func (c *Client) buildTLSConfig() (*tls.Config, error) {
	t := c.tlsFiles()
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: !t.verify,
	}
	if t.ca != "" {
		pemData, err := os.ReadFile(expandHome(t.ca))
		if err != nil {
			return nil, fmt.Errorf("read TLS CA %q: %w", t.ca, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemData) {
			return nil, fmt.Errorf("invalid TLS CA PEM in %q", t.ca)
		}
		cfg.RootCAs = pool
	}
	if t.cert != "" && t.key != "" {
		cert, err := tls.LoadX509KeyPair(expandHome(t.cert), expandHome(t.key))
		if err != nil {
			return nil, fmt.Errorf("load TLS client keypair: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func (c *Client) dialSSH(ctx context.Context, u *url.URL) (net.Conn, error) {
	remoteSock := c.cfg.RemoteSocket
	if remoteSock == "" {
		if u.Path != "" && u.Path != "/" {
			remoteSock = u.Path
		} else {
			remoteSock = "/var/run/docker.sock"
		}
	}

	sc, err := c.ensureSSHClient(ctx, u)
	if err != nil {
		return nil, err
	}
	conn, err := c.openSSHStream(ctx, sc, remoteSock)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		// Stale pooled SSH client: drop and reconnect once.
		c.sshMu.Lock()
		if c.sshClient == sc {
			_ = sc.Close()
			c.sshClient = nil
		}
		c.sshMu.Unlock()
		sc, err2 := c.ensureSSHClient(ctx, u)
		if err2 != nil {
			return nil, err2
		}
		return c.openSSHStream(ctx, sc, remoteSock)
	}
	return conn, nil
}

const (
	sshTimeout = 15 * time.Second // handshake, and opening a stream
	sshProbe   = 3 * time.Second  // answer to a keepalive
)

// openSSHStream stops waiting when ctx ends. The connection is shared with other
// streams, so it is only dropped when it no longer answers at all. That is asked
// as soon as opening is slow: the HTTP transport goes on dialing after the request
// that wanted it gave up, so ctx alone would end only at sshTimeout.
func (c *Client) openSSHStream(ctx context.Context, sc *ssh.Client, sock string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, sshTimeout)
	defer cancel()
	slow := time.AfterFunc(sshProbe, func() { c.probeSSH(sc) })
	defer slow.Stop()
	conn, err := sc.DialContext(ctx, "unix", sock)
	if err != nil {
		if ctx.Err() != nil {
			go c.probeSSH(sc)
		}
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		_, err := io.Copy(pw, conn)
		pw.CloseWithError(err)
	}()
	return &sshStream{Conn: conn, r: pr}, nil
}

func (c *Client) probeSSH(sc *ssh.Client) {
	stop := time.AfterFunc(sshProbe, func() { _ = sc.Close() })
	_, _, err := sc.SendRequest("keepalive@openssh.com", true, nil)
	if stop.Stop() && err == nil {
		return
	}
	_ = sc.Close()
	c.sshMu.Lock()
	if c.sshClient == sc {
		c.sshClient = nil
	}
	c.sshMu.Unlock()
}

// sshStream lets Close end a pending Read. An SSH channel alone waits for the
// server to confirm the close, forever if the network is gone.
type sshStream struct {
	net.Conn
	r *io.PipeReader
}

func (s *sshStream) Read(b []byte) (int, error) { return s.r.Read(b) }

func (s *sshStream) Close() error {
	_ = s.r.Close()
	return s.Conn.Close()
}

// sshHostKeyAlgorithms asks the server for the kind of key known_hosts has. A
// server offers several, and the library's default order would pick another one
// and report it as changed. Certificates stay first, as in that order.
func sshHostKeyAlgorithms(cb ssh.HostKeyCallback, addr string, remote net.Addr) []string {
	probe, err := ssh.NewPublicKey(ed25519.PublicKey(make([]byte, ed25519.PublicKeySize)))
	if err != nil {
		return nil
	}
	var ke *knownhosts.KeyError
	if !errors.As(cb(addr, remote, probe), &ke) || len(ke.Want) == 0 {
		return nil // unknown host: refused with any key
	}
	all := append(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys...)
	var certs, known, rest []string
	for _, a := range all {
		plain := a
		if a == ssh.KeyAlgoRSASHA256 || a == ssh.KeyAlgoRSASHA512 {
			plain = ssh.KeyAlgoRSA
		}
		switch {
		case strings.Contains(a, "-cert-"):
			certs = append(certs, a)
		case slices.ContainsFunc(ke.Want, func(k knownhosts.KnownKey) bool { return k.Key.Type() == plain }):
			known = append(known, a)
		default:
			rest = append(rest, a)
		}
	}
	return slices.Concat(certs, known, rest)
}

// ensureSSHClient returns the shared connection, made by one caller while the others wait: a screen
// asks for many things at once, and a server turns away many logins at once (MaxStartups).
func (c *Client) ensureSSHClient(ctx context.Context, u *url.URL) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, sshTimeout)
	defer cancel()
	select {
	case c.sshLogin <- struct{}{}:
		defer func() { <-c.sshLogin }()
	case <-ctx.Done():
		return nil, fmt.Errorf("ssh connect %s: %w", u.Host, ctx.Err())
	}
	c.sshMu.Lock()
	if c.sshClient != nil {
		sc := c.sshClient
		c.sshMu.Unlock()
		return sc, nil
	}
	c.sshMu.Unlock()

	sshUser := c.cfg.SSHUser
	if sshUser == "" && u.User != nil {
		sshUser = u.User.Username()
	}
	if sshUser == "" {
		if cur, err := user.Current(); err == nil && cur.Username != "" {
			sshUser = cur.Username
			if _, after, ok := strings.Cut(sshUser, `\`); ok {
				sshUser = after
			}
		} else {
			sshUser = "root"
		}
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if c.cfg.SSHPort > 0 {
			port = strconv.Itoa(c.cfg.SSHPort)
		} else {
			port = "22"
		}
	}
	addr := net.JoinHostPort(host, port)

	auths, err := c.sshAuthMethods()
	if err != nil {
		return nil, err
	}
	hostKeyCB, err := c.sshHostKeyCallback()
	if err != nil {
		return nil, err
	}
	sshCfg := &ssh.ClientConfig{
		User:            sshUser,
		Auth:            auths,
		HostKeyCallback: hostKeyCB,
	}

	var d net.Dialer
	rawConn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", addr, err)
	}
	sshCfg.HostKeyAlgorithms = sshHostKeyAlgorithms(hostKeyCB, addr, rawConn.RemoteAddr())
	stop := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, addr, sshCfg)
	if !stop() {
		if err == nil {
			_ = sshConn.Close()
		}
		err = ctx.Err() // not "use of closed network connection"
	}
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("ssh handshake %s@%s: %w", sshUser, addr, err)
	}
	sc := ssh.NewClient(sshConn, chans, reqs)

	c.sshMu.Lock()
	c.sshClient = sc
	c.sshMu.Unlock()
	return sc, nil
}

func (c *Client) sshAuthMethods() ([]ssh.AuthMethod, error) { return SSHKeys(c.cfg.SSHKeyPath) }

// SSHHostKeyAlgorithms is sshHostKeyAlgorithms for a login made elsewhere (internal/server).
func SSHHostKeyAlgorithms(cb ssh.HostKeyCallback, addr string, remote net.Addr) []string {
	return sshHostKeyAlgorithms(cb, addr, remote)
}

// SSHKeys are the logins without a password: the SSH agent's keys and the key at keyPath, or where that
// is empty the person's usual ones, which the ssh command of the docker CLI uses as well.
func SSHKeys(keyPath string) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod

	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.DialTimeout("unix", sock, 2*time.Second); err == nil {
			ag := agent.NewClient(conn)
			methods = append(methods, ssh.PublicKeysCallback(ag.Signers))
		}
	}

	var keyPaths []string
	if keyPath != "" {
		keyPaths = append(keyPaths, expandHome(keyPath))
	} else {
		home, _ := os.UserHomeDir()
		if home != "" {
			for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
				p := filepath.Join(home, ".ssh", name)
				if _, err := os.Stat(p); err == nil {
					keyPaths = append(keyPaths, p)
				}
			}
		}
	}

	var signers []ssh.Signer
	var lastKeyErr error
	for _, p := range keyPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			lastKeyErr = err
			continue
		}
		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			lastKeyErr = err
			continue
		}
		signers = append(signers, signer)
	}
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	if len(methods) == 0 {
		if lastKeyErr != nil {
			return nil, fmt.Errorf("no usable SSH key found: %w", lastKeyErr)
		}
		return nil, errors.New("no SSH key or SSH_AUTH_SOCK agent found; specify an SSH private key path")
	}
	return methods, nil
}

func (c *Client) sshHostKeyCallback() (ssh.HostKeyCallback, error) {
	if c.cfg.SSHInsecureIgnoreHostKey {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	home, _ := os.UserHomeDir()
	kh := filepath.Join(home, ".ssh", "known_hosts")
	if _, err := os.Stat(kh); err != nil {
		return nil, fmt.Errorf("SSH known_hosts not found at %s (add the host key or enable skip host-key verification)", kh)
	}
	cb, err := knownhosts.New(kh)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", kh, err)
	}
	return cb, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// APIError is the engine's answer to a request it refused (404 no such container, 409 conflict...): it
// was reached, so asking the CLI the same would only get the same answer, later.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

func apiError(method, path string, resp *http.Response, data []byte) error {
	e := &APIError{Status: resp.StatusCode, Message: refusal(method, path, resp, data)}
	if e.Status != http.StatusNotFound { // asked for to see whether it is there
		log.Warn("the engine refused", "request", method+" "+withoutQuery(path), "status", e.Status, "err", e.Message)
	}
	return e
}

// refusal is why the engine refused a request: its message, else what the answer says in plain text
// (a proxy between, such as Docker Desktop's, does not answer in the engine's JSON).
func refusal(method, path string, resp *http.Response, data []byte) string {
	var msg struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &msg) == nil && msg.Message != "" {
		return msg.Message
	}
	text := fmt.Sprintf("docker API %s %s: %s", method, path, resp.Status)
	said := []rune(strings.Join(strings.Fields(strings.ToValidUTF8(string(data), "")), " "))
	if len(said) > 600 {
		said = append(said[:600], '…')
	}
	if len(said) > 0 && !strings.Contains(resp.Status, string(said)) {
		text += ": " + string(said)
	}
	return text
}

// cliFallback reports whether a call that failed through the API is tried again with the docker CLI:
// only for the local context (the CLI reaches the same engine), and only when the engine could not be
// reached or answered oddly, not when it refused the request (APIError).
func cliFallback(cl *Client, err error) bool {
	var apiErr *APIError
	return cl.Context().Type == ContextLocal && !errors.As(err, &apiErr)
}

// DoJSON sends an HTTP request to the Docker Engine API and decodes any JSON response into into.
func (c *Client) DoJSON(ctx context.Context, method, path string, body, into any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotModified {
		return nil // start of a running container, stop of a stopped one: as the CLI, done
	}
	if resp.StatusCode >= 300 {
		return apiError(method, path, resp, data)
	}
	if into != nil && len(data) > 0 {
		return json.Unmarshal(data, into)
	}
	return nil
}

// DoRaw sends an HTTP request to the Docker Engine API and returns the open response for streaming.
func (c *Client) DoRaw(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, apiError(method, path, resp, data)
	}
	return resp, nil
}

// Ping tests engine connectivity and returns latency and version details.
func (c *Client) Ping(ctx context.Context) ContextTestResult {
	start := time.Now()
	resp, err := c.DoRaw(ctx, http.MethodGet, "/_ping", nil)
	if err != nil {
		return ContextTestResult{OK: false, Error: err.Error()}
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	latency := time.Since(start).Milliseconds()

	info, err := c.InfoAPI(ctx)
	if err != nil {
		return ContextTestResult{OK: true, LatencyMs: latency}
	}
	return ContextTestResult{
		OK:        true,
		LatencyMs: latency,
		Version:   info.Version,
		OS:        info.OS,
		Name:      info.Name,
	}
}

// InfoAPI fetches engine metadata via GET /info.
func (c *Client) InfoAPI(ctx context.Context) (Info, error) {
	var raw struct {
		ID                string   `json:"ID"`
		Name              string   `json:"Name"`
		ServerVersion     string   `json:"ServerVersion"`
		OperatingSystem   string   `json:"OperatingSystem"`
		OSType            string   `json:"OSType"`
		KernelVersion     string   `json:"KernelVersion"`
		Architecture      string   `json:"Architecture"`
		DockerRootDir     string   `json:"DockerRootDir"`
		Driver            string   `json:"Driver"`
		NCPU              int      `json:"NCPU"`
		MemTotal          int64    `json:"MemTotal"`
		Containers        int      `json:"Containers"`
		ContainersRunning int      `json:"ContainersRunning"`
		ContainersPaused  int      `json:"ContainersPaused"`
		ContainersStopped int      `json:"ContainersStopped"`
		Images            int      `json:"Images"`
		Warnings          []string `json:"Warnings"`
		LoggingDriver     string   `json:"LoggingDriver"`
		SecurityOptions   []string `json:"SecurityOptions"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/info", nil, &raw); err != nil {
		return Info{}, err
	}
	return Info{
		ID:            raw.ID,
		Name:          raw.Name,
		Version:       raw.ServerVersion,
		OS:            raw.OperatingSystem,
		OSType:        raw.OSType,
		Kernel:        raw.KernelVersion,
		Arch:          raw.Architecture,
		RootDir:       raw.DockerRootDir,
		Driver:        raw.Driver,
		CPUs:          raw.NCPU,
		Memory:        raw.MemTotal,
		Containers:    raw.Containers,
		Running:       raw.ContainersRunning,
		Paused:        raw.ContainersPaused,
		Stopped:       raw.ContainersStopped,
		Images:        raw.Images,
		Warnings:      raw.Warnings,
		LoggingDriver: raw.LoggingDriver,
		Rootless:      slices.Contains(raw.SecurityOptions, "name=rootless"),
		ContextID:     c.cfg.ID,
		ContextName:   c.cfg.Name,
		ContextHost:   c.EffectiveHost(),
		ContextEnv:    c.cfg.Environment,
	}, nil
}

// ContainersAPI lists all containers via GET /containers/json.
func (c *Client) ContainersAPI(ctx context.Context, withSize bool) ([]Container, error) {
	return c.ContainersFilteredAPI(ctx, withSize, nil)
}

// ContainersFilteredAPI is ContainersAPI with the engine's list filters (label, name, id...): the
// engine leaves out the rest, so a caller that wants a few containers does not read them all.
func (c *Client) ContainersFilteredAPI(ctx context.Context, withSize bool, filters map[string][]string) ([]Container, error) {
	path := "/containers/json?all=1"
	if withSize {
		path += "&size=1"
	}
	if len(filters) > 0 {
		b, _ := json.Marshal(filters)
		path += "&filters=" + url.QueryEscape(string(b))
	}
	var raw []struct {
		ID      string            `json:"Id"`
		Names   []string          `json:"Names"`
		Image   string            `json:"Image"`
		ImageID string            `json:"ImageID"`
		Command string            `json:"Command"`
		State   string            `json:"State"`
		Status  string            `json:"Status"`
		Created int64             `json:"Created"`
		Labels  map[string]string `json:"Labels"`
		Ports   []struct {
			IP          string `json:"IP"`
			PrivatePort int    `json:"PrivatePort"`
			PublicPort  int    `json:"PublicPort"`
			Type        string `json:"Type"`
		} `json:"Ports"`
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress string `json:"IPAddress"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
		Mounts []struct {
			Name        string `json:"Name"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
		} `json:"Mounts"`
		SizeRw     int64 `json:"SizeRw"`
		SizeRootFs int64 `json:"SizeRootFs"`
	}
	// The engine refuses the whole list when a container goes while it is read: it is asked again.
	err := c.DoJSON(ctx, http.MethodGet, path, nil, &raw)
	for try := 1; try < 4 && err != nil && strings.Contains(err.Error(), "No such container"); try++ {
		err = c.DoJSON(ctx, http.MethodGet, path, nil, &raw)
	}
	if err != nil {
		return nil, err
	}

	out := make([]Container, 0, len(raw))
	for _, r := range raw {
		if isInternal(r.Labels) {
			continue
		}
		name := ""
		if len(r.Names) > 0 {
			name = strings.TrimPrefix(r.Names[0], "/")
		}
		if name == "" {
			name = r.ID
		}
		var ports []Port
		seenPorts := map[string]bool{}
		for _, p := range r.Ports {
			key := fmt.Sprintf("%d>%d/%s", p.PublicPort, p.PrivatePort, p.Type)
			if seenPorts[key] {
				continue
			}
			seenPorts[key] = true
			ports = append(ports, Port{
				Host:     p.IP,
				Public:   p.PublicPort,
				Private:  p.PrivatePort,
				Protocol: p.Type,
			})
		}
		var networks, ips []string
		for n, ep := range r.NetworkSettings.Networks {
			networks = append(networks, n)
			if ep.IPAddress != "" {
				ips = append(ips, ep.IPAddress)
			}
		}
		sort.Strings(ips)
		var mounts []string
		for _, m := range r.Mounts {
			if m.Name != "" {
				mounts = append(mounts, m.Name)
			} else if m.Source != "" {
				mounts = append(mounts, m.Source)
			}
		}
		created := ""
		if r.Created > 0 {
			created = time.Unix(r.Created, 0).Format(time.RFC3339)
		}
		labels := r.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		health := parseHealthFromStatus(r.Status)
		out = append(out, Container{
			ID:         r.ID,
			Name:       name,
			Image:      r.Image,
			ImageID:    r.ImageID,
			Command:    r.Command,
			State:      r.State,
			Status:     r.Status,
			Created:    created,
			Ports:      ports,
			Networks:   networks,
			IPs:        ips,
			Mounts:     mounts,
			Project:    projectOf(labels),
			Service:    labels["com.docker.compose.service"],
			Labels:     labels,
			Health:     health,
			SizeRw:     r.SizeRw,
			SizeRootFs: r.SizeRootFs,
		})
		out[len(out)-1].ExplorerType = detectExplorer(out[len(out)-1])
	}
	return out, nil
}

func parseHealthFromStatus(status string) string {
	switch {
	case strings.Contains(status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(status, "(healthy)"):
		return "healthy"
	case strings.Contains(status, "(health: starting)"):
		return "starting"
	default:
		return ""
	}
}

// ContainerInspectSummary holds parsed inspect fields used for health, log rotation, and security auditing.
type ContainerInspectSummary struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Project      string            `json:"project"`
	Service      string            `json:"service"`
	Running      bool              `json:"running"`
	Restarting   bool              `json:"restarting"`
	OOMKilled    bool              `json:"oomKilled"`
	ExitCode     int               `json:"exitCode"`
	RestartCount int               `json:"restartCount"`
	Health       string            `json:"health"`
	StartedAt    time.Time         `json:"startedAt"`
	FinishedAt   time.Time         `json:"finishedAt"`
	LogPath      string            `json:"logPath"`
	LogDriver    string            `json:"logDriver"`
	LogOpts      map[string]string `json:"logOpts"`
	User         string            `json:"user"`
	Privileged   bool              `json:"privileged"`
	Ports        []Port            `json:"ports"`
	// A server, not a job that runs once: it publishes a port, has a healthcheck, or listens and is kept running.
	Serves bool `json:"serves"`
}

// ContainerInspectAPI inspects a container via GET /containers/{id}/json.
func (c *Client) ContainerInspectAPI(ctx context.Context, id string) (ContainerInspectSummary, error) {
	var raw struct {
		ID           string `json:"Id"`
		Name         string `json:"Name"`
		RestartCount int    `json:"RestartCount"`
		LogPath      string `json:"LogPath"`
		Config       struct {
			User         string                     `json:"User"`
			Labels       map[string]string          `json:"Labels"`
			ExposedPorts map[string]json.RawMessage `json:"ExposedPorts"`
			Healthcheck  *struct {
				Test []string `json:"Test"`
			} `json:"Healthcheck"`
		} `json:"Config"`
		HostConfig struct {
			RestartPolicy struct {
				Name string `json:"Name"`
			} `json:"RestartPolicy"`
			Privileged bool `json:"Privileged"`
			LogConfig  struct {
				Type   string            `json:"Type"`
				Config map[string]string `json:"Config"`
			} `json:"LogConfig"`
			PortBindings map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"PortBindings"`
		} `json:"HostConfig"`
		State struct {
			Running    bool   `json:"Running"`
			Restarting bool   `json:"Restarting"`
			OOMKilled  bool   `json:"OOMKilled"`
			ExitCode   int    `json:"ExitCode"`
			StartedAt  string `json:"StartedAt"`
			FinishedAt string `json:"FinishedAt"`
			Health     *struct {
				Status string `json:"Status"`
			} `json:"Health"`
		} `json:"State"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, &raw); err != nil {
		return ContainerInspectSummary{}, err
	}
	health := ""
	if raw.State.Health != nil {
		health = strings.ToLower(raw.State.Health.Status)
	}
	startedAt, _ := time.Parse(time.RFC3339Nano, raw.State.StartedAt)
	finishedAt, _ := time.Parse(time.RFC3339Nano, raw.State.FinishedAt)
	var ports []Port
	for key, bindings := range raw.HostConfig.PortBindings {
		privStr, proto, _ := strings.Cut(key, "/")
		priv, _ := strconv.Atoi(privStr)
		if proto == "" {
			proto = "tcp"
		}
		for _, b := range bindings {
			pub, _ := strconv.Atoi(b.HostPort)
			if pub > 0 {
				ports = append(ports, Port{Host: b.HostIP, Public: pub, Private: priv, Protocol: proto})
			}
		}
	}
	hc := raw.Config.Healthcheck
	return ContainerInspectSummary{
		Serves: len(raw.HostConfig.PortBindings) > 0 || hc != nil && len(hc.Test) > 0 && hc.Test[0] != "NONE" ||
			len(raw.Config.ExposedPorts) > 0 && (raw.HostConfig.RestartPolicy.Name == "always" || raw.HostConfig.RestartPolicy.Name == "unless-stopped"),
		ID:           raw.ID,
		Name:         strings.TrimPrefix(raw.Name, "/"),
		Project:      raw.Config.Labels["com.docker.compose.project"],
		Service:      raw.Config.Labels["com.docker.compose.service"],
		Running:      raw.State.Running,
		Restarting:   raw.State.Restarting,
		OOMKilled:    raw.State.OOMKilled,
		ExitCode:     raw.State.ExitCode,
		RestartCount: raw.RestartCount,
		Health:       health,
		StartedAt:    startedAt,
		FinishedAt:   finishedAt,
		LogPath:      raw.LogPath,
		LogDriver:    raw.HostConfig.LogConfig.Type,
		LogOpts:      raw.HostConfig.LogConfig.Config,
		User:         raw.Config.User,
		Privileged:   raw.HostConfig.Privileged,
		Ports:        ports,
	}, nil
}

// CPUSample is a container's cumulative CPU time and the host's, as one stats read gave them. CPU% is
// the change between two samples: see CPUPercent.
type CPUSample struct {
	Total  uint64 // the container's CPU time, ns
	System uint64 // the host's CPU time, ns
	CPUs   int
}

// CPUPercent is the container's CPU use between prev and cur, in percent of one CPU (as docker stats
// shows it); ok is false when the two do not make a valid interval (first sample, counter reset).
func CPUPercent(prev, cur CPUSample) (pct float64, ok bool) {
	if cur.Total < prev.Total || cur.System <= prev.System || prev.System == 0 {
		return 0, false
	}
	cpus := cur.CPUs
	if cpus <= 0 {
		cpus = 1
	}
	return float64(cur.Total-prev.Total) / float64(cur.System-prev.System) * float64(cpus) * 100.0, true
}

// ContainerStatsAPI reads one stats sample for a running container via GET
// /containers/{id}/stats?stream=false&one-shot=true. one-shot (API 1.41+) answers at once; without it
// the engine waits about two seconds to have a second sample, which made a pass over many containers
// take longer than its timeout. A one-shot sample has no precpu_stats, so CPU is 0 here unless an
// older engine (one that ignores one-shot) sent them: the caller computes it from its previous sample.
func (c *Client) ContainerStatsAPI(ctx context.Context, id, name string) (Stat, CPUSample, error) {
	var raw struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		CPUStats struct {
			CPUUsage struct {
				TotalUsage  uint64   `json:"total_usage"`
				PercpuUsage []uint64 `json:"percpu_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
			OnlineCPUs     int    `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		MemoryStats struct {
			Usage uint64            `json:"usage"`
			Limit uint64            `json:"limit"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
		Networks map[string]struct {
			RxBytes int64 `json:"rx_bytes"`
			TxBytes int64 `json:"tx_bytes"`
		} `json:"networks"`
		BlkioStats struct {
			IoServiceBytesRecursive []struct {
				Op    string `json:"op"`
				Value int64  `json:"value"`
			} `json:"io_service_bytes_recursive"`
		} `json:"blkio_stats"`
		PidsStats struct {
			Current int `json:"current"`
		} `json:"pids_stats"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/stats?stream=false&one-shot=true", nil, &raw); err != nil {
		return Stat{}, CPUSample{}, err
	}

	var cpuPct float64
	// precpu_stats are empty (zero) in a one-shot read: a delta from zero would be the container's
	// average since it started, not its use now.
	if raw.PreCPUStats.SystemCPUUsage > 0 &&
		raw.CPUStats.CPUUsage.TotalUsage > raw.PreCPUStats.CPUUsage.TotalUsage &&
		raw.CPUStats.SystemCPUUsage > raw.PreCPUStats.SystemCPUUsage {
		cpuDelta := float64(raw.CPUStats.CPUUsage.TotalUsage - raw.PreCPUStats.CPUUsage.TotalUsage)
		sysDelta := float64(raw.CPUStats.SystemCPUUsage - raw.PreCPUStats.SystemCPUUsage)
		cpus := raw.CPUStats.OnlineCPUs
		if cpus <= 0 {
			cpus = len(raw.CPUStats.CPUUsage.PercpuUsage)
		}
		if cpus <= 0 {
			cpus = 1
		}
		cpuPct = (cpuDelta / sysDelta) * float64(cpus) * 100.0
	}
	sample := CPUSample{Total: raw.CPUStats.CPUUsage.TotalUsage, System: raw.CPUStats.SystemCPUUsage, CPUs: raw.CPUStats.OnlineCPUs}
	if sample.CPUs <= 0 {
		sample.CPUs = len(raw.CPUStats.CPUUsage.PercpuUsage)
	}

	memUsage := raw.MemoryStats.Usage
	if inactive, ok := raw.MemoryStats.Stats["inactive_file"]; ok {
		if memUsage > inactive {
			memUsage -= inactive
		} else {
			memUsage = 0
		}
	} else if cache, ok := raw.MemoryStats.Stats["cache"]; ok {
		if memUsage > cache {
			memUsage -= cache
		} else {
			memUsage = 0
		}
	}
	var memPct float64
	if raw.MemoryStats.Limit > 0 {
		memPct = float64(memUsage) / float64(raw.MemoryStats.Limit) * 100.0
	}

	var rx, tx int64
	for _, n := range raw.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}
	var rd, wr int64
	for _, entry := range raw.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(entry.Op) {
		case "read":
			rd += entry.Value
		case "write":
			wr += entry.Value
		}
	}
	if name == "" {
		name = strings.TrimPrefix(raw.Name, "/")
	}
	if raw.ID != "" {
		id = raw.ID
	}
	return Stat{
		ID:         id,
		Name:       name,
		CPU:        cpuPct,
		Memory:     int64(memUsage),
		MemLimit:   int64(raw.MemoryStats.Limit),
		MemPercent: memPct,
		NetRx:      rx,
		NetTx:      tx,
		BlockRead:  rd,
		BlockWrite: wr,
		PIDs:       raw.PidsStats.Current,
	}, sample, nil
}

// dfAgain is the wait before the disk use is asked for again; the removal takes a moment.
var dfAgain = 200 * time.Millisecond

func goneMeanwhile(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "no such container") || strings.Contains(text, "snapshot") && strings.Contains(text, "not found")
}

// DiskUsageAPI reads GET /system/df and returns both summary usage rows and detailed objects.
func (c *Client) DiskUsageAPI(ctx context.Context) ([]Usage, Objects, error) {
	var raw struct {
		LayersSize int64 `json:"LayersSize"`
		Images     []struct {
			ID          string   `json:"Id"`
			RepoTags    []string `json:"RepoTags"`
			RepoDigests []string `json:"RepoDigests"`
			Created     int64    `json:"Created"`
			Size        int64    `json:"Size"`
			SharedSize  int64    `json:"SharedSize"`
			Containers  int      `json:"Containers"`
		} `json:"Images"`
		Containers []struct {
			ID         string `json:"Id"`
			State      string `json:"State"`
			SizeRw     int64  `json:"SizeRw"`
			SizeRootFs int64  `json:"SizeRootFs"`
		} `json:"Containers"`
		Volumes []struct {
			Name       string            `json:"Name"`
			Driver     string            `json:"Driver"`
			Mountpoint string            `json:"Mountpoint"`
			Labels     map[string]string `json:"Labels"`
			UsageData  *struct {
				Size     int64 `json:"Size"`
				RefCount int   `json:"RefCount"`
			} `json:"UsageData"`
		} `json:"Volumes"`
		BuildCache []struct {
			Size   int64 `json:"Size"`
			InUse  bool  `json:"InUse"`
			Shared bool  `json:"Shared"`
		} `json:"BuildCache"`
	}
	// As for the list of containers: one that is being removed (its layer goes first) fails the whole answer.
	err := c.DoJSON(ctx, http.MethodGet, "/system/df", nil, &raw)
	for try := 1; try < 4 && err != nil && goneMeanwhile(err); try++ {
		select {
		case <-ctx.Done():
			return nil, Objects{}, err
		case <-time.After(dfAgain):
		}
		err = c.DoJSON(ctx, http.MethodGet, "/system/df", nil, &raw)
	}
	if err != nil {
		return nil, Objects{}, err
	}

	var obj Objects
	var imgTotal, imgShared, imgReclaim int64
	var imgActive int
	for _, im := range raw.Images {
		repo, tag := "<none>", "<none>"
		if len(im.RepoTags) > 0 && im.RepoTags[0] != "<none>:<none>" {
			// The last colon: a registry's name can have one too (localhost:5000/web:1).
			repo = im.RepoTags[0]
			if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
				repo, tag = repo[:i], repo[i+1:]
			}
		}
		dangling := repo == "<none>" && tag == "<none>"
		unique := im.Size - im.SharedSize
		if unique < 0 {
			unique = 0
		}
		imgTotal += unique
		imgShared += im.SharedSize
		if im.Containers > 0 {
			imgActive++
		} else {
			imgReclaim += unique
		}
		created := ""
		if im.Created > 0 {
			created = time.Unix(im.Created, 0).Format(time.RFC3339)
		}
		obj.Images = append(obj.Images, Image{
			ID:         im.ID,
			Repository: repo,
			Tag:        tag,
			Created:    created,
			Size:       im.Size,
			Unique:     unique,
			Shared:     im.SharedSize,
			Containers: im.Containers,
			Dangling:   dangling,
		})
		if len(im.RepoTags) > 1 {
			obj.Images[len(obj.Images)-1].Tags = im.RepoTags
		}
		for _, d := range im.RepoDigests {
			if !strings.HasPrefix(d, "<none>") {
				obj.Images[len(obj.Images)-1].Digests = append(obj.Images[len(obj.Images)-1].Digests, d)
			}
		}
	}
	if raw.LayersSize > 0 {
		imgTotal = raw.LayersSize
	}

	var ctrTotal, ctrReclaim int64
	var ctrActive int
	for _, ct := range raw.Containers {
		ctrTotal += ct.SizeRw
		switch strings.ToLower(ct.State) {
		case "running", "paused", "restarting": // a clean-up leaves them
			ctrActive++
		default:
			ctrReclaim += ct.SizeRw
		}
	}

	var volTotal, volReclaim int64
	var volActive int
	for _, v := range raw.Volumes {
		var sz int64
		var links int
		if v.UsageData != nil {
			if v.UsageData.Size > 0 {
				sz = v.UsageData.Size
			}
			links = v.UsageData.RefCount
		}
		volTotal += sz
		if links > 0 {
			volActive++
		} else {
			volReclaim += sz
		}
		_, anon := v.Labels["com.docker.volume.anonymous"]
		obj.Volumes = append(obj.Volumes, Volume{
			Name:       v.Name,
			Driver:     v.Driver,
			Mountpoint: v.Mountpoint,
			Size:       sz,
			Links:      links,
			Anonymous:  anon || (len(v.Name) == 64 && isHex(v.Name)),
			Project:    v.Labels["com.docker.compose.project"],
		})
	}

	for _, bc := range raw.BuildCache {
		obj.BuildCache.Count++
		obj.BuildCache.Size += bc.Size
		if bc.InUse {
			obj.BuildCache.InUse++
		} else if !bc.Shared {
			obj.BuildCache.Reclaimable += bc.Size
		}
	}

	usage := []Usage{
		{Type: "Images", Count: len(raw.Images), Active: imgActive, Size: imgTotal, Reclaimable: minInt64(imgReclaim, imgTotal)},
		{Type: "Containers", Count: len(raw.Containers), Active: ctrActive, Size: ctrTotal, Reclaimable: ctrReclaim},
		{Type: "Local Volumes", Count: len(raw.Volumes), Active: volActive, Size: volTotal, Reclaimable: volReclaim},
		{Type: "Build Cache", Count: obj.BuildCache.Count, Active: obj.BuildCache.InUse, Size: obj.BuildCache.Size, Reclaimable: obj.BuildCache.Reclaimable},
	}
	return usage, obj, nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// ContainerActionAPI executes start, stop, restart, pause, unpause, kill, or remove via Engine API.
func (c *Client) ContainerActionAPI(ctx context.Context, action, id string) error {
	escID := url.PathEscape(id)
	switch action {
	case "start", "stop", "restart", "pause", "unpause", "kill":
		return c.DoJSON(ctx, http.MethodPost, "/containers/"+escID+"/"+action, nil, nil)
	case "remove":
		return c.DoJSON(ctx, http.MethodDelete, "/containers/"+escID+"?force=1&v=1", nil, nil)
	default:
		return fmt.Errorf("unknown action %q", action)
	}
}

// ContainerLogsAPI retrieves the last tail lines of logs with timestamps via Engine API.
func (c *Client) ContainerLogsAPI(ctx context.Context, id string, tail int) (string, error) {
	return c.ContainerLogsSince(ctx, id, tail, time.Time{})
}

// ContainerLogsSince includes the boundary so that entries sharing a timestamp survive polling.
func (c *Client) ContainerLogsSince(ctx context.Context, id string, tail int, since time.Time) (string, error) {
	path := fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&timestamps=1&tail=%d", url.PathEscape(id), tail)
	if !since.IsZero() {
		path += fmt.Sprintf("&since=%d.%09d", since.Unix(), since.Nanosecond())
	}
	resp, err := c.DoRaw(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return demuxDockerStream(data), nil
}

// InspectAPI returns raw JSON inspect output for container, image, volume, or network.
func (c *Client) InspectAPI(ctx context.Context, kind, id string) (string, error) {
	var path string
	switch kind {
	case "container":
		path = "/containers/" + url.PathEscape(id) + "/json"
	case "image":
		path = "/images/" + url.PathEscape(id) + "/json"
	case "volume":
		path = "/volumes/" + url.PathEscape(id)
	case "network":
		path = "/networks/" + url.PathEscape(id)
	default:
		return "", fmt.Errorf("unknown kind %q", kind)
	}
	var raw json.RawMessage
	if err := c.DoJSON(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return "", err
	}
	var out bytes.Buffer
	if json.Indent(&out, raw, "", "  ") == nil {
		return out.String(), nil
	}
	return string(raw), nil
}

// NetworksAPI lists networks via GET /networks.
func (c *Client) NetworksAPI(ctx context.Context) ([]Network, error) {
	var raw []struct {
		ID       string            `json:"Id"`
		Name     string            `json:"Name"`
		Driver   string            `json:"Driver"`
		Scope    string            `json:"Scope"`
		Created  string            `json:"Created"`
		Internal bool              `json:"Internal"`
		Labels   map[string]string `json:"Labels"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/networks", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Network, 0, len(raw))
	for _, r := range raw {
		out = append(out, Network{
			ID:       r.ID,
			Name:     r.Name,
			Driver:   r.Driver,
			Scope:    r.Scope,
			Created:  r.Created,
			Internal: r.Internal,
			Project:  r.Labels["com.docker.compose.project"],
			Builtin:  r.Name == "bridge" || r.Name == "host" || r.Name == "none",
		})
	}
	return out, nil
}

// RemoveImageAPI deletes an image via DELETE /images/{ref}.
func (c *Client) RemoveImageAPI(ctx context.Context, ref string, force bool) error {
	path := "/images/" + url.PathEscape(ref)
	if force {
		path += "?force=1"
	}
	return c.DoJSON(ctx, http.MethodDelete, path, nil, nil)
}

// RemoveVolumeAPI deletes a volume via DELETE /volumes/{name}.
func (c *Client) RemoveVolumeAPI(ctx context.Context, name string) error {
	return c.DoJSON(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil, nil)
}

// RemoveNetworkAPI deletes a network via DELETE /networks/{id}.
func (c *Client) RemoveNetworkAPI(ctx context.Context, id string) error {
	return c.DoJSON(ctx, http.MethodDelete, "/networks/"+url.PathEscape(id), nil, nil)
}

// PruneAPI runs Engine API prune endpoints and returns reclaimed space in bytes.
func (c *Client) PruneAPI(ctx context.Context, what string) (int64, error) {
	var path string
	switch what {
	case "containers":
		path = "/containers/prune"
	case "images":
		path = "/images/prune"
	case "images-all":
		path = `/images/prune?filters=` + url.QueryEscape(`{"dangling":["false"]}`)
	case "volumes":
		path = `/volumes/prune?filters=` + url.QueryEscape(`{"all":["true"]}`)
	case "networks":
		path = "/networks/prune"
	case "build-cache":
		path = "/build/prune?all=1"
	case "system":
		var total int64
		for _, sub := range []string{"containers", "networks", "images", "build-cache"} {
			n, err := c.PruneAPI(ctx, sub)
			if err != nil {
				return total, err
			}
			total += n
		}
		return total, nil
	default:
		return 0, fmt.Errorf("unknown prune %q", what)
	}
	var res struct {
		SpaceReclaimed int64 `json:"SpaceReclaimed"`
	}
	if err := c.DoJSON(ctx, http.MethodPost, path, nil, &res); err != nil {
		return 0, err
	}
	return res.SpaceReclaimed, nil
}

// EventsStream opens GET /events filtered by the supplied map. Caller must close the returned ReadCloser.
func (c *Client) EventsStream(ctx context.Context, filters map[string][]string) (io.ReadCloser, error) {
	path := "/events"
	if len(filters) > 0 {
		b, _ := json.Marshal(filters)
		path += "?filters=" + url.QueryEscape(string(b))
	}
	resp, err := c.DoRaw(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// demuxDockerStream strips Docker's 8-byte multiplexed stream headers if present.
func demuxDockerStream(data []byte) string {
	if len(data) < 8 {
		return string(data)
	}
	// Heuristic: multiplexed frames start with stream type 1 (stdout) or 2 (stderr) and bytes 1..3 == 0.
	if (data[0] != 1 && data[0] != 2) || data[1] != 0 || data[2] != 0 || data[3] != 0 {
		return string(data)
	}
	var out bytes.Buffer
	r := bufio.NewReader(bytes.NewReader(data))
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			break
		}
		sz := binary.BigEndian.Uint32(hdr[4:8])
		if sz == 0 {
			continue
		}
		if int(sz) > len(data) {
			return string(data)
		}
		buf := make([]byte, sz)
		if _, err := io.ReadFull(r, buf); err != nil {
			out.Write(buf)
			break
		}
		out.Write(buf)
	}
	return out.String()
}
