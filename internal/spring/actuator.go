package spring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// What a service's Actuator gives.
const (
	Ready    = "ready"    // its loggers can be read
	Closed   = "closed"   // it answers, its loggers are not opened
	Login    = "login"    // it asks for a login
	Missing  = "missing"  // nothing answers as an Actuator
	Starting = "starting" // nothing listens yet
)

// Target is a service to look at.
type Target struct {
	Key string // of the workspace and the service: what is remembered belongs to it
	ID  string // of the container or process now
	Env map[string]string
	// Ports it is known to listen on. A container is asked for its others, unless Known: it has the
	// computer's network, whose other ports are not its own.
	Ports []int
	Known bool
	// When it started, if known.
	Started time.Time
}

type endpoint struct {
	port int
	base string
}

type client struct {
	http       *http.Client
	user, pass string
	token      string // in place of a user
}

const (
	answerLimit = 16 << 20
	answerTime  = 6 * time.Second
)

func newClient(w Way, user, pass string) *client {
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(port)
			if err != nil {
				return nil, err
			}
			return w.Dial(ctx, n)
		},
		// Under the 20 s after which Tomcat closes one, so that none is used as it closes.
		IdleConnTimeout: 15 * time.Second,
		MaxConnsPerHost: 2,
	}
	return &client{http: &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, user: user, pass: pass}
}

func (c *client) call(ctx context.Context, e endpoint, method, p string, body any) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost:"+strconv.Itoa(e.port)+e.base+p, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, answerLimit))
	return res.StatusCode, data, err
}

// candidates are where an Actuator may be, the likely places first.
func candidates(t Target, listening []int) []endpoint {
	num := func(k string) int { n, _ := strconv.Atoi(strings.TrimSpace(t.Env[k])); return n }
	management := num("MANAGEMENT_SERVER_PORT")
	debug := debugPorts(t.Env)
	var ports []int
	add := func(p int) {
		if p > 0 && p < 65536 && !slices.Contains(ports, p) && !slices.Contains(debug, p) && (len(listening) == 0 || slices.Contains(listening, p)) {
			ports = append(ports, p)
		}
	}
	add(management)
	add(num("SERVER_PORT"))
	for _, p := range t.Ports {
		add(p)
	}
	if !t.Known {
		for _, p := range listening {
			add(p)
		}
	}
	base := clean(t.Env["MANAGEMENT_ENDPOINTS_WEB_BASE_PATH"], "/actuator")
	context := clean(t.Env["SERVER_SERVLET_CONTEXT_PATH"], "")
	var out []endpoint
	for _, p := range ports {
		if context != "" && p != management {
			out = append(out, endpoint{p, context + base})
		}
		out = append(out, endpoint{p, base})
	}
	return out
}

func clean(p, or string) string {
	if p = strings.TrimSpace(p); p == "" {
		return or
	}
	if p = path.Clean("/" + p); p == "/" {
		return ""
	}
	return p
}

var debugAddress = regexp.MustCompile(`address=(?:[^,\s]*:)?(\d+)`)

// debugPorts are the Java debugger's: a request sent there is an error in the service's log.
func debugPorts(env map[string]string) []int {
	out := []int{5005}
	for _, v := range env {
		for _, m := range debugAddress.FindAllStringSubmatch(v, -1) {
			if p, err := strconv.Atoi(m[1]); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// bootTime is how long a service may take from its first port to its Actuator's own.
const bootTime = 2 * time.Minute

// booting: the port its Actuator is set to is not there yet, and it started only now.
func booting(t Target, listening []int) bool {
	port, _ := strconv.Atoi(strings.TrimSpace(t.Env["MANAGEMENT_SERVER_PORT"]))
	return port > 0 && !t.Known && !slices.Contains(listening, port) && time.Since(t.Started) < bootTime
}

// find looks for the Actuator, and tells what it gives there.
func (c *client) find(ctx context.Context, t Target, listening []int) (endpoint, string) {
	var at endpoint
	state := Missing
	for _, e := range candidates(t, listening) {
		s := c.ask(ctx, e)
		if s == Ready {
			return e, s
		}
		if state == Missing && s != Missing {
			at, state = e, s
		}
		if ctx.Err() != nil {
			break
		}
	}
	return at, state
}

func (c *client) ask(ctx context.Context, e endpoint) string {
	code, body, err := c.call(ctx, e, http.MethodGet, "/loggers/ROOT", nil)
	if err != nil {
		return Missing
	}
	var level struct{ EffectiveLevel string }
	switch {
	case code == http.StatusOK && json.Unmarshal(body, &level) == nil && level.EffectiveLevel != "":
		return Ready
	case code == http.StatusUnauthorized, code == http.StatusForbidden, code == http.StatusFound:
		// Any address of an app behind a login says so: only an Actuator's health is asked too.
		return Login
	}
	code, body, err = c.call(ctx, e, http.MethodGet, "/health", nil)
	var health struct{ Status string }
	if err == nil && (code == http.StatusOK || code == http.StatusServiceUnavailable) && json.Unmarshal(body, &health) == nil && health.Status != "" {
		return Closed
	}
	return Missing
}

// Logger is one of the service's: Configured is "" when it takes its parent's level.
type Logger struct {
	Name       string `json:"name"`
	Configured string `json:"configured"`
	Level      string `json:"level"`
}

func (c *client) loggers(ctx context.Context, e endpoint) ([]Logger, error) {
	code, body, err := c.call(ctx, e, http.MethodGet, "/loggers", nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Loggers map[string]struct{ ConfiguredLevel, EffectiveLevel string }
	}
	if code != http.StatusOK {
		return nil, answered(code)
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	out := make([]Logger, 0, len(raw.Loggers))
	for name, l := range raw.Loggers {
		out = append(out, Logger{name, l.ConfiguredLevel, l.EffectiveLevel})
	}
	slices.SortFunc(out, func(a, b Logger) int {
		if (a.Name == "ROOT") != (b.Name == "ROOT") {
			if a.Name == "ROOT" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// Levels a logger can be set to.
var Levels = []string{"OFF", "ERROR", "WARN", "INFO", "DEBUG", "TRACE"}

// set gives a logger a level, "" its parent's.
func (c *client) set(ctx context.Context, e endpoint, name, level string) error {
	if name == "" || level != "" && !slices.Contains(Levels, level) {
		return errors.New("not a logger and a level")
	}
	body := map[string]string{}
	if level != "" {
		body["configuredLevel"] = level
	}
	code, _, err := c.call(ctx, e, http.MethodPost, "/loggers/"+url.PathEscape(name), body)
	switch {
	case err != nil:
		return err
	case code == http.StatusUnauthorized, code == http.StatusForbidden, code == http.StatusFound:
		return errors.New(i18n.T("The service's own security refuses the change: let POST requests to /actuator/loggers through in its Spring Security settings"))
	case code/100 != 2:
		return answered(code)
	}
	return nil
}

func answered(code int) error { return errors.New(i18n.F("The service answered HTTP %d", code)) }
