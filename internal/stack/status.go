package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// Where a service answers now.
const (
	WhereDocker = "docker" // its container runs
	// Its container exited and Docker starts it again by its restart policy: a crash loop, or a
	// service that waits for a dependency by restarting. Not up: nothing answers meanwhile.
	WhereRestarting = "restarting"
	WherePaused     = "paused"  // frozen by Docker, still holds its ports
	WhereHost       = "host"    // the developer's process listens on its local port
	WherePinned     = "pinned"  // pinned to the developer's machine, but nothing listens yet
	WhereStopped    = "stopped" // stopped by the developer
	WhereDown       = "down"    // its container exists and does not run (exited, crashed, starting over)
	WhereDone       = "done"    // its container ran and exited with 0: a one-shot job (an init, an import)
	WhereMissing    = "missing" // no container: the stack is down, or it was never started
	WhereOff        = "off"     // not in the stack
)

type Container struct {
	ID     string `json:"id"`
	State  string `json:"state"`  // running, exited, restarting, created, paused...
	Status string `json:"status"` // docker's words: "Up 3 minutes (healthy)"
	Health string `json:"health"` // healthy, unhealthy, starting or ""
	// Of an exited container.
	ExitCode int    `json:"exitCode"`
	Image    string `json:"image"`
	// Made by docker compose without rihtim's override (docker compose up in the project's folder):
	// a start leaves it as it is (adopted), a restart of the stack makes it again.
	Adopted bool `json:"adopted,omitempty"`
}

type Image struct {
	Ref      string `json:"ref"`
	Revision string `json:"revision"`
	Created  string `json:"created"`
	Exists   bool   `json:"exists"`
}

type ServiceStatus struct {
	Name        string `json:"name"`
	Short       string `json:"short"`
	Label       string `json:"label"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	// Its compose profiles: it is in the stack while one is on.
	Profiles  []string `json:"profiles"`
	Where     string   `json:"where"`
	Switch    bool     `json:"switch"`
	Pinned    bool     `json:"pinned"`
	Stopped   bool     `json:"stopped"`
	LocalPort int      `json:"localPort"`
	Listening bool     `json:"listening"`
	// It listens on this machine, but Docker does not reach it there: the container goes on.
	Unreached bool `json:"unreached"`
	// Unreached for some seconds: not only a process that has just opened its port.
	Unreachable bool   `json:"unreachable"`
	Route       string `json:"route"`
	URL         string `json:"url"`
	// Route is of its own Traefik routers (firma.com), which the switch carries: not a path of
	// rihtim's routes.
	OwnRouters bool `json:"ownRouters,omitempty"`
	// The service that gets the route instead of this one, when several have the same.
	RouteTo string `json:"routeTo"`
	// Built from a repository: what it is to be built from, and what its image was built from.
	Built bool   `json:"built"`
	Repo  string `json:"repo"`
	// Built from a folder as it is, with no repository: that folder, or the git address compose takes.
	BuiltFrom  string     `json:"builtFrom,omitempty"`
	DesiredRef string     `json:"desiredRef"`
	ImageName  string     `json:"imageName"`
	Image      Image      `json:"image"`
	Container  *Container `json:"container"`
	// Container variables the developer changed.
	EnvOverrides int  `json:"envOverrides"`
	Generated    bool `json:"generated"` // the gateway or the switch
	Gateway      bool `json:"gateway"`   // the gateway (the project's Traefik service, or rihtim's)
	// The gateway or the switch of a project whose containers were started without rihtim, before it
	// has one: nothing that is missing.
	Idle bool `json:"idle,omitempty"`
	// Something that serves until it is stopped (a web server, a database), not a one-shot job.
	serves bool
}

// builtFrom is the folder a service's image is built from, "" for one that is pulled or built from a
// repository's ref.
func builtFrom(c *config.Config, svc *config.Service) string {
	if !svc.Build.Plain() {
		return ""
	}
	if strings.Contains(svc.Build.Context, "://") {
		return svc.Build.Context
	}
	return c.Abs(svc.Build.Context)
}

// Status tells, per service, where it answers and what runs.
func (s *Stack) Status(ctx context.Context) ([]ServiceStatus, error) {
	c, st, err := s.Load()
	if err != nil {
		return nil, err
	}
	containers, err := containers(ctx, c.Project)
	if err != nil {
		return nil, dockerProblem(ctx, err)
	}
	var out []ServiceStatus
	var mu sync.Mutex
	var wg sync.WaitGroup
	var plan generate.TraefikPlan
	if c.Gateway.Kind == config.Traefik {
		plan, _ = generate.PlanTraefik(c)
	}
	owners := generate.RouteOwners(c, st)
	carried, _ := generate.CarriedRouters(c, st)
	for i, svc := range c.Services {
		out = append(out, ServiceStatus{
			Name:         svc.Name,
			Short:        svc.Short,
			Label:        svc.Label(),
			Group:        svc.Group,
			Description:  svc.Description,
			Enabled:      generate.Enabled(svc, st),
			Profiles:     svc.Profiles,
			Switch:       svc.Switch,
			Pinned:       st.IsPinned(svc.Name),
			Stopped:      st.IsStopped(svc.Name),
			LocalPort:    svc.LocalPort,
			Route:        svc.Route,
			Built:        svc.Build != nil && !svc.Build.Plain(),
			BuiltFrom:    builtFrom(c, svc),
			DesiredRef:   RefOf(svc, st),
			ImageName:    generate.ImageOf(c, svc),
			Container:    containers[svc.Name],
			EnvOverrides: len(st.Env[svc.Name]),
		})
		if to := owners[svc.Route]; svc.Route != "" && to != svc.Name {
			out[i].RouteTo = to
		} else if svc.Route != "" {
			out[i].URL = generate.RouteURL(c, plan, svc)
		} else if carried[svc.Name] {
			out[i].Route, out[i].OwnRouters = svc.Routers.Route, true
			out[i].URL = generate.RoutersURL(c, plan, svc.Routers)
		}
		if svc.Build != nil {
			out[i].Repo = svc.Build.Repo
		}
		// Port checks and image lookups each take a moment: side by side.
		wg.Add(1)
		go func(i int, svc *config.Service) {
			defer wg.Done()
			listening := Listening(svc.LocalPort)
			var image Image
			if svc.Build != nil {
				image = imageInfo(ctx, generate.ImageOf(c, svc))
			}
			mu.Lock()
			defer mu.Unlock()
			out[i].Listening = listening
			out[i].Image = image
		}(i, svc)
	}
	wg.Wait()
	if sw := containers[c.SwitchName()]; sw != nil && sw.State == "running" {
		if ports, known := s.switchSees(); known {
			for i := range out {
				out[i].Unreached = out[i].Listening && !ports[out[i].LocalPort]
				out[i].Unreachable = unreachedLong(s.Root+"\n"+out[i].Name, out[i].Unreached, time.Now())
			}
		}
	}
	for i, svc := range c.Services {
		if ct := out[i].Container; ct != nil && ct.State == "exited" && ct.ExitCode == 0 {
			out[i].serves = serves(ctx, c, svc, ct.ID)
		}
		out[i].Where = where(out[i])
	}
	for _, name := range generated(c) {
		ss := ServiceStatus{Name: name, Label: name, Group: "rıhtım", Enabled: true, Generated: true, Container: containers[name]}
		if name == c.GatewayName() && c.Gateway.Kind != config.NoGateway {
			ss.Gateway = true
			ss.URL = fmt.Sprintf("http://localhost:%d/", c.Gateway.Port)
			// What it is: the developer looks for traefik.
			ss.Label = c.Gateway.Kind
			ss.Description = i18n.T("The gateway: every route of the workspace goes through it")
			if c.Gateway.Service != "" {
				// The project's own Traefik: with the services of its compose file.
				ss.Label = name
				ss.Group = config.GroupOfFile(c.ServiceFiles[name])
			}
		}
		ss.Idle = ss.Container == nil && len(adopted(containers)) > 0
		ss.Where = where(ss)
		out = append(out, ss)
	}
	return out, nil
}

// unreachedSince: when each service was first found unreached.
var unreachedSince sync.Map

// unreachedLong tells whether a service has been unreached for longer than the switch takes to look.
func unreachedLong(key string, unreached bool, now time.Time) bool {
	if !unreached {
		unreachedSince.Delete(key)
		return false
	}
	since, _ := unreachedSince.LoadOrStore(key, now)
	return now.Sub(since.(time.Time)) >= 6*time.Second
}

func where(s ServiceStatus) string {
	paused := s.Container != nil && s.Container.State == "paused"
	restarting := s.Container != nil && s.Container.State == "restarting"
	running := s.Container != nil && s.Container.State == "running"
	switch {
	// The gateway tries the developer's machine first.
	case s.LocalPort != 0 && s.Listening && !s.Unreached && (s.Switch || (s.Route != "" && s.RouteTo == "") || !(running || restarting || paused)):
		return WhereHost
	case !s.Enabled:
		return WhereOff
	case s.Pinned:
		return WherePinned
	case paused:
		return WherePaused
	case restarting:
		return WhereRestarting
	case running:
		return WhereDocker
	case s.Stopped:
		return WhereStopped
	case s.Container == nil:
		return WhereMissing
	case s.Container.State == "exited" && s.Container.ExitCode == 0:
		// docker compose stop: a server that ends cleanly leaves the same code as a job.
		if s.serves {
			return WhereStopped
		}
		return WhereDone
	// Created, not started yet: a start under way (waiting for a dependency), not a failure.
	case s.Container.State == "created":
		return WhereMissing
	// Stopped by a signal (docker stop, Docker Desktop's stop button or its restart): not a crash.
	case s.Container.State == "exited" && stoppedBySignal(s.Container.ExitCode):
		return WhereStopped
	default:
		return WhereDown
	}
}

// serves tells a server from a one-shot job, for a container that exited with 0. The compose file says
// it: a job is waited for until it completes; a server publishes ports or has a healthcheck. Else it
// is one when its image listens on a port and runs with the image's own command (a job made from a
// server's image, creating a topic say, has a command of its own).
func serves(ctx context.Context, c *config.Config, svc *config.Service, container string) bool {
	healthy := false
	for _, other := range c.Services {
		for _, n := range needsOf(other) {
			if n.Name != svc.Name {
				continue
			}
			if n.Until == "done" {
				return false
			}
			healthy = healthy || n.Until == "healthy"
		}
	}
	if healthy || svc.Compose["ports"] != nil || svc.Compose["healthcheck"] != nil {
		return true
	}
	if svc.Compose["command"] != nil || svc.Compose["entrypoint"] != nil {
		return false
	}
	return exposesPorts(ctx, container)
}

// exposed: container id -> whether it exposes a port, which a container never changes.
var exposed sync.Map

func exposesPorts(ctx context.Context, container string) bool {
	if v, ok := exposed.Load(container); ok {
		return v.(bool)
	}
	out, err := run.Output(ctx, "", "docker", "inspect", "--format", "{{len .Config.ExposedPorts}}", container)
	if err != nil {
		return false
	}
	is := strings.TrimSpace(out) != "0"
	exposed.Store(container, is)
	return is
}

// stoppedBySignal: the exit codes of a process ended by SIGTERM or SIGINT, as docker stop does.
func stoppedBySignal(code int) bool {
	return code == 143 || code == 130
}

// dockerProblem says why docker did not answer, in words a developer can act on, rather than the
// command line: on Windows a command that runs out of time ends as a bare "exit status 1".
func dockerProblem(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("Docker is slow to answer (busy, starting, or waking from Resource Saver): the services' state shown is from before")
	}
	if run.Asleep(err) {
		return err
	}
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if derr := CheckDocker(check); derr != nil {
		return derr
	}
	return fmt.Errorf("Docker could not list the containers: %w", err)
}

var exitCodeRe = regexp.MustCompile(`Exited \((-?\d+)\)`)

// containers are the project's containers by service.
// adopted are the services that run in a container made without rihtim.
func adopted(cs map[string]*Container) map[string]bool {
	out := map[string]bool{}
	for name, c := range cs {
		if c.Adopted && (c.State == "running" || c.State == "restarting" || c.State == "paused") {
			out[name] = true
		}
	}
	return out
}

// madeWithoutRihtim tells it from the compose files the container was made from (compose's label):
// one that rihtim generates is among them otherwise. Without the label nothing is told.
func madeWithoutRihtim(files string) bool {
	files = strings.ReplaceAll(files, `\`, "/")
	return files != "" && !strings.Contains(files, "/"+state.Dir+"/generated/") && !strings.Contains(files, "/"+state.Dir+"/server/")
}

func containers(ctx context.Context, project string) (map[string]*Container, error) {
	out, err := run.Output(ctx, "", "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+project,
		"--format", `{{.ID}}	{{.Label "com.docker.compose.service"}}	{{.State}}	{{.Status}}	{{.Image}}	{{.Label "com.docker.compose.project.config_files"}}`)
	if err != nil {
		return nil, err
	}
	result := map[string]*Container{}
	for _, line := range strings.Split(strings.Trim(out, "\r\n"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		ct := &Container{ID: f[0], State: f[2], Status: f[3], Image: f[4], Adopted: madeWithoutRihtim(strings.TrimSpace(f[5]))}
		switch {
		case strings.Contains(ct.Status, "(healthy)"):
			ct.Health = "healthy"
		case strings.Contains(ct.Status, "(unhealthy)"):
			ct.Health = "unhealthy"
		case strings.Contains(ct.Status, "(health: starting)"):
			ct.Health = "starting"
		}
		if m := exitCodeRe.FindStringSubmatch(ct.Status); m != nil {
			ct.ExitCode, _ = strconv.Atoi(m[1])
		}
		// One container per service; a leftover second one (scaled, renamed) is not ours to show.
		if _, seen := result[f[1]]; !seen {
			result[f[1]] = ct
		}
	}
	return result, nil
}

func imageExists(ctx context.Context, image string) bool {
	_, err := run.Output(ctx, "", "docker", "image", "inspect", "--format", "{{.Id}}", image)
	return err == nil
}

func imageInfo(ctx context.Context, image string) Image {
	out, err := run.Output(ctx, "", "docker", "image", "inspect", "--format",
		`{{index .Config.Labels "`+generate.LabelRef+`"}}	{{index .Config.Labels "`+generate.LabelRevision+`"}}	{{.Created}}`, image)
	if err != nil {
		return Image{}
	}
	f := strings.Split(strings.TrimSpace(out), "\t")
	for len(f) < 3 {
		f = append(f, "")
	}
	return Image{Ref: f[0], Revision: f[1], Created: f[2], Exists: true}
}

type Stats struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

// removeOff removes the containers of services that are off: started before they were turned off
// (rihtim.yaml's enabled, or their profile).
func (s *Stack) removeOff(ctx context.Context, c *config.Config, st state.State) {
	cs, err := containers(ctx, c.Project)
	if err != nil {
		return
	}
	var ids []string
	for _, svc := range c.Services {
		if ct := cs[svc.Name]; ct != nil && !generate.Enabled(svc, st) {
			ids = append(ids, ct.ID)
		}
	}
	for _, t := range c.Templates {
		if ct := cs[t]; ct != nil {
			ids = append(ids, ct.ID)
		}
	}
	if len(ids) > 0 {
		_, _ = run.Output(ctx, "", "docker", append([]string{"rm", "-f"}, ids...)...)
	}
}

// unpause resumes the paused containers of names: docker compose up fails on one ("cannot start a
// paused container").
func (s *Stack) unpause(ctx context.Context, c *config.Config, out io.Writer, names []string) error {
	cs, err := containers(ctx, c.Project)
	if err != nil {
		return nil // left to docker compose, which says why
	}
	for _, name := range names {
		ct := cs[name]
		if ct == nil || ct.State != "paused" {
			continue
		}
		fmt.Fprintf(out, "%s was paused: resuming it\n", name)
		if err := docker.ContainerAction(ctx, "unpause", ct.ID); err != nil {
			return err
		}
	}
	return nil
}

// Running tells whether a service's container runs.
func (s *Stack) running(ctx context.Context, project, service string) bool {
	cs, err := containers(ctx, project)
	return err == nil && cs[service] != nil && cs[service].State == "running"
}
