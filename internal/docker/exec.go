package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

// A shell in a container needs a TTY, which docker exec -it cannot have without a terminal of its
// own (the desktop app has none). So the engine's API is spoken directly: an exec is created with
// Tty, started over a hijacked connection that then carries the terminal's bytes both ways, and
// resized as the window is.

// host is the engine's address, as the docker CLI would use it: DOCKER_HOST, else the current
// context's endpoint.
func host(ctx context.Context) (string, error) {
	if h := os.Getenv("DOCKER_HOST"); h != "" {
		return h, nil
	}
	out, err := output(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return "", err
	}
	if h := strings.TrimSpace(out); h != "" {
		return h, nil
	}
	return defaultHost, nil
}

// Host is the engine's address the docker CLI uses (DOCKER_HOST, else the current context's).
func Host(ctx context.Context) (string, error) { return host(ctx) }

// Socket is the engine's unix socket on this computer when containers can mount it as it is: a
// Linux engine, rootless ones included. Empty for Docker Desktop (it maps /var/run/docker.sock to
// its engine itself, and its own sockets cannot be mounted) and for remote engines.
func Socket(ctx context.Context) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	h, err := host(ctx)
	if err != nil {
		return ""
	}
	u, err := url.Parse(h)
	if err != nil || u.Scheme != "unix" || u.Path == "" || strings.Contains(u.Path, "/.docker/") {
		return ""
	}
	return u.Path
}

func dial(ctx context.Context, h string) (net.Conn, error) {
	u, err := url.Parse(h)
	if err != nil {
		return nil, fmt.Errorf("docker host %q: %w", h, err)
	}
	var d net.Dialer
	switch u.Scheme {
	case "unix":
		return d.DialContext(ctx, "unix", u.Path)
	case "npipe":
		return dialPipe(ctx, strings.ReplaceAll(u.Path, "/", `\`))
	case "tcp", "http":
		return d.DialContext(ctx, "tcp", u.Host)
	}
	return nil, fmt.Errorf("docker host %q: only unix, npipe and plain tcp are supported for terminals", h)
}

// engine is an HTTP client of the engine's API.
type engine struct {
	host   string
	client *http.Client
}

func newEngine(ctx context.Context) (*engine, error) {
	h, err := host(ctx)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, h) }}
	return &engine{host: h, client: &http.Client{Transport: tr}}, nil
}

func (e *engine) post(ctx context.Context, path string, body, into any) error {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return e.do(req, into)
}

func (e *engine) get(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	return e.do(req, into)
}

func (e *engine) do(req *http.Request, into any) error {
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var msg struct{ Message string }
		if json.Unmarshal(data, &msg) == nil && msg.Message != "" {
			return fmt.Errorf("%s", msg.Message)
		}
		return fmt.Errorf("docker: %s", resp.Status)
	}
	if into != nil && len(data) > 0 {
		return json.Unmarshal(data, into)
	}
	return nil
}

// Shells, in the order "auto" tries them.
var shells = map[string]string{
	"auto": `if command -v bash >/dev/null 2>&1; then exec bash -l; elif command -v ash >/dev/null 2>&1; then exec ash -l; else exec sh; fi`,
	"bash": "exec bash -l",
	"zsh":  "exec zsh -l",
	"ash":  "exec ash -l",
	"sh":   "exec sh",
}

// Session is a shell running in a container over a TTY.
type Session struct {
	e      *engine
	execID string
	conn   net.Conn
	r      io.Reader
	once   sync.Once
}

// ExecOptions say what to run: a shell (auto, bash, zsh, ash, sh) or a command of its own, as a
// user (empty: the container's), in a directory (empty: the container's).
type ExecOptions struct {
	Shell   string `json:"shell"`
	Command string `json:"command"`
	User    string `json:"user"`
	Dir     string `json:"dir"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

func Exec(ctx context.Context, container string, o ExecOptions) (*Session, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return nil, err
	}
	script := o.Command
	if script == "" {
		script = shells[o.Shell]
		if script == "" {
			script = shells["auto"]
		}
	}
	create := map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true,
		"Cmd":         []string{"/bin/sh", "-c", script},
		"Env":         []string{"TERM=xterm-256color", "COLORTERM=truecolor", "LANG=C.UTF-8"},
		"ConsoleSize": []int{max(o.Rows, 1), max(o.Cols, 1)},
	}
	if o.User != "" {
		create["User"] = o.User
	}
	if o.Dir != "" {
		create["WorkingDir"] = o.Dir
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := e.post(ctx, "/containers/"+url.PathEscape(container)+"/exec", create, &created); err != nil {
		return nil, err
	}

	// Start, hijacking the connection: after 101 it carries the TTY's raw bytes.
	conn, err := dial(ctx, e.host)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{"Detach": false, "Tty": true, "ConsoleSize": []int{max(o.Rows, 1), max(o.Cols, 1)}})
	req, _ := http.NewRequest(http.MethodPost, "http://docker/exec/"+created.ID+"/start", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		conn.Close()
		return nil, fmt.Errorf("starting the shell: %s %s", resp.Status, strings.TrimSpace(string(data)))
	}
	s := &Session{e: e, execID: created.ID, conn: conn, r: br}
	if o.Cols > 0 && o.Rows > 0 {
		_ = s.Resize(o.Cols, o.Rows)
	}
	return s, nil
}

func (s *Session) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *Session) Write(p []byte) (int, error) { return s.conn.Write(p) }

func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.e.post(ctx, fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", s.execID, rows, cols), nil, nil)
}

// ExitCode is the shell's exit code once it has ended; -1 if it is unknown.
func (s *Session) ExitCode() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var st struct {
		Running  bool
		ExitCode int
	}
	if err := s.e.get(ctx, "/exec/"+s.execID+"/json", &st); err != nil || st.Running {
		return -1
	}
	return st.ExitCode
}

func (s *Session) Close() error {
	var err error
	s.once.Do(func() { err = s.conn.Close() })
	return err
}
