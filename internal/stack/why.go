package stack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// Why is Rıhtım's own answer to "why does this service not work": found from the container, the
// services it waits for and its log, with the lines that show it. It is made here, not left to who
// asks: a small language model tells it well but does not find it.
type Why struct {
	Service string `json:"service"`
	Working bool   `json:"working"`
	State   string `json:"state"`
	// The service the fault is in, where it is another one.
	Origin string `json:"origin,omitempty"`
	// "" when it was not found: Lines are then what there is to go by.
	Cause string `json:"cause"`
	// A sign in the log is not always the reason: false is told with "probably".
	Certain bool `json:"certain"`
	// From the log or from Docker, as they are.
	Lines  []string `json:"lines"`
	Advice []string `json:"advice"`
	// Docker's timestamp of the log line that shows it, "" when it is not from the log.
	At string `json:"at,omitempty"`
	// From the service asked about to the one the fault is in.
	Path []string `json:"path,omitempty"`
}

type containerFacts struct {
	exit     int
	oom      bool
	err      string
	restarts int
	// Docker keeps restarting it and it runs again since a moment ago: it only looks as if it works.
	looping bool
	probe   string // the last words of its healthcheck
	// The log since the last start, without it a fault that is over would be found again; and of a
	// container Docker keeps restarting, the run before: the one now may not have come to its fault yet.
	log, earlier []logLine
	// peer gives the container at an address of the container's networks; inside: it is one of theirs.
	peer func(ip string) (id string, inside bool)
}

type logLine struct{ at, text string }

// plainLines are a log's lines when nobody asks for their time.
func plainLines(lines []logLine) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.text
	}
	return out
}

const whyLines = 300

// loopFor: how long a container restarted again and again has to run until it counts as working.
const loopFor = 2 * time.Minute

// Why tells why a service does not work.
func (s *Stack) Why(ctx context.Context, name string) (Why, error) {
	c, _, err := s.Load()
	if err != nil {
		return Why{}, err
	}
	all, err := s.Status(ctx)
	if err != nil {
		return Why{}, err
	}
	if svc := c.Service(name); svc != nil {
		name = svc.Name
	}
	by := map[string]ServiceStatus{}
	for _, ss := range all {
		by[ss.Name] = ss
	}
	if _, ok := by[name]; !ok {
		return Why{}, fmt.Errorf("no service is named %q; there are: %s", name, strings.Join(serviceNames(c), ", "))
	}
	return why(c, by, name, func(id string) containerFacts { return readFacts(ctx, id) }), nil
}

// Broken are the services of the workspace that should work and do not.
func Broken(all []ServiceStatus) []string {
	var out []string
	for _, ss := range all {
		if ss.Enabled && !ss.Idle && !worksNow(ss) && ss.Where != WhereStopped && ss.Where != WhereMissing {
			out = append(out, ss.Name)
		}
	}
	return out
}

func worksNow(ss ServiceStatus) bool {
	switch ss.Where {
	case WhereHost, WhereDone:
		return true
	case WhereDocker:
		return ss.Container == nil || ss.Container.Health == "" || ss.Container.Health == "healthy"
	}
	return false
}

// why follows the services name waits for or speaks of, down to the one the fault is in.
func why(c *config.Config, by map[string]ServiceStatus, name string, facts func(id string) containerFacts) Why {
	path := []string{}
	for {
		path = append(path, name)
		w, next := whyOne(c, by, name, facts)
		if next != "" && !slices.Contains(path, next) {
			name = next
			continue
		}
		w.Service, w.State = path[0], stateWords(by[path[0]])
		if len(path) > 1 {
			w.Origin, w.Path = name, path
		}
		return w
	}
}

func stateWords(ss ServiceStatus) string {
	if ss.Container != nil && ss.Where != WhereHost {
		return ss.Where + ", " + ss.Container.Status
	}
	return ss.Where
}

// whyOne looks at one service. next: the fault is in that service, look there.
func whyOne(c *config.Config, by map[string]ServiceStatus, name string, facts func(id string) containerFacts) (w Why, next string) {
	ss := by[name]
	w = Why{Certain: true, Lines: []string{}, Advice: []string{}}
	say := func(cause string, advice ...string) (Why, string) {
		w.Cause, w.Advice = cause, append(w.Advice, advice...)
		return w, ""
	}
	var f containerFacts
	read := ss.Where == WhereDocker && ss.Container != nil && worksNow(ss)
	if read {
		f = facts(ss.Container.ID)
	}
	if worksNow(ss) && !f.looping {
		w.Working = true
		if ss.Where == WhereHost {
			return say(i18n.F("%s runs on the developer's own machine (port %d), not in Docker. Its log is in the IDE or terminal it was started from.", name, ss.LocalPort))
		}
		return say(i18n.F("%s works.", name))
	}
	svc := c.Service(name)
	switch ss.Where {
	case WhereOff:
		return say(i18n.F("%s is turned off in this workspace.", name), "rihtim enable "+name)
	case WherePinned:
		return say(i18n.F("%s is kept for the developer's own machine, and nothing listens on port %d there.", name, ss.LocalPort),
			i18n.F("Start it in the IDE, or give it back to Docker: rihtim docker %s", name))
	case WherePaused:
		return say(i18n.F("%s is paused in Docker.", name), i18n.F("Start it: rihtim start %s", name))
	case WhereStopped:
		return say(i18n.F("%s was stopped, it did not crash.", name), i18n.F("Start it: rihtim start %s", name))
	}
	if ss.Container != nil && !read {
		f = facts(ss.Container.ID)
	}
	if f.err != "" {
		w.Lines = []string{f.err}
		cause, advice := engineCause(name, f.err)
		return say(cause, advice)
	}
	// It has not begun because of another one: that one's fault is the answer.
	if ss.Where == WhereMissing {
		if dep := downNeed(svc, by); dep != "" {
			return w, dep
		}
		return say(i18n.F("%s was not started: it has no running container and no log.", name), i18n.F("Start it: rihtim start %s", name))
	}
	if f.oom {
		return say(i18n.F("%s ran out of memory: Docker ended it because it used more than its container is allowed.", name),
			i18n.T("Raise its memory limit (deploy.resources.limits.memory or mem_limit) in the compose file, or lower what it uses (for Java: -Xmx)."))
	}
	hit := logCause(f.log)
	if hit == nil && f.restarts > 0 && len(f.earlier) > 0 && !slices.ContainsFunc(f.log, func(l logLine) bool { return errorWord.MatchString(l.text) }) {
		f.log = f.earlier
		hit = logCause(f.log)
	}
	if hit != nil {
		w.Lines, w.At = append(w.Lines, hit.line), hit.at
		if hit.host != "" {
			host := strings.ToLower(hit.host)
			other, empty := serviceAt(c, host), false
			if ip := net.ParseIP(host); other == "" && f.peer != nil && ip != nil && !ip.IsLoopback() {
				id, inside := f.peer(host)
				other, empty = serviceOf(by, id), inside && id == ""
			}
			switch {
			case host == "localhost" || host == "127.0.0.1" || host == "::1":
				return say(i18n.F("%s looks for something at %s, which inside a container is the container itself, not the computer or another service.", name, hit.address()),
					i18n.F("In its settings write the other service's name instead of %s.", hit.host))
			case other != "" && other != name && !worksNow(by[other]):
				return w, other
			case other != "" && hit.kind != "unknown host":
				w.Certain = false
				return say(i18n.F("%s could not connect to %s, though %s works now: the port may be wrong, or %s was not ready yet when %s started.", name, hit.address(), other, other, name),
					i18n.F("Check the port %s listens on inside Docker.", other),
					i18n.F("If the port is right: give %s a healthcheck and have %s wait for it (depends_on, condition: service_healthy), then rihtim restart %s.", other, name, name))
			case hit.kind == "unknown host":
				return say(i18n.F("%s looks for a computer named %q, and there is none by that name on its network.", name, hit.host),
					i18n.F("Write the name of a service of this workspace: %s.", strings.Join(serviceNames(c), ", ")),
					i18n.T("If the name is right, the two services are on different Docker networks."))
			}
			w.Certain = false
			if empty {
				if dep := downNeed(svc, by); dep != "" {
					return w, dep
				}
				return say(i18n.F("%s could not connect to %s, an address inside Docker where nothing runs now.", name, hit.address()),
					i18n.T("Start the service it belongs to, and write its name instead of its address: an address may change at each start."))
			}
			return say(i18n.F("%s could not connect to %s, which is not a service of this workspace.", name, hit.address()),
				i18n.T("Check that address, and whether this computer reaches it (VPN, firewall)."))
		}
		w.Certain = hit.sure
		return say(name+": "+i18n.T(hit.cause), strings.ReplaceAll(i18n.T(hit.advice), "{service}", name))
	}
	// A dependency that is down explains it, unless its own log said something else above.
	if dep := downNeed(svc, by); dep != "" {
		return w, dep
	}
	w.Lines, w.At = lastWords(f.log)
	w.Certain = false
	switch {
	case ss.Container != nil && ss.Container.Health == "starting":
		return say(i18n.F("%s is still starting: its healthcheck has not passed yet. Ask again in a moment.", name))
	case ss.Container != nil && ss.Container.Health == "unhealthy":
		if f.probe != "" {
			w.Lines = append(w.Lines, "healthcheck: "+f.probe)
		}
		return say(i18n.F("%s runs, but its healthcheck fails.", name), i18n.T("Compare the healthcheck's command and port in the compose file with what the service really listens on."))
	case f.exit == 126 || f.exit == 127:
		return say(i18n.F("%s could not run its start command (exit code %d: %s).", name, f.exit, map[int]string{126: i18n.T("not allowed to run"), 127: i18n.T("command not found")}[f.exit]),
			i18n.T("Check command and entrypoint in the compose file, and that the script has Linux line ends (LF)."))
	case f.exit == 137:
		return say(i18n.F("%s was killed from outside (exit code 137): by the computer running out of memory, or by hand.", name))
	}
	w.Advice = []string{i18n.T("The cause was not recognised. Read the lines, and the whole log if they are not enough.")}
	return w, ""
}

// downNeed is a service svc waits for that does not work, "" when there is none.
func downNeed(svc *config.Service, by map[string]ServiceStatus) string {
	if svc == nil {
		return ""
	}
	for _, n := range needsOf(svc) {
		if dep, ok := by[n.Name]; ok && !worksNow(dep) {
			return n.Name
		}
	}
	return ""
}

// serviceOf is the service a container is of.
func serviceOf(by map[string]ServiceStatus, id string) string {
	for name, ss := range by {
		if id != "" && ss.Container != nil && ss.Container.ID != "" && (strings.HasPrefix(id, ss.Container.ID) || strings.HasPrefix(ss.Container.ID, id)) {
			return name
		}
	}
	return ""
}

func (h *logHit) address() string {
	if h.port != "" {
		return h.host + ":" + h.port
	}
	return h.host
}

func serviceNames(c *config.Config) []string {
	var out []string
	for _, svc := range c.Services {
		out = append(out, svc.Name)
	}
	return out
}

// serviceAt is the service a name leads to inside Docker.
func serviceAt(c *config.Config, host string) string {
	for _, svc := range c.Services {
		if strings.EqualFold(svc.Name, host) {
			return svc.Name
		}
		for _, key := range []string{"container_name", "hostname"} {
			if v, _ := svc.Compose[key].(string); v != "" && strings.EqualFold(v, host) {
				return svc.Name
			}
		}
	}
	return ""
}

// engineCause: Docker itself could not start the container.
func engineCause(name, err string) (cause, advice string) {
	low := strings.ToLower(err)
	switch {
	case strings.Contains(low, "port is already allocated") || strings.Contains(low, "address already in use") || strings.Contains(low, "ports are not available"):
		return i18n.F("%s could not start: a port it opens on this computer is used by another program or container.", name),
			i18n.T("Stop the other one, or give the service another port on the left side of ports: in the compose file.")
	case strings.Contains(low, "executable file not found") || strings.Contains(low, "no such file or directory") && strings.Contains(low, "exec"):
		return i18n.F("%s could not start: the command it is to run is not in its image.", name),
			i18n.T("Check command and entrypoint in the compose file.")
	case strings.Contains(low, "not a directory") || strings.Contains(low, "mount"):
		return i18n.F("%s could not start: a file or folder it mounts is not there, or is a folder where a file is expected.", name),
			i18n.T("Check the left side of volumes: in the compose file.")
	}
	return i18n.F("%s could not start: Docker refused it.", name), i18n.T("Docker's own words are in the lines.")
}

// --- the log --------------------------------------------------------------------------------------

type logHit struct {
	kind, line, at, host, port string
	cause, advice              string
	sure                       bool
}

type logSign struct {
	kind string
	re   *regexp.Regexp // its groups: host, port
	// Without a host.
	cause, advice string
	sure          bool
}

// The signs, the plainest first: a refused password says more than the exception it ends in.
var logSigns = []logSign{
	{kind: "password", re: regexp.MustCompile(`(?i)password authentication failed|access denied for user|WRONGPASS|NOAUTH|login failed for user`),
		cause: "the database refused its user name or password.", sure: true,
		advice: "Compare the user and password in its settings with the database service's. A database keeps the password it was first created with: changed later in the compose file, it still wants the old one until its volume is deleted (which deletes its data)."},
	{kind: "no database", re: regexp.MustCompile(`(?i)database "?[\w-]+"? does not exist|unknown database`),
		cause: "the database it asks for does not exist on the database server.", sure: true,
		advice: "Create it, or correct the database's name in the settings. The first-start scripts of a database run only while its volume is empty."},
	{kind: "migration", re: regexp.MustCompile(`(?i)validate failed: migrations? have failed|migration checksum mismatch|checksum validation failed|liquibase.*validation failed`),
		cause: "its database migrations do not match what was run on this database before.", sure: true,
		advice: "A migration file was changed after it had run. Bring the file back to what it was, or repair the migration table."},
	{kind: "unknown host", re: regexp.MustCompile(`(?i)(?:UnknownHostException:?|getaddrinfo (?:ENOTFOUND|EAI_AGAIN)|could not translate host name|lookup|host not found in upstream) "?([A-Za-z0-9][\w.-]*)"?`)},
	{kind: "unknown host", re: regexp.MustCompile(`(?i)([A-Za-z0-9][\w.-]*): (?:Name or service not known|Temporary failure in name resolution|Name does not resolve)`)},
	{kind: "refused", re: regexp.MustCompile(`(?i)ECONNREFUSED ([\w.:-]+):(\d+)`)},
	{kind: "refused", re: regexp.MustCompile(`(?i)connection to (?:server at "?)?([\w.-]+)"?(?: \([^)]*\))?(?:,? port |:)(\d+)(?: failed: Connection)? refused`)},
	{kind: "refused", re: regexp.MustCompile(`(?i)([\w.-]+):(\d+)\S*[^:]{0,40}(?:: connect)?:? connection refused`)},
	{kind: "refused", re: regexp.MustCompile(`(?i)connection refused:? (?:to )?([\w.-]+)(?:/[\d.]+)?:(\d+)`)},
	{kind: "memory", re: regexp.MustCompile(`java\.lang\.OutOfMemoryError|JavaScript heap out of memory`),
		cause: "the program ran out of the memory it is allowed.", advice: "Raise it (Java: -Xmx, Node: --max-old-space-size), and the container's limit with it.", sure: true},
	{kind: "port", re: regexp.MustCompile(`(?i)EADDRINUSE|address already in use|port \d+ was already in use`),
		cause: "the port it wants to listen on is in use inside its container.", advice: "Two programs of the container want the same port, or it is started twice.", sure: true},
	{kind: "setting", re: regexp.MustCompile(`(?i)could not resolve placeholder|(?:missing|required) (?:required )?env(?:ironment)?(?: variable)?|environment variable \S+ (?:is )?(?:not set|required|missing)|must specify POSTGRES_PASSWORD|superuser password is not specified`),
		cause: "a setting it needs is not given.", advice: "Add the variable the line names to the environment or env file of {service}, then: rihtim recreate {service}", sure: true},
	{kind: "platform", re: regexp.MustCompile(`(?i)exec format error`),
		cause: "its image is for another kind of processor, or its start script has no first line (#!/bin/sh).", advice: "Build or pull it for this computer's processor.", sure: true},
	{kind: "permission", re: regexp.MustCompile(`(?i)permission denied|EACCES`),
		cause: "it may not read or write a file it needs.", advice: "Check who owns the folder mounted into it."},
	{kind: "disk", re: regexp.MustCompile(`(?i)no space left on device`),
		cause: "Docker's disk is full.", advice: "Free some space on Rıhtım's Docker screen.", sure: true},
}

// logCause finds the reason in a log: of the last sign's lines, since the program may have started
// many times. The signs are tried in their order.
func logCause(lines []logLine) *logHit {
	for _, sign := range logSigns {
		for i := len(lines) - 1; i >= 0; i-- {
			m := sign.re.FindStringSubmatch(lines[i].text)
			if m == nil {
				continue
			}
			hit := &logHit{kind: sign.kind, line: strings.TrimSpace(lines[i].text), at: lines[i].at, cause: sign.cause, advice: sign.advice, sure: sign.sure}
			if len(m) > 1 {
				hit.host = m[1]
			}
			if len(m) > 2 {
				hit.port = m[2]
			}
			return hit
		}
	}
	return nil
}

var errorWord = regexp.MustCompile(`(?i)\b(error|fatal|panic|exception|caused by|failed|cannot|critical)\b|Exception|Error:`)

// lastWords are the lines to go by when no sign was found: the last ones about an error, else the
// last; at is the time of the last of them that is about an error.
func lastWords(lines []logLine) (out []string, at string) {
	out = []string{}
	for i := len(lines) - 1; i >= 0 && len(out) < 8; i-- {
		if errorWord.MatchString(lines[i].text) {
			if len(out) == 0 {
				at = lines[i].at
			}
			out = append(out, strings.TrimSpace(lines[i].text))
		}
	}
	if len(out) == 0 {
		return append(out, plainLines(lines[max(0, len(lines)-8):])...), ""
	}
	slices.Reverse(out)
	return out, at
}

func readFacts(ctx context.Context, id string) containerFacts {
	var f containerFacts
	out, err := run.Output(ctx, "", "docker", "inspect", "--format", "{{json .State}}\t{{.RestartCount}}", id)
	if err == nil {
		var st struct {
			Running   bool
			StartedAt time.Time
			ExitCode  int
			OOMKilled bool
			Error     string
			Health    *struct{ Log []struct{ Output string } }
		}
		state, count, _ := strings.Cut(strings.TrimSpace(out), "\t")
		if json.Unmarshal([]byte(state), &st) == nil {
			f.exit, f.oom, f.err = st.ExitCode, st.OOMKilled, st.Error
			if st.Health != nil && len(st.Health.Log) > 0 {
				f.probe = strings.TrimSpace(st.Health.Log[len(st.Health.Log)-1].Output)
			}
		}
		_, _ = fmt.Sscan(count, &f.restarts)
		f.looping = st.Running && f.restarts >= 3 && time.Since(st.StartedAt) < loopFor
	}
	var log bytes.Buffer
	_, _ = markedLog(ctx, &log, id, LogOptions{Tail: whyLines, Timestamps: true}, "")
	f.log, f.earlier = lastRuns(log.String())
	f.peer = func(ip string) (string, bool) { return peerAt(ctx, id, ip) }
	return f
}

// lastRuns are the lines of a stamped log since its last StartMark, and those of the run before it.
func lastRuns(text string) (last, earlier []logLine) {
	for _, l := range LogLines(text) {
		if strings.HasPrefix(l, StartMark) {
			last, earlier = nil, last
			continue
		}
		at, rest, ok := strings.Cut(l, " ")
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
			at, rest = "", l
		} else if !ok {
			continue // an empty line
		}
		last = append(last, logLine{at, rest})
	}
	return last, earlier
}

// peerAt is the container at an address of the networks id is on.
func peerAt(ctx context.Context, id, ip string) (string, bool) {
	at, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	out, err := run.Output(ctx, "", "docker", "inspect", "-f", `{{range .NetworkSettings.Networks}}{{.NetworkID}} {{end}}`, id)
	nets := strings.Fields(out)
	if err != nil || len(nets) == 0 {
		return "", false
	}
	out, err = run.Output(ctx, "", "docker", append([]string{"network", "inspect", "-f",
		`{{range .IPAM.Config}}net {{.Subnet}}{{println}}{{end}}{{range $id, $c := .Containers}}{{$id}} {{$c.IPv4Address}}{{println}}{{$id}} {{$c.IPv6Address}}{{println}}{{end}}`}, nets...)...)
	if err != nil {
		return "", false
	}
	return peerIn(out, at)
}

func peerIn(out string, at netip.Addr) (id string, inside bool) {
	for _, l := range strings.Split(out, "\n") {
		who, where, _ := strings.Cut(strings.TrimSpace(l), " ")
		p, err := netip.ParsePrefix(where)
		switch {
		case err != nil:
		case who == "net":
			inside = inside || p.Contains(at)
		case p.Addr() == at:
			return who, true
		}
	}
	return "", inside
}

var colours = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// LogLines are a log's lines without colours and empty ones.
func LogLines(text string) []string {
	out := []string{}
	for _, l := range strings.Split(colours.ReplaceAllString(text, ""), "\n") {
		if l = strings.TrimRight(l, "\r "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// ServiceNames are the workspace's services.
func (s *Stack) ServiceNames() []string {
	c, _, err := s.Load()
	if err != nil {
		return nil
	}
	return serviceNames(c)
}

// SettingFiles are the files whose secrets are not to be told with a service's log or settings.
func (s *Stack) SettingFiles() []string {
	c, _, err := s.Load()
	if err != nil {
		return nil
	}
	out := append([]string{c.File, state.FileOf(c.HomeDir()), c.Abs(config.EnvFile)}, c.ComposeInputs...)
	for _, svc := range c.Services {
		for _, f := range svc.EnvFiles {
			out = append(out, c.Abs(f))
		}
	}
	return slices.DeleteFunc(out, func(p string) bool { _, err := os.Stat(p); return err != nil })
}
