package stack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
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
	// From the service asked about to the one the fault is in.
	Path []string `json:"path,omitempty"`
}

type containerFacts struct {
	exit     int
	oom      bool
	err      string
	restarts int
	probe    string // the last words of its healthcheck
	log      []string
}

const whyLines = 300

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
	if worksNow(ss) {
		w.Working = true
		if ss.Where == WhereHost {
			return say(fmt.Sprintf("%s runs on the developer's own machine (port %d), not in Docker. Its log is in the IDE or terminal it was started from.", name, ss.LocalPort))
		}
		return say(name + " works.")
	}
	svc := c.Service(name)
	switch ss.Where {
	case WhereOff:
		return say(name+" is turned off in this workspace.", "rihtim enable "+name)
	case WherePinned:
		return say(fmt.Sprintf("%s is kept for the developer's own machine, and nothing listens on port %d there.", name, ss.LocalPort),
			"Start it in the IDE, or give it back to Docker: rihtim docker "+name)
	case WherePaused:
		return say(name+" is paused in Docker.", "rihtim start "+name)
	case WhereStopped:
		return say(name+" was stopped, it did not crash.", "rihtim start "+name)
	}
	var f containerFacts
	if ss.Container != nil {
		f = facts(ss.Container.ID)
	}
	if f.err != "" {
		w.Lines = []string{f.err}
		cause, advice := engineCause(name, f.err)
		return say(cause, advice)
	}
	// It has not begun because of another one: that one's fault is the answer.
	if ss.Where == WhereMissing {
		if svc != nil {
			for _, n := range needsOf(svc) {
				if dep, ok := by[n.Name]; ok && !worksNow(dep) {
					return w, n.Name
				}
			}
		}
		return say(name+" was not started: it has no running container and no log.", "rihtim start "+name)
	}
	if f.oom {
		return say(name+" ran out of memory: Docker ended it because it used more than its container is allowed.",
			"Raise its memory limit (deploy.resources.limits.memory or mem_limit) in the compose file, or lower what it uses (for Java: -Xmx).")
	}
	if hit := logCause(f.log); hit != nil {
		w.Lines = append(w.Lines, hit.line)
		if hit.host != "" {
			host := strings.ToLower(hit.host)
			switch other := serviceAt(c, host); {
			case host == "localhost" || host == "127.0.0.1" || host == "::1":
				return say(fmt.Sprintf("%s looks for something at %s, which inside a container is the container itself, not the computer or another service.", name, hit.at()),
					"In its settings write the other service's name instead of "+hit.host+".")
			case other != "" && other != name && !worksNow(by[other]):
				return w, other
			case other != "" && hit.kind != "unknown host":
				w.Certain = false
				return say(fmt.Sprintf("%s could not connect to %s, though %s works now: the port may be wrong, or %s was not ready yet when %s started.", name, hit.at(), other, other, name),
					fmt.Sprintf("Check the port %s listens on inside Docker.", other),
					fmt.Sprintf("If the port is right: give %s a healthcheck and have %s wait for it (depends_on, condition: service_healthy), then rihtim restart %s.", other, name, name))
			case hit.kind == "unknown host":
				return say(fmt.Sprintf("%s looks for a computer named %q, and there is none by that name on its network.", name, hit.host),
					"Write the name of a service of this workspace: "+strings.Join(serviceNames(c), ", ")+".",
					"If the name is right, the two services are on different Docker networks.")
			}
			w.Certain = false
			return say(fmt.Sprintf("%s could not connect to %s, which is not a service of this workspace.", name, hit.at()),
				"Check that address, and whether this computer reaches it (VPN, firewall).")
		}
		w.Certain = hit.sure
		return say(name+": "+hit.cause, strings.ReplaceAll(hit.advice, "{service}", name))
	}
	// A dependency that is down explains it, unless its own log said something else above.
	if svc != nil {
		for _, n := range needsOf(svc) {
			if dep, ok := by[n.Name]; ok && !worksNow(dep) {
				return w, n.Name
			}
		}
	}
	w.Lines = lastWords(f.log)
	w.Certain = false
	switch {
	case ss.Container != nil && ss.Container.Health == "starting":
		return say(name + " is still starting: its healthcheck has not passed yet. Ask again in a moment.")
	case ss.Container != nil && ss.Container.Health == "unhealthy":
		if f.probe != "" {
			w.Lines = append(w.Lines, "healthcheck: "+f.probe)
		}
		return say(name+" runs, but its healthcheck fails.", "Compare the healthcheck's command and port in the compose file with what the service really listens on.")
	case f.exit == 126 || f.exit == 127:
		return say(fmt.Sprintf("%s could not run its start command (exit code %d: %s).", name, f.exit, map[int]string{126: "not allowed to run", 127: "command not found"}[f.exit]),
			"Check command and entrypoint in the compose file, and that the script has Linux line ends (LF).")
	case f.exit == 137:
		return say(name + " was killed from outside (exit code 137): by the computer running out of memory, or by hand.")
	}
	w.Advice = []string{"The cause was not recognised. Read the lines, and the whole log if they are not enough."}
	return w, ""
}

func (h *logHit) at() string {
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
		return name + " could not start: a port it opens on this computer is used by another program or container.",
			"Stop the other one, or give the service another port on the left side of ports: in the compose file."
	case strings.Contains(low, "executable file not found") || strings.Contains(low, "no such file or directory") && strings.Contains(low, "exec"):
		return name + " could not start: the command it is to run is not in its image.",
			"Check command and entrypoint in the compose file."
	case strings.Contains(low, "not a directory") || strings.Contains(low, "mount"):
		return name + " could not start: a file or folder it mounts is not there, or is a folder where a file is expected.",
			"Check the left side of volumes: in the compose file."
	}
	return name + " could not start: Docker refused it.", "Docker's own words are in the lines."
}

// --- the log --------------------------------------------------------------------------------------

type logHit struct {
	kind, line, host, port string
	cause, advice          string
	sure                   bool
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
func logCause(lines []string) *logHit {
	for _, sign := range logSigns {
		for i := len(lines) - 1; i >= 0; i-- {
			m := sign.re.FindStringSubmatch(lines[i])
			if m == nil {
				continue
			}
			hit := &logHit{kind: sign.kind, line: strings.TrimSpace(lines[i]), cause: sign.cause, advice: sign.advice, sure: sign.sure}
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

// lastWords are the lines to go by when no sign was found: the last ones about an error, else the last.
func lastWords(lines []string) []string {
	out := []string{}
	for i := len(lines) - 1; i >= 0 && len(out) < 8; i-- {
		if errorWord.MatchString(lines[i]) {
			out = append(out, strings.TrimSpace(lines[i]))
		}
	}
	if len(out) == 0 {
		return append(out, lines[max(0, len(lines)-8):]...)
	}
	slices.Reverse(out)
	return out
}

func readFacts(ctx context.Context, id string) containerFacts {
	var f containerFacts
	out, err := run.Output(ctx, "", "docker", "inspect", "--format", "{{json .State}}\t{{.RestartCount}}", id)
	if err == nil {
		var st struct {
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
	}
	var log bytes.Buffer
	_ = dockerLogs(ctx, &log, id, LogOptions{Tail: whyLines})
	f.log = LogLines(log.String())
	return f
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
