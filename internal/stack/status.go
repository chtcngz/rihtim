package stack

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// Where a service answers now.
const (
	WhereDocker = "docker" // its container runs
	// Its container exited and Docker starts it again by its restart policy: a crash loop, or a
	// service that waits for a dependency by restarting. Not up: nothing answers meanwhile.
	WhereRestarting = "restarting"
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
	Route     string   `json:"route"`
	URL       string   `json:"url"`
	// Built from a repository: what it is to be built from, and what its image was built from.
	Built      bool       `json:"built"`
	Repo       string     `json:"repo"`
	DesiredRef string     `json:"desiredRef"`
	ImageName  string     `json:"imageName"`
	Image      Image      `json:"image"`
	Container  *Container `json:"container"`
	// Container variables the developer changed.
	EnvOverrides int  `json:"envOverrides"`
	Generated    bool `json:"generated"` // the gateway or the switch
	Gateway      bool `json:"gateway"`   // the gateway (the project's Traefik service, or rihtim's)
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
			DesiredRef:   RefOf(svc, st),
			ImageName:    generate.ImageOf(c, svc),
			Container:    containers[svc.Name],
			EnvOverrides: len(st.Env[svc.Name]),
		})
		if svc.Route != "" {
			out[i].URL = generate.RouteURL(c, plan, svc)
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
	for i := range out {
		out[i].Where = where(out[i])
	}
	for _, name := range generated(c) {
		ss := ServiceStatus{Name: name, Label: name, Group: "rıhtım", Enabled: true, Generated: true, Container: containers[name]}
		if name == c.GatewayName() && c.Gateway.Kind != config.NoGateway {
			ss.Gateway = true
			ss.URL = fmt.Sprintf("http://localhost:%d/", c.Gateway.Port)
			// What it is: the developer looks for traefik.
			ss.Label = c.Gateway.Kind
			ss.Description = "The gateway: every route of the workspace goes through it"
			if c.Gateway.Service != "" {
				// The project's own Traefik: with the services of its compose file.
				ss.Label = name
				ss.Group = config.GroupOfFile(c.ServiceFiles[name])
			}
		}
		ss.Where = where(ss)
		out = append(out, ss)
	}
	return out, nil
}

func where(s ServiceStatus) string {
	restarting := s.Container != nil && s.Container.State == "restarting"
	running := s.Container != nil && s.Container.State == "running"
	switch {
	// The gateway tries the developer's machine first.
	case s.LocalPort != 0 && s.Listening && (s.Switch || s.Route != "" || !(running || restarting)):
		return WhereHost
	case !s.Enabled:
		return WhereOff
	case s.Pinned:
		return WherePinned
	case restarting:
		return WhereRestarting
	case running:
		return WhereDocker
	case s.Stopped:
		return WhereStopped
	case s.Container == nil:
		return WhereMissing
	case s.Container.State == "exited" && s.Container.ExitCode == 0:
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
	check, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if derr := CheckDocker(check); derr != nil {
		return derr
	}
	return fmt.Errorf("Docker could not list the containers: %w", err)
}

var exitCodeRe = regexp.MustCompile(`Exited \((-?\d+)\)`)

// containers are the project's containers by service.
func containers(ctx context.Context, project string) (map[string]*Container, error) {
	out, err := run.Output(ctx, "", "docker", "ps", "-a",
		"--filter", "label=com.docker.compose.project="+project,
		"--format", `{{.ID}}	{{.Label "com.docker.compose.service"}}	{{.State}}	{{.Status}}	{{.Image}}`)
	if err != nil {
		return nil, err
	}
	result := map[string]*Container{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 5 {
			continue
		}
		c := &Container{ID: f[0], State: f[2], Status: f[3], Image: f[4]}
		switch {
		case strings.Contains(c.Status, "(healthy)"):
			c.Health = "healthy"
		case strings.Contains(c.Status, "(unhealthy)"):
			c.Health = "unhealthy"
		case strings.Contains(c.Status, "(health: starting)"):
			c.Health = "starting"
		}
		if m := exitCodeRe.FindStringSubmatch(c.Status); m != nil {
			c.ExitCode, _ = strconv.Atoi(m[1])
		}
		// One container per service; a leftover second one (scaled, renamed) is not ours to show.
		if _, seen := result[f[1]]; !seen {
			result[f[1]] = c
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

// Stats are the running containers' CPU and memory, by service. docker stats takes a second or two.
func (s *Stack) Stats(ctx context.Context) (map[string]Stats, error) {
	c, _, err := s.Load()
	if err != nil {
		return nil, err
	}
	cs, err := containers(ctx, c.Project)
	if err != nil {
		return nil, err
	}
	byID := map[string]string{}
	args := []string{"stats", "--no-stream", "--format", "{{.ID}}\t{{.CPUPerc}}\t{{.MemUsage}}"}
	for name, ct := range cs {
		if ct.State == "running" {
			byID[ct.ID] = name
			args = append(args, ct.ID)
		}
	}
	result := map[string]Stats{}
	if len(byID) == 0 {
		return result, nil
	}
	out, err := run.Output(ctx, "", "docker", args...)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		for id, name := range byID {
			if strings.HasPrefix(id, f[0]) || strings.HasPrefix(f[0], id) {
				mem, _, _ := strings.Cut(f[2], " / ")
				result[name] = Stats{CPU: f[1], Memory: mem}
			}
		}
	}
	return result, nil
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

// Running tells whether a service's container runs.
func (s *Stack) running(ctx context.Context, project, service string) bool {
	cs, err := containers(ctx, project)
	return err == nil && cs[service] != nil && cs[service].State == "running"
}
