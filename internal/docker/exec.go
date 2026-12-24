package docker

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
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

// host is the engine's address: active context if non-local, else DOCKER_HOST or current CLI context.
func host(ctx context.Context) (string, error) {
	if act := DefaultManager().Active(); act.Type != ContextLocal && act.Host != "" {
		return act.Host, nil
	}
	if h := os.Getenv("DOCKER_HOST"); h != "" {
		return h, nil
	}
	out, err := output(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return defaultHost, nil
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
	if cl := DefaultManager().ActiveClient(); cl != nil && cl.EffectiveHost() == h {
		return cl.Dial(ctx)
	}
	return localClient(h).Dial(ctx)
}

// engine is an HTTP client of the engine's API.
type engine struct {
	host   string
	client *http.Client
	raw    *Client
}

func newEngine(ctx context.Context) (*engine, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil && cl.Context().Type != ContextLocal {
		return cl.engine(), nil
	}
	h, err := host(ctx)
	if err != nil {
		return nil, err
	}
	cl := localClient(h)
	return &engine{host: h, client: cl.httpClient, raw: cl}, nil
}

func (c *Client) engine() *engine {
	return &engine{host: c.EffectiveHost(), client: c.httpClient, raw: c}
}

// localClients keeps one Client per local engine address, so that exec sessions and file reads reuse
// its pooled connections: a Client for each call left its idle connections (and their goroutines)
// open for a minute each.
var localClients sync.Map // host -> *Client

func localClient(h string) *Client {
	if v, ok := localClients.Load(h); ok {
		return v.(*Client)
	}
	// When two calls race, the one stored first wins; the other Client has made no connection yet.
	cfg := DockerContext{Host: h, Type: inferContextType(h, false)}
	if h == os.Getenv("DOCKER_HOST") {
		cfg.Type = ContextLocal // with the TLS settings that go with it
	}
	v, _ := localClients.LoadOrStore(h, NewClient(cfg))
	return v.(*Client)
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
var plainShells = map[string]string{
	"auto": `if command -v bash >/dev/null 2>&1; then exec bash -l; elif command -v ash >/dev/null 2>&1; then exec ash -l; else exec sh; fi`,
	"bash": "exec bash -l",
	"zsh":  "exec zsh -l",
	"ash":  "exec ash -l",
	"sh":   "exec sh",
}

// With a colored prompt ash and sh start as interactive shells, not login ones: a login shell's
// /etc/profile sets its own PS1 (Alpine's does). bash keeps its profile: PROMPT_COMMAND puts the
// prompt back before each line.
var shells = map[string]string{
	"auto": `if command -v bash >/dev/null 2>&1; then exec bash -l; elif command -v ash >/dev/null 2>&1; then exec ash; else exec sh; fi`,
	"bash": "exec bash -l",
	"zsh":  "exec zsh -l",
	"ash":  "exec ash",
	"sh":   "exec sh",
}

// promptPrelude sets a quiet colored prompt: user@host in green, the directory in blue, the sign
// dim, and what is typed a little brighter (bash 4.4+, which resets it before the output with PS0).
// busybox gets its prompt escapes; dash, which has none, the same colors spelt out.
const promptPrelude = `e=$(printf '\033')
u=$(id -un 2>/dev/null || whoami 2>/dev/null || echo "${USER:-?}")
h=$(hostname 2>/dev/null || echo "$HOSTNAME")
if [ "$(id -u 2>/dev/null)" = 0 ]; then p='#'; else p='$'; fi
if command -v bash >/dev/null 2>&1; then
  RIHTIM_PS1='\[\e[32m\]\u@\h\[\e[0m\]:\[\e[34m\]\w\[\e[0m\]\[\e[90m\]\$\[\e[0m\] '
  RIHTIM_PS0=''
  if bash -c '[ "${BASH_VERSINFO[0]}${BASH_VERSINFO[1]}" -ge 44 ]' 2>/dev/null; then
    RIHTIM_PS1="$RIHTIM_PS1"'\[\e[1;97m\]'
    RIHTIM_PS0='\e[0m'
  fi
  export RIHTIM_PS1 RIHTIM_PS0
  export PROMPT_COMMAND='PS1=$RIHTIM_PS1; PS0=$RIHTIM_PS0'
fi
if sh --help 2>&1 | grep -q BusyBox; then
  PS1="\[$e[32m\]\u@\h\[$e[0m\]:\[$e[34m\]\w\[$e[0m\]\[$e[90m\]$p\[$e[0m\] "
else
  PS1="$e[32m$u@$h$e[0m:$e[34m\$PWD$e[0m$e[90m$p$e[0m "
fi
export PS1
`

// Session is a shell running in a container over a TTY.
type Session struct {
	e         *engine
	execID    string
	container string
	shell     string // the container's shell, and the PATH it needs (shellIn)
	paths     string
	// mark is the value of RIHTIM_SESSION in the shell's environment, which its children inherit:
	// Close finds the processes the session left by it.
	mark string
	conn net.Conn
	r    io.Reader
	once sync.Once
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
	// Plain leaves the prompt as the image sets it, with no colors of Rıhtım's.
	Plain bool `json:"plain"`
}

func Exec(ctx context.Context, container string, o ExecOptions) (*Session, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return nil, err
	}
	script := o.Command
	if script == "" {
		set := shells
		if o.Plain {
			set = plainShells
		}
		script = set[o.Shell]
		if script == "" {
			script = set["auto"]
		}
		if !o.Plain {
			script = promptPrelude + script
		}
	}
	mark := sessionMark()
	shell, paths := e.shellIn(ctx, url.PathEscape(container))
	env := []string{"TERM=xterm-256color", "COLORTERM=truecolor", "LANG=C.UTF-8", sessionEnv + "=" + mark}
	if paths != "" {
		env = append(env, "PATH="+paths)
	}
	create := map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true,
		"Cmd":         []string{shell, "-c", script},
		"Env":         env,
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
	var conn net.Conn
	if e.raw != nil {
		conn, err = e.raw.Dial(ctx)
	} else {
		conn, err = dial(ctx, e.host)
	}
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
	s := &Session{e: e, execID: created.ID, container: container, shell: shell, paths: paths, mark: mark, conn: conn, r: br}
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

// Close ends the session. Closing the connection alone leaves the shell running in the container
// (the engine keeps its TTY open), and with it every program started from it: so, if the shell still
// runs, its processes are sent SIGHUP, as a terminal that closes does, in the background.
func (s *Session) Close() error {
	var err error
	s.once.Do(func() {
		err = s.conn.Close()
		if s.mark != "" && s.container != "" {
			go s.hangUp()
		}
	})
	return err
}

// CloseWait is Close, waiting (up to 5 s) for the hang-up to be sent: for when the app quits and a
// goroutine would not get to run.
func (s *Session) CloseWait() {
	s.once.Do(func() {
		_ = s.conn.Close()
		if s.mark != "" && s.container != "" {
			s.hangUp()
		}
	})
}

// sessionEnv names the variable that marks a session's processes.
const sessionEnv = "RIHTIM_SESSION"

func sessionMark() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// hangUpScript sends SIGHUP to every process whose environment holds RIHTIM_SESSION=<mark> ($1): the
// session's shell and what it started. Only /bin/sh, grep and kill are needed, as busybox has them.
const hangUpScript = `for p in /proc/[0-9]*; do grep -q "` + sessionEnv + `=$1" "$p/environ" 2>/dev/null && kill -HUP "${p#/proc/}" 2>/dev/null; done; exit 0`

func (s *Session) hangUp() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var st struct{ Running bool }
	if err := s.e.get(ctx, "/exec/"+s.execID+"/json", &st); err != nil || !st.Running {
		return // ended by itself (exit), or the container is gone
	}
	// As root, to reach processes of any user the session switched to (su, sudo).
	var created struct {
		ID string `json:"Id"`
	}
	create := map[string]any{
		"Cmd":  []string{cmp.Or(s.shell, "/bin/sh"), "-c", hangUpScript, "hangup", s.mark},
		"User": "0",
	}
	if s.paths != "" {
		create["Env"] = []string{"PATH=" + s.paths}
	}
	if err := s.e.post(ctx, "/containers/"+url.PathEscape(s.container)+"/exec", create, &created); err != nil {
		return
	}
	_ = s.e.post(ctx, "/exec/"+created.ID+"/start", map[string]any{"Detach": true}, nil)
}
