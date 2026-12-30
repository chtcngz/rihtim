package server

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/chtcngz/rihtim/internal/config"
)

// The checks, in the order they are made and shown. The window has their words and what to do.
const (
	System  = "system"  // Linux on a processor with images
	Docker  = "docker"  // the docker command
	Engine  = "engine"  // the engine runs
	Access  = "access"  // this user may use it, without sudo
	Compose = "compose" // docker compose, new enough
	Folder  = "folder"  // the workspaces' place
	Disk    = "disk"
	Ports   = "ports"  // a tunnel to a port there
	Switch  = "switch" // a tunnel back from there
	Key     = "key"    // logging in without the password
)

// All are the checks' names in their order.
var All = []string{System, Docker, Engine, Access, Compose, Folder, Disk, Ports, Switch, Key}

// What a check found.
const (
	OK   = "ok"
	Warn = "warn" // it works, with something to know
	Fail = "fail"
	Wait = "wait" // cannot be told before another one is right
)

// Check is one thing the server needs.
type Check struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`    // which of the faults it is
	Found string `json:"found,omitempty"`  // a version, a size, a path
	Needs string `json:"needs,omitempty"`  // what it has to be
	Said  string `json:"detail,omitempty"` // the server's own words
}

// Report is what the checks found.
type Report struct {
	OS     string  `json:"os"`
	Checks []Check `json:"checks"`
	Ready  bool    `json:"ready"`
	// The engine's socket there, for the connection to it.
	Socket string `json:"socket"`
}

const (
	lowDisk     = 10 << 20 // KB
	lookTimeout = time.Minute
)

// look tells what is there, a name=value line each. It changes nothing.
const look = `LC_ALL=C; export LC_ALL
PATH="$PATH:/usr/local/bin:/usr/bin:/bin:/snap/bin"; export PATH
say() { printf '%s=%s\n' "$1" "$(printf '%s' "$2" | tr '\r\n' '  ' | cut -c1-600)"; }
soon() { if command -v timeout >/dev/null 2>&1; then timeout 15 "$@"; else "$@"; fi; }
say kernel "$(uname -s)"
say arch "$(uname -m)"
say os "$(. /etc/os-release 2>/dev/null; echo "$PRETTY_NAME")"
say home "$HOME"
[ -w "$HOME" ] && say writable yes
command -v tar >/dev/null 2>&1 && say tar yes
say free "$(df -Pk "$HOME" 2>/dev/null | awk 'NR==2{print $4}')"
if command -v docker >/dev/null 2>&1; then
  say docker "$(docker --version 2>&1)"
  host="$DOCKER_HOST"
  [ -n "$host" ] || host="$(docker context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null)"
  say host "$host"
  sock="${host#unix://}"
  [ -S "$sock" ] && say socket "$sock"
  if v="$(soon docker version --format '{{.Server.Version}}' 2>&1)"; then
    say server "$v"
    root="$(soon docker info --format '{{.DockerRootDir}}' 2>/dev/null)"
    say dockerfree "$(df -Pk "$root" 2>/dev/null | awk 'NR==2{print $4}')"
  else
    say refusal "$v"
  fi
  if v="$(docker compose version --short 2>&1)"; then say compose "$v"; else say nocompose "$v"; fi
fi
say end yes
`

func facts(out string) map[string]string {
	m := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "="); ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

// Look makes the checks one after the other; each is told as soon as it is known.
func Look(ctx context.Context, c *Conn, tell func(Check)) (Report, error) {
	ctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	out, err := c.run(ctx, look)
	f := facts(out)
	if err != nil || f["end"] == "" {
		if err == nil {
			err = errors.New("the server's shell gave no answer")
		}
		return Report{}, err
	}
	r := Report{OS: f["os"], Ready: true, Socket: f["socket"]}
	add := func(k Check) {
		r.Checks = append(r.Checks, k)
		if k.State == Fail || k.State == Wait {
			r.Ready = false
		}
		if tell != nil {
			tell(k)
		}
	}
	for _, k := range judge(f) {
		add(k)
	}
	add(ports(ctx, c, f["socket"]))
	add(back(ctx, c, f["home"]))
	key := Check{ID: Key, State: OK}
	if !c.Key {
		key.State = Fail
	}
	add(key)
	return r, nil
}

// judge makes the checks that the facts alone answer.
func judge(f map[string]string) []Check {
	system := Check{ID: System, State: OK, Found: strings.TrimSpace(f["os"] + " · " + f["arch"])}
	switch {
	case f["kernel"] != "Linux":
		system.State, system.Why, system.Found = Fail, "notlinux", f["kernel"]
	case f["arch"] != "x86_64" && f["arch"] != "aarch64":
		system.State, system.Why = Fail, "arch"
	}

	cli, engine := Check{ID: Docker, State: OK, Found: clientVersion(f["docker"])}, Check{ID: Engine, State: OK, Found: f["server"]}
	access, compose := Check{ID: Access, State: OK}, Check{ID: Compose, State: OK, Found: strings.TrimPrefix(f["compose"], "v")}
	refusal := strings.ToLower(f["refusal"])
	switch {
	case f["docker"] == "":
		cli.State = Fail
		engine.State, access.State, compose.State = Wait, Wait, Wait
	case f["server"] != "":
		if f["socket"] == "" { // it answers, but over the network
			access.State, access.Why, access.Said = Fail, "elsewhere", f["host"]
		}
	case strings.Contains(refusal, "permission denied"):
		access.State, access.Why, access.Said = Fail, "group", f["refusal"]
	default:
		engine.State, engine.Said, access.State = Fail, f["refusal"], Wait
	}
	if f["docker"] != "" {
		old, needs := config.ComposeIsOld(f["compose"])
		compose.Needs = needs
		if f["compose"] == "" {
			compose.State, compose.Why, compose.Said = Fail, "missing", f["nocompose"]
		} else if old {
			compose.State, compose.Why = Fail, "old"
		}
	}

	folder := Check{ID: Folder, State: OK, Found: f["home"]}
	if f["writable"] == "" {
		folder.State, folder.Why = Fail, "readonly"
	} else if f["tar"] == "" {
		folder.State, folder.Why = Fail, "tar"
	}

	// The fuller of the two drives says when it gets tight.
	disk := Check{ID: Disk, State: OK, Needs: strconv.Itoa(lowDisk)}
	free := -1
	for _, k := range []string{"free", "dockerfree"} {
		if n, err := strconv.Atoi(f[k]); err == nil && (free < 0 || n < free) {
			free = n
		}
	}
	if free >= 0 {
		disk.Found = strconv.Itoa(free)
	}
	if free < lowDisk {
		disk.State = Warn
	}
	return []Check{system, cli, engine, access, compose, folder, disk}
}

// clientVersion is 29.1.3 of "Docker version 29.1.3, build f52814d".
func clientVersion(s string) string {
	_, v, ok := strings.Cut(s, "version ")
	if !ok {
		return s
	}
	v, _, _ = strings.Cut(v, ",")
	return v
}

func prohibited(err error) bool {
	var e *ssh.OpenChannelError
	return errors.As(err, &e) && e.Reason == ssh.Prohibited
}

// ports tries the way to ports there and to the engine's socket. That nothing listens on port 1 is no
// fault: the server tried it, so it lets tunnels through.
func ports(ctx context.Context, c *Conn, socket string) Check {
	k := Check{ID: Ports, State: OK}
	conn, err := c.DialContext(ctx, "tcp", "127.0.0.1:1")
	if err == nil {
		_ = conn.Close()
	} else if prohibited(err) {
		k.State, k.Why, k.Said = Fail, "tcp", err.Error()
		return k
	}
	if socket == "" {
		return k
	}
	conn, err = c.DialContext(ctx, "unix", socket)
	if err == nil {
		_ = conn.Close()
	} else if prohibited(err) {
		k.State, k.Why, k.Said = Fail, "socket", err.Error()
	}
	return k
}

// back tries the way from there to this computer: a socket file in the home folder that the server
// listens on for us. Unlike a port it needs no setting of the server, passes no firewall and is open to
// this user alone.
func back(ctx context.Context, c *Conn, home string) Check {
	k := Check{ID: Switch, State: OK}
	name := home + "/.rihtim-check-" + strconv.FormatInt(time.Now().UnixNano(), 36) + ".sock"
	type listening struct {
		l   net.Listener
		err error
	}
	done := make(chan listening, 1)
	go func() {
		l, err := c.ListenUnix(name)
		done <- listening{l, err}
	}()
	select {
	case got := <-done:
		if got.err != nil {
			k.State, k.Said = Fail, got.err.Error()
			return k
		}
		_ = got.l.Close()
		_, _ = c.run(ctx, "rm -f '"+strings.ReplaceAll(name, "'", `'\''`)+"'\n") // the server leaves the file
	case <-ctx.Done():
		k.State, k.Said = Fail, ctx.Err().Error()
	}
	return k
}

// Endpoint is the server's engine as a Docker environment's address.
func (l Login) Endpoint() string {
	return (&url.URL{Scheme: "ssh", User: url.User(l.user()), Host: l.Addr()}).String()
}
