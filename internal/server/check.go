package server

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// The checks, in the order they are made and shown. The window has their words and what to do.
const (
	System = "system" // Linux on a processor with images
	Docker = "docker" // the docker command
	Engine = "engine" // the engine runs
	Access = "access" // this user may use it, without sudo
	Images = "images" // the way to Docker Hub
	Folder = "folder" // the workspaces' place
	Disk   = "disk"
	Ports  = "ports" // a tunnel to Docker and the ports there
	Key    = "key"   // logging in without the password
)

// All are the checks' names in their order.
var All = []string{System, Docker, Engine, Access, Images, Folder, Disk, Ports, Key}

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
	fullDisk    = 1 << 20
	oldEngine   = 25 // the first whose API today's docker command speaks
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
  say where "$(readlink -f "$(command -v docker)")"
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
  mine="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/docker.sock"
  [ -S "$mine" ] && say rootless "$mine"
  say linger "$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null)"
  say mirror "$(soon docker info --format '{{.HTTPSProxy}}{{range .RegistryConfig.Mirrors}}{{.}}{{end}}' 2>/dev/null)"
fi
getent group docker >/dev/null 2>&1 && say group yes
hub=https://registry-1.docker.io/v2/
if command -v curl >/dev/null 2>&1; then
  say hub "$(curl -s -o /dev/null -m 8 -w '%{http_code}' "$hub" 2>/dev/null)"
elif command -v wget >/dev/null 2>&1; then
  say hub "$(wget -S -q -T 8 -t 1 -O /dev/null "$hub" 2>&1 | awk '/HTTP\//{print $2; exit}')"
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
	if err != nil && strings.Contains(strings.ToLower(err.Error()+out), "password") && f["end"] == "" {
		return Report{}, &Error{Why: Expired, Err: err}
	}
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
	access := Check{ID: Access, State: OK}
	refusal := strings.ToLower(f["refusal"])
	snap := strings.HasPrefix(f["where"], "/snap/") || f["where"] == "/usr/bin/snap"
	switch {
	case f["docker"] == "":
		cli.State = Fail
		engine.State, access.State = Wait, Wait
	case strings.Contains(strings.ToLower(f["docker"]), "podman"):
		cli.State, cli.Why, cli.Found = Fail, "podman", "Podman"
		engine.State, access.State, engine.Found = Wait, Wait, ""
	case f["server"] != "":
		if f["socket"] == "" { // it answers, but over the network
			access.State, access.Why, access.Said = Fail, "elsewhere", f["host"]
		}
		if major, _, _ := strings.Cut(f["server"], "."); atoi(major) > 0 && atoi(major) < oldEngine {
			engine.State, engine.Why, engine.Needs = Warn, "old", strconv.Itoa(oldEngine)
		} else if f["rootless"] != "" && f["socket"] == f["rootless"] && f["linger"] == "no" {
			engine.State, engine.Why = Warn, "linger"
		}
	case strings.Contains(refusal, "permission denied") && snap:
		access.State, access.Why, access.Said = Fail, "snapgroup", f["refusal"]
	case strings.Contains(refusal, "permission denied"):
		access.State, access.Why, access.Said = Fail, "group", f["refusal"]
	case f["rootless"] != "" && f["socket"] != f["rootless"]:
		access.State, access.Why, access.Said = Fail, "rootless", f["refusal"]
	default:
		engine.State, engine.Said, access.State = Fail, f["refusal"], Wait
		if snap {
			engine.Why = "snap"
		}
	}
	if snap && cli.State == OK {
		cli.State, cli.Why = Warn, "snap"
	}

	// No fault: images may be there already, or come from a registry of one's own.
	images := Check{ID: Images, State: OK}
	if code := atoi(f["hub"]); code == 0 && f["mirror"] == "" {
		images.State, images.Why = Warn, "closed"
		if _, tried := f["hub"]; !tried {
			images.Why = "untried"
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
	switch {
	case free >= 0 && free < fullDisk:
		disk.State, disk.Why = Fail, "full"
	case free < lowDisk:
		disk.State = Warn
	}
	return []Check{system, cli, engine, access, images, folder, disk}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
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

// Endpoint is the server's engine as a Docker environment's address.
func (l Login) Endpoint() string {
	return (&url.URL{Scheme: "ssh", User: url.User(l.user()), Host: l.Addr()}).String()
}
