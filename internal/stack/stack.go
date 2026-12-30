// Package stack is what the CLI and the desktop app do to the local stack: start, stop, build,
// switch services between Docker and the developer's machine, and tell where each one runs. Both
// drive Docker through its own CLI (docker, docker compose), so they work wherever Docker Desktop
// or a Docker engine does.
package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/snapshot"
	"github.com/chtcngz/rihtim/internal/source"
	"github.com/chtcngz/rihtim/internal/state"
)

// generated are the services rihtim runs itself: the switch, and the gateway unless there is none
// (in a compose workspace, the project's Traefik service is the gateway).
func generated(c *config.Config) []string {
	if c.Gateway.Kind == config.NoGateway {
		return []string{c.SwitchName()}
	}
	return []string{c.GatewayName(), c.SwitchName()}
}

// isGenerated tells the gateway's and the switch's names from a service's.
func isGenerated(c *config.Config, name string) bool {
	for _, g := range generated(c) {
		if g == name {
			return true
		}
	}
	return false
}

type Stack struct {
	// Desktop users delete data explicitly, even for bundles and earlier imports.
	KeepVolumesOnStart bool
	Root               string
	Store              *state.Store
	// Loaded, if set, is told of the workspace each time it was read.
	Loaded func(*config.Config)
}

// The engine's socket is asked once: it is the same for every workspace.
var socketOnce sync.Once

// Open is a workspace: a directory with rihtim.yaml. A missing .env is copied from .env.example.
func Open(root string) (*Stack, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if config.FileIn(root) == "" {
		return nil, fmt.Errorf("no %s in %s", config.FileName, root)
	}
	env := filepath.Join(root, config.EnvFile)
	if _, err := os.Stat(env); errors.Is(err, os.ErrNotExist) {
		if example, err := os.ReadFile(filepath.Join(root, config.EnvExample)); err == nil {
			if err := os.WriteFile(env, example, 0o600); err != nil {
				return nil, err
			}
		}
	}
	socketOnce.Do(func() {
		generate.NamesHost = docker.NamesHost
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if sock := docker.Socket(ctx); sock != "" {
			generate.DockerSocket = sock
		}
	})
	s := &Stack{Root: root, Store: state.NewStore(root)}
	if err := s.Store.WriteSwitchFiles(); err != nil {
		return nil, err
	}
	return s, nil
}

// Find walks up from dir to the first directory with rihtim.yaml.
func Find(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if config.FileIn(dir) != "" {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s here or in a parent directory", config.FileName)
		}
		dir = parent
	}
}

func (s *Stack) Load() (*config.Config, state.State, error) {
	c, err := config.Load(s.Root)
	if err != nil {
		return nil, state.State{}, err
	}
	if s.Loaded != nil {
		s.Loaded(c)
	}
	st, err := s.Store.Load()
	applyGatewayMove(c, &st)
	return c, st, err
}

// service resolves a name or short name.
func service(c *config.Config, name string) (*config.Service, error) {
	if svc := c.Service(name); svc != nil {
		return svc, nil
	}
	names := make([]string, 0, len(c.Services))
	for _, svc := range c.Services {
		names = append(names, svc.Label())
	}
	return nil, fmt.Errorf("unknown service %q (%s)", name, strings.Join(names, ", "))
}

// composeArgs prefixes args with the generated project, written afresh from rihtim.yaml and the
// state; warnings go to out.
func (s *Stack) composeArgs(ctx context.Context, c *config.Config, st state.State, out io.Writer, args ...string) ([]string, error) {
	warnings, err := generate.Write(c, st)
	if err != nil {
		return nil, err
	}
	for _, w := range warnings {
		fmt.Fprintln(out, "warning:", w)
	}
	base := baseArgs(c)
	if cl := onServer(); cl != nil {
		if base, err = forServer(ctx, cl, c, base); err != nil {
			return nil, err
		}
	}
	return append(base, args...), nil
}

// baseArgs name the project's files as they are for this computer.
func baseArgs(c *config.Config) []string {
	files := generate.FilesOf(c.HomeDir())
	if c.IsCompose() {
		// The project's own files, rihtim's override over them.
		return c.ComposeArgs(files.Override)
	}
	return []string{"compose", "-p", c.Project, "--project-directory", c.Root,
		"--env-file", files.EnvFile, "-f", files.Compose}
}

// composeEnv is a compose command's environment.
func composeEnv(ctx context.Context, c *config.Config) []string {
	if c.IsCompose() {
		return config.ComposeEnvOf(ctx)
	}
	return run.DockerEnvOf(ctx)
}

// away are the services on the developer's machine, for a start that does not wait for them. Those
// that names need get their container made, not started: the switch gives their names to the
// stand-in only once there is one.
func (s *Stack) away(ctx context.Context, c *config.Config, st state.State, out io.Writer, names []string) ([]string, error) {
	// All asked at once: on Windows a port nobody listens on takes the whole time limit to say so.
	local := make([]bool, len(c.Services))
	var wg sync.WaitGroup
	for i, svc := range c.Services {
		if svc.Switch && generate.Enabled(svc, st) {
			wg.Go(func() { local[i] = IsLocal(svc, st) })
		}
	}
	wg.Wait()
	var away []string
	for i, svc := range c.Services {
		if local[i] {
			away = append(away, svc.Name)
		}
	}
	if len(away) == 0 {
		return nil, nil
	}
	var missing []string
	needed := slices.Clone(names)
	for i := 0; i < len(needed); i++ {
		svc := c.Service(needed[i])
		if svc == nil {
			continue
		}
		for name := range generate.DependsOn(svc) {
			if slices.Contains(needed, name) {
				continue
			}
			needed = append(needed, name)
			if slices.Contains(away, name) {
				missing = append(missing, name)
			}
		}
	}
	if len(missing) == 0 {
		return away, nil
	}
	cs, err := containers(ctx, c.Project)
	if err != nil {
		return nil, dockerProblem(ctx, err)
	}
	missing = slices.DeleteFunc(missing, func(name string) bool { return cs[name] != nil })
	if len(missing) == 0 {
		return away, nil
	}
	sort.Strings(missing)
	return away, s.compose(ctx, c, st, out, append([]string{"up", "--no-start", "--no-deps"}, missing...)...)
}

func (s *Stack) compose(ctx context.Context, c *config.Config, st state.State, out io.Writer, args ...string) error {
	if err := onItsEngine(st); err != nil {
		return err
	}
	if changesData(args) {
		if err := snapshot.Pending(s.Root); err != nil {
			return err
		}
	}
	if len(args) > 0 && (args[0] == "up" || args[0] == "create") {
		if err := s.installFresh(ctx, c, st, out); err != nil {
			return err
		}
	}
	if len(args) > 0 && (args[0] == "up" || args[0] == "create") {
		var err error
		if st, err = s.checkActuators(ctx, c, st, out); err != nil {
			return err
		}
	}
	if len(args) > 0 && args[0] == "up" && !slices.Contains(args, "--no-deps") {
		var err error
		if st.Away, err = s.away(ctx, c, st, out, args[1:]); err != nil {
			return err
		}
	}
	full, err := s.composeArgs(ctx, c, st, out, args...)
	if err != nil {
		return err
	}
	if cl := onServer(); cl != nil && len(args) > 0 && slices.Contains([]string{"up", "create", "start", "restart", "run"}, args[0]) {
		if err := copyToServer(ctx, cl, c, out); err != nil {
			return err
		}
	}
	if len(args) > 0 && (args[0] == "up" || args[0] == "start" || args[0] == "restart") {
		dropStandins(ctx, c, args[1:])
	}
	once := func(ctx context.Context, out io.Writer, env []string) error {
		cmd := run.Command(ctx, "docker", full...)
		cmd.Dir = s.Root
		cmd.Stdout, cmd.Stderr = out, out
		// Builds print line by line, readable in a log view.
		cmd.Env = append(append(composeEnv(ctx, c), "BUILDKIT_PROGRESS=plain"), env...)
		run.EndTree(cmd)
		if err := cmd.Run(); err != nil {
			return run.Error("docker compose", args, err, "")
		}
		return nil
	}
	if len(args) > 0 && (args[0] == "up" || args[0] == "create" || args[0] == "start" || args[0] == "restart") {
		return s.composeRetrying(ctx, c, out, func(out io.Writer, env []string) error {
			return withPatience(ctx, out, func(ctx context.Context, out io.Writer) error { return once(ctx, out, env) })
		})
	}
	if len(args) > 0 && args[0] == "build" {
		return building(ctx, out, func(out io.Writer) error { return once(ctx, out, nil) })
	}
	if len(args) > 0 && (args[0] == "down" || args[0] == "stop" || args[0] == "rm") {
		return withAttention(ctx, out, c.Project, func(ctx context.Context, out io.Writer) error {
			if args[0] == "down" {
				if onServer() != nil {
					defer leaveHome(context.WithoutCancel(ctx), c.Project)()
				}
				// An extension (AKHQ) on the project's networks would keep docker from removing them; it
				// joins them again when the workspace starts.
				if nets := docker.DetachPlugins(ctx, plugins.ProjectNetworks(c)); len(nets) > 0 {
					fmt.Fprintf(out, "Extensions taken off %s, so the stack can remove it\n", strings.Join(nets, ", "))
				}
			}
			return once(ctx, out, nil)
		})
	}
	return once(ctx, out, nil)
}

// dropStandins removes the stand-ins (switch.sh) of the services about to start: they hold the ports
// their containers publish. One whose service still runs on the developer's machine is made again.
func dropStandins(ctx context.Context, c *config.Config, names []string) {
	var args []string
	for _, svc := range c.Services {
		if svc.Switch && slices.Contains(names, svc.Name) {
			args = append(args, generate.StandinName(c.Project, svc.Name))
		}
	}
	if len(args) > 0 {
		_, _ = run.Output(ctx, "", "docker", append([]string{"rm", "-f"}, args...)...)
	}
}

// changesData: the compose command starts containers or deletes volumes, which an unfinished restore
// of a snapshot rules out.
func changesData(args []string) bool {
	if len(args) == 0 {
		return false
	}
	return slices.Contains([]string{"up", "create", "start", "restart", "run"}, args[0]) ||
		slices.Contains([]string{"down", "rm"}, args[0]) && slices.Contains(args, "-v")
}

// StartAgain starts the containers of services stopped a moment ago, as they were.
func (s *Stack) StartAgain(ctx context.Context, out io.Writer, services []string) error {
	c, st, err := s.Load()
	if err != nil || len(services) == 0 {
		return err
	}
	return s.compose(ctx, c, st, out, append([]string{"start"}, services...)...)
}

// CheckDocker tells whether Docker answers, in words a developer can act on.
func CheckDocker(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := engineAnswers(ctx); err != nil {
		return err
	}
	if _, err := config.ComposeVersion(ctx); err != nil {
		return err
	}
	return nil
}

// engineAnswers is CheckDocker's question to the engine alone; replaced in tests.
var engineAnswers = func(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := run.Output(ctx, "", "docker", "version", "--format", "{{.Server.Version}}"); err != nil {
		if cl := onServer(); cl != nil {
			return fmt.Errorf("Docker on the server %s does not answer: is the server on, and reachable from this network? (%v)", cl.Context().Name, err)
		}
		return fmt.Errorf("Docker does not answer: start Docker Desktop (or the Docker engine) and try again (%v)", err)
	}
	return nil
}

// Listening tells whether something on this machine listens on port: the service runs here.
func Listening(port int) bool {
	if port == 0 {
		return false
	}
	// Both at once: a dev server told "localhost" listens on one of them only (Vite on Windows: ::1).
	found := make(chan bool, 2)
	for _, host := range []string{"127.0.0.1", "::1"} {
		go func() {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 300*time.Millisecond)
			if err == nil {
				conn.Close()
			}
			found <- err == nil
		}()
	}
	return <-found || <-found
}

// switchSees are the ports of this machine that the switch reaches from its container
// (state.SeenFile); known is false when it has not said (it does not run, or an older one does).
func (s *Stack) switchSees() (ports map[int]bool, known bool) {
	data, err := os.ReadFile(filepath.Join(s.Store.Dir(), state.SeenDir, state.SeenFile))
	if err != nil {
		return nil, false
	}
	ports = map[int]bool{}
	for _, line := range strings.Fields(string(data)) {
		if n, err := strconv.Atoi(line); err == nil {
			ports[n] = true
		}
	}
	return ports, true
}

// IsLocal: the service runs on the developer's machine, or is to (pinned); the switch keeps its
// container stopped.
func IsLocal(svc *config.Service, st state.State) bool {
	return svc.Switch && (st.IsPinned(svc.Name) || Listening(svc.LocalPort))
}

// --- starting and stopping ---------------------------------------------------------------------

// Up starts the given services, all that are on when none is given, with the gateway and the
// switch. Images a service lacks are built first. A service on the developer's machine is only
// created, so the switch has a container to start once theirs stops. Starting a service the
// developer stopped makes the switch look after it again. A container that runs and was made without
// rihtim (docker compose up in the project's folder) goes on as it is.
func (s *Stack) Up(ctx context.Context, out io.Writer, names ...string) error {
	return s.up(ctx, out, false, names...)
}

// up is Up; recreate: running containers are created again too (docker compose up
// --force-recreate), keeping their anonymous volumes, which compose hands to the new container.
func (s *Stack) up(ctx context.Context, out io.Writer, recreate bool, names ...string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	var targets []*config.Service
	if len(names) == 0 {
		for _, svc := range c.Services {
			if generate.Enabled(svc, st) {
				targets = append(targets, svc)
			}
		}
	} else {
		for _, name := range names {
			svc, err := service(c, name)
			if err != nil {
				return err
			}
			if !generate.Enabled(svc, st) {
				return fmt.Errorf("%s is off: rihtim enable %s", svc.Name, svc.Label())
			}
			targets = append(targets, svc)
		}
	}

	started := targets
	keep, err := s.keeps(ctx, c, targets, recreate)
	if err != nil {
		return err
	}
	if len(keep) > 0 {
		targets = slices.DeleteFunc(slices.Clone(targets), func(svc *config.Service) bool { return keep[svc.Name] })
		fmt.Fprintf(out, "Running already, left as they are: %s\n", strings.Join(slices.Sorted(maps.Keys(keep)), ", "))
	}

	var missing []string
	for _, svc := range targets {
		if svc.Build != nil && !imageExists(ctx, generate.ImageOf(c, svc)) {
			missing = append(missing, svc.Name)
		}
	}
	announce(out, Plan{Project: c.Project, Services: startsOf(c, targets, nil)})
	if len(missing) > 0 {
		if err := s.Build(ctx, out, "", missing...); err != nil {
			return err
		}
	}

	if err := ensureImages(ctx, c, out, false, imagesOf(c, targets, true)); err != nil {
		return err
	}

	// Listed once, for both port checks; when they cannot be, docker compose says why.
	containers, listErr := docker.Containers(ctx)
	if listErr == nil {
		if err := s.settleGatewayPort(c, st, containers, out, len(names) == 0); err != nil {
			return err
		}
	}
	st, err = s.Store.Update(func(st *state.State) {
		for _, svc := range started {
			st.Stopped = state.Set(st.Stopped, svc.Name, false)
		}
	})
	if err != nil {
		return err
	}
	here := generated(c)
	if c.Gateway.Kind == config.Traefik {
		if plan, err := generate.PlanTraefik(c); err == nil {
			here = append(here, plan.Policy.Helpers()...)
		}
	}
	var there []string
	for _, svc := range targets {
		if IsLocal(svc, st) {
			there = append(there, svc.Name)
		} else {
			here = append(here, svc.Name)
		}
	}
	// The project's own Traefik, taken in as the gateway, can be one that goes on.
	here = slices.DeleteFunc(here, func(name string) bool { return keep[name] })
	// A port held by a program or another project's container stops docker compose at that
	// service's container, and with it every service still waiting for a dependency (a database's
	// healthcheck on a first start): those are left out, the others start in compose's order.
	var held map[string]string
	if listErr == nil {
		held = heldPorts(c, st, containers, here)
	}
	if len(held) > 0 {
		kept := here[:0:0]
		for _, name := range here {
			if _, ok := held[name]; !ok {
				kept = append(kept, name)
			}
		}
		here = kept
	}
	if len(there)+len(held) > 0 {
		skip := map[string]string{}
		for _, name := range there {
			skip[name] = "local"
		}
		for name := range held {
			skip[name] = "port"
		}
		announce(out, Plan{Project: c.Project, Services: startsOf(c, targets, skip)})
	}
	var args []string
	if recreate {
		args = append(args, "--force-recreate")
	}
	args = append(args, here...)
	if len(names) == 0 {
		// Containers of services turned off since.
		args = append(args, "--remove-orphans")
		if c.IsCompose() {
			// Off is a profile never on in a compose workspace: compose keeps their containers.
			s.removeOff(ctx, c, st)
		}
	}
	if len(here) > 0 {
		if err := s.unpause(ctx, c, out, here); err != nil {
			return err
		}
		if len(keep) > 0 {
			// Compose makes a container again when its configuration differs, and rihtim's override makes
			// it differ; also that of a dependency. So those to start are made first, without their
			// dependencies, and then started with no container made again.
			if err := s.compose(ctx, c, st, out, append([]string{"up", "--no-start", "--no-deps"}, args...)...); err != nil {
				return err
			}
			args = append([]string{"--no-recreate"}, here...)
		}
		if err := s.compose(ctx, c, st, out, append([]string{"up", "-d"}, args...)...); err != nil {
			return err
		}
		s.recordConfigHashes(ctx, c, here)
	}
	if len(there) > 0 {
		create := []string{"create"}
		if len(keep) > 0 {
			create = append(create, "--no-recreate")
		}
		if err := s.compose(ctx, c, st, io.Discard, append(create, there...)...); err != nil {
			return err
		}
		fmt.Fprintf(out, "On your machine, not started here: %s\n", strings.Join(there, ", "))
	}
	if len(held) > 0 {
		return heldError(c, held)
	}
	if c.Gateway.Kind != config.NoGateway {
		fmt.Fprintf(out, "Gateway: http://localhost:%d\n", c.Gateway.Port)
	}
	return nil
}

// keeps are the services whose containers a start leaves as they are: made without rihtim, and
// running. recreate: those asked for are made again nevertheless.
func (s *Stack) keeps(ctx context.Context, c *config.Config, targets []*config.Service, recreate bool) (map[string]bool, error) {
	cs, err := containers(ctx, c.Project)
	if err != nil {
		return nil, dockerProblem(ctx, err)
	}
	keep := adopted(cs)
	if recreate {
		for _, svc := range targets {
			delete(keep, svc.Name)
		}
	}
	return keep, nil
}

// heldPorts are the services of here that cannot start for a port held elsewhere (heldServices).
// Ports that cannot be checked are left to docker compose.
func heldPorts(c *config.Config, st state.State, containers []docker.Container, here []string) map[string]string {
	ports, err := hostPorts(c, st)
	if err != nil {
		return nil
	}
	starting := map[string]bool{}
	for _, name := range here {
		starting[name] = true
	}
	mine := map[int]string{}
	for port, svc := range ports {
		if starting[svc] {
			mine[port] = svc
		}
	}
	if len(mine) == 0 {
		return nil
	}
	clashes := portClashes(containers, c.Project, mine)
	if len(clashes) == 0 {
		return nil
	}
	return heldServices(c, here, clashes)
}

// heldError says which services did not start for a held port, and what frees it.
func heldError(c *config.Config, held map[string]string) error {
	names := make([]string, 0, len(held))
	for name := range held {
		names = append(names, name)
	}
	sort.Strings(names)
	var lines, deps []string
	for _, name := range names {
		why := held[name]
		if strings.HasPrefix(why, "depends on ") {
			deps = append(deps, fmt.Sprintf("%s (%s)", name, why))
			continue
		}
		fix := "free the port, or publish the service on another one in its compose file"
		if name == c.GatewayName() {
			switch {
			case strings.HasPrefix(why, fmt.Sprintf("port %d ", c.Gateway.Port)):
				fix = fmt.Sprintf("free the port, or give the gateway another one: gateway.port in %s (now %d)", config.FileName, c.Gateway.Port)
			case strings.HasPrefix(why, fmt.Sprintf("port %d ", c.Gateway.DashboardPort)):
				fix = fmt.Sprintf("free the port, or give the dashboard another one: gateway.dashboard_port in %s (now %d)", config.FileName, c.Gateway.DashboardPort)
			}
		}
		lines = append(lines, fmt.Sprintf("%s did not start: %s; %s", name, why, fix))
	}
	if len(deps) > 0 {
		lines = append(lines, "also not started: "+strings.Join(deps, ", "))
	}
	return errors.New(strings.Join(lines, "\n"))
}

// Stop stops a service's container and keeps it stopped: the switch leaves it alone until it is
// started again.
func (s *Stack) Stop(ctx context.Context, out io.Writer, name string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if st, err = s.Store.Update(func(st *state.State) { st.Stopped = state.Set(st.Stopped, svc.Name, true) }); err != nil {
		return err
	}
	return s.compose(ctx, c, st, out, "stop", svc.Name)
}

// Start starts a service's container, unless it runs on the developer's machine.
func (s *Stack) Start(ctx context.Context, out io.Writer, name string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if IsLocal(svc, st) {
		if _, err := s.Store.Update(func(st *state.State) { st.Stopped = state.Set(st.Stopped, svc.Name, false) }); err != nil {
			return err
		}
		return fmt.Errorf("%s runs on your machine (port %d, or pinned): its container starts once yours stops", svc.Name, svc.LocalPort)
	}
	return s.Up(ctx, out, svc.Name)
}

func (s *Stack) Restart(ctx context.Context, out io.Writer, name string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if IsLocal(svc, st) {
		return fmt.Errorf("%s runs on your machine: restart it there", svc.Name)
	}
	if !s.running(ctx, c.Project, svc.Name) {
		return s.Up(ctx, out, svc.Name)
	}
	return s.compose(ctx, c, st, out, "restart", svc.Name)
}

// Recreate removes a service's container and creates it afresh from its current configuration
// (docker compose up --force-recreate): what a restart does not pick up — a changed file mounted
// into it, a changed variable, or an import its entrypoint only runs on a new container — is
// applied. Its volumes are kept; it starts even when it was stopped.
func (s *Stack) Recreate(ctx context.Context, out io.Writer, name string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if IsLocal(svc, st) {
		return fmt.Errorf("%s runs on your machine: restart it there", svc.Name)
	}
	return s.up(ctx, out, true, svc.Name)
}

// Pin keeps a service's container stopped while the developer runs it, even before its port opens
// (debugging its startup).
func (s *Stack) Pin(ctx context.Context, out io.Writer, name string) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if !svc.Switch {
		return fmt.Errorf("%s is not switched: run it on port %d, the gateway prefers it", svc.Name, svc.LocalPort)
	}
	st, err := s.Store.Update(func(st *state.State) { st.Pinned = state.Set(st.Pinned, svc.Name, true) })
	if err != nil {
		return err
	}
	if err := s.compose(ctx, c, st, io.Discard, "stop", svc.Name); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: pinned to your machine; its container stays stopped until you unpin it.\n", svc.Name)
	return nil
}

// Unpin hands the service back to the switch: its container starts whenever the developer's does
// not run.
func (s *Stack) Unpin(ctx context.Context, out io.Writer, name string) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if _, err := s.Store.Update(func(st *state.State) { st.Pinned = state.Set(st.Pinned, svc.Name, false) }); err != nil {
		return err
	}
	if Listening(svc.LocalPort) {
		fmt.Fprintf(out, "%s: unpinned; its container starts once your process on port %d stops.\n", svc.Name, svc.LocalPort)
		return nil
	}
	if err := s.Up(ctx, out, svc.Name); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: back in Docker.\n", svc.Name)
	return nil
}

// Enable turns a service on (and starts it) or off (and removes its container).
func (s *Stack) Enable(ctx context.Context, out io.Writer, name string, on bool) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if !on && generate.Enabled(svc, st) {
		if err := s.compose(ctx, c, st, out, "rm", "-s", "-f", svc.Name); err != nil {
			return err
		}
	}
	if st, err = s.Store.Update(func(st *state.State) {
		if st.Enabled == nil {
			st.Enabled = map[string]bool{}
		}
		// What it is without a choice of the developer's: rihtim.yaml's, and its profiles'.
		delete(st.Enabled, svc.Name)
		if on == generate.Enabled(svc, *st) {
			delete(st.Enabled, svc.Name)
		} else {
			st.Enabled[svc.Name] = on
		}
	}); err != nil {
		return err
	}
	if on {
		return s.Up(ctx, out, svc.Name)
	}
	// The gateway's routes changed.
	return s.refreshGenerated(ctx, c, st, out)
}

// refreshGenerated applies a change of the stack's services to the gateway and the switch: to their
// containers if the stack runs, else to the generated files only. Nothing is started that was not
// running: the developer starts the stack.
func (s *Stack) refreshGenerated(ctx context.Context, c *config.Config, st state.State, out io.Writer) error {
	for _, g := range generated(c) {
		if s.running(ctx, c.Project, g) {
			return s.compose(ctx, c, st, out, append([]string{"up", "-d", "--no-deps"}, generated(c)...)...)
		}
	}
	_, err := generate.Write(c, st)
	return err
}

func (s *Stack) Down(ctx context.Context, out io.Writer) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	return s.down(ctx, c, st, out)
}

// down is docker compose down; the rules of Traefik Studio go with the stack.
func (s *Stack) down(ctx context.Context, c *config.Config, st state.State, out io.Writer, args ...string) error {
	// Not in the middle of applying them.
	studioMu.Lock()
	defer studioMu.Unlock()
	if err := s.compose(ctx, c, st, out, append([]string{"down", "--remove-orphans"}, args...)...); err != nil {
		return err
	}
	return s.clearStudio(ctx, c, st, out)
}

// installFresh: before the first container of a workspace made with import --fresh, the volumes its compose project has
// from before (an earlier run of the project, a workspace of the same name) are deleted with the
// project's containers, so it is installed afresh, as a database's init scripts expect. Done once:
// a workspace marked fresh when it was made (state.MarkFresh), never one in use. Any other
// workspace uses the volumes that are there.
func (s *Stack) installFresh(ctx context.Context, c *config.Config, st state.State, out io.Writer) error {
	if cur, err := s.Store.Load(); err != nil || !cur.Fresh {
		return err
	}
	if s.KeepVolumesOnStart {
		_, err := s.Store.Update(func(st *state.State) { st.Fresh = false })
		return err
	}
	before, err := docker.ProjectVolumes(ctx, c.Project)
	if err != nil {
		return fmt.Errorf("the volumes of %s: %w", c.Project, err)
	}
	if len(before) > 0 {
		fmt.Fprintf(out, "First start of the workspace: the volumes the project %s has from before are deleted, so it is installed afresh: %s\n",
			c.Project, strings.Join(before, ", "))
		if err := s.compose(ctx, c, st, io.Discard, "down", "-v", "--remove-orphans"); err != nil {
			return err
		}
		// Those its compose files no longer declare.
		left, _ := docker.ProjectVolumes(ctx, c.Project)
		for _, v := range left {
			if err := docker.RemoveVolume(ctx, v); err != nil {
				fmt.Fprintf(out, "warning: %s is kept: %v\n", v, err)
			}
		}
	}
	_, err = s.Store.Update(func(st *state.State) { st.Fresh = false })
	return err
}

// Reset removes the stack with its volumes: the database is installed afresh on the next up.
func (s *Stack) Reset(ctx context.Context, out io.Writer) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	return s.down(ctx, c, st, out, "-v")
}

// --- building and updating ---------------------------------------------------------------------

// RefOf is what a built service is built from: the developer's choice, else rihtim.yaml's.
func RefOf(svc *config.Service, st state.State) string {
	if ref := st.Refs[svc.Name]; ref != "" {
		return ref
	}
	if svc.Build != nil {
		return svc.Build.Ref
	}
	return ""
}

// Build builds the given services (every built one when none is given) from ref, or each one's own
// ref when ref is empty.
func (s *Stack) Build(ctx context.Context, out io.Writer, ref string, names ...string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	targets, err := builtServices(c, names)
	if err != nil {
		return err
	}
	builds := make([]string, 0, len(targets))
	for _, svc := range targets {
		builds = append(builds, svc.Name)
	}
	announce(out, Plan{Project: c.Project, Builds: builds})
	var built []string
	for _, svc := range targets {
		if svc.Build.Plain() {
			fmt.Fprintf(out, "%s: building %s as it is\n", svc.Name, c.Abs(svc.Build.Context))
			built = append(built, svc.Name)
			continue
		}
		r := ref
		if r == "" {
			r = RefOf(svc, st)
		}
		_, err := source.Prepare(ctx, source.Request{
			Root:    c.HomeDir(),
			Service: svc.Name,
			RepoDir: c.Abs(c.Repos[svc.Build.Repo].Dir),
			Ref:     r,
			Context: svc.Build.Context,
		}, out)
		if err != nil {
			return err
		}
		built = append(built, svc.Name)
	}
	return s.compose(ctx, c, st, out, append([]string{"build"}, built...)...)
}

func builtServices(c *config.Config, names []string) ([]*config.Service, error) {
	var out []*config.Service
	if len(names) == 0 {
		for _, svc := range c.Services {
			if svc.Build != nil {
				out = append(out, svc)
			}
		}
		return out, nil
	}
	for _, name := range names {
		svc, err := service(c, name)
		if err != nil {
			return nil, err
		}
		if svc.Build == nil {
			return nil, fmt.Errorf("%s is pulled as an image (%s), not built", svc.Name, svc.Image)
		}
		out = append(out, svc)
	}
	return out, nil
}

// Update brings services to the latest: built ones are rebuilt from their ref's latest commit,
// pulled ones pulled again; then they are restarted (created only, if on the developer's machine).
func (s *Stack) Update(ctx context.Context, out io.Writer, ref string, names ...string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	var built, pulled []string
	if len(names) == 0 {
		for _, svc := range c.Services {
			if svc.Build != nil {
				built = append(built, svc.Name)
			}
		}
	}
	for _, name := range names {
		svc, err := service(c, name)
		if err != nil {
			return err
		}
		if svc.Build != nil {
			built = append(built, svc.Name)
		} else if ref != "" {
			return fmt.Errorf("%s is pulled as an image: its tag is in rihtim.yaml or .env, not a ref", svc.Name)
		} else {
			pulled = append(pulled, svc.Name)
		}
	}
	if len(built) > 0 {
		if err := s.Build(ctx, out, ref, built...); err != nil {
			return err
		}
	}
	if len(pulled) > 0 {
		if EnsureImage != nil {
			var svcs []*config.Service
			for _, name := range pulled {
				svcs = append(svcs, c.Service(name))
			}
			if err := ensureImages(ctx, c, out, true, imagesOf(c, svcs, false)); err != nil {
				return err
			}
		} else if err := s.compose(ctx, c, st, out, append([]string{"pull"}, pulled...)...); err != nil {
			return err
		}
	}
	var on []string
	for _, name := range append(built, pulled...) {
		if svc := c.Service(name); generate.Enabled(svc, st) {
			on = append(on, name)
		}
	}
	if len(on) == 0 {
		return nil
	}
	return s.Up(ctx, out, on...)
}

// EnsureImage, where it is set, gets an image through the registries Rıhtım pulls from
// (internal/pull, set by the app): where the engine does not have it, or always (an update).
// Without it, docker compose pulls what it lacks itself.
var EnsureImage func(ctx context.Context, image, reason string, always bool, out io.Writer) error

// imagesOf are the images the services pull (built ones are left out), once each, with the
// gateway's and the switch's where generated says so; an image still holding a variable compose
// fills in is left to compose.
func imagesOf(c *config.Config, svcs []*config.Service, generated bool) []string {
	var out []string
	seen := map[string]bool{}
	add := func(image string) {
		image = strings.TrimSpace(image)
		if image == "" || strings.Contains(image, "$") || seen[image] {
			return
		}
		seen[image] = true
		out = append(out, image)
	}
	for _, svc := range svcs {
		if svc != nil && svc.Build == nil {
			add(svc.Image)
		}
	}
	if generated {
		if c.Gateway.Kind != config.NoGateway {
			add(c.Gateway.Image)
		}
		add(c.Switch.Image)
	}
	return out
}

// Images are every image the workspace runs, for an offline bundle: its services' that are on
// (pulled, or built here), the gateway's and the switch's.
func (s *Stack) Images() ([]string, error) {
	c, st, err := s.Load()
	if err != nil {
		return nil, err
	}
	var on []*config.Service
	var built []string
	for _, svc := range c.Services {
		if !generate.Enabled(svc, st) {
			continue
		}
		if svc.Build != nil {
			built = append(built, generate.ImageOf(c, svc))
		} else {
			on = append(on, svc)
		}
	}
	return append(imagesOf(c, on, true), built...), nil
}

// ensureImages gets the images through EnsureImage (nothing where it is not set), one after the
// other: the first that cannot be had stops the start, as compose would.
func ensureImages(ctx context.Context, c *config.Config, out io.Writer, always bool, images []string) error {
	if EnsureImage == nil {
		return nil
	}
	announceImages(ctx, c, out, always, images)
	for _, image := range images {
		if err := EnsureImage(ctx, image, "workspace "+c.Project, always, out); err != nil {
			// With Docker gone no image looks like it is here: that is what to tell, not a download.
			if ctx.Err() == nil {
				if gone := engineAnswers(ctx); gone != nil {
					return gone
				}
			}
			return fmt.Errorf("could not pull %s: %w", image, err)
		}
	}
	return nil
}

// SetRef makes a built service be built from ref from now on; "" goes back to rihtim.yaml's.
func (s *Stack) SetRef(name, ref string) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if svc.Build == nil {
		return fmt.Errorf("%s is pulled as an image, not built", svc.Name)
	}
	if svc.Build.Plain() {
		return fmt.Errorf("%s is built from a directory as it is, not from a ref", svc.Name)
	}
	_, err = s.Store.Update(func(st *state.State) {
		if st.Refs == nil {
			st.Refs = map[string]string{}
		}
		if ref == svc.Build.Ref {
			ref = ""
		}
		st.Refs[svc.Name] = ref
	})
	return err
}

// Branches are the branches of a built service's repository, as its origin has them now.
func (s *Stack) Branches(ctx context.Context, name string) ([]string, error) {
	c, _, err := s.Load()
	if err != nil {
		return nil, err
	}
	svc, err := service(c, name)
	if err != nil {
		return nil, err
	}
	if svc.Build == nil {
		return nil, fmt.Errorf("%s is pulled as an image, not built", svc.Name)
	}
	if svc.Build.Plain() {
		return nil, fmt.Errorf("%s is built from a directory, which has no branches", svc.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	branches, err := source.Branches(ctx, c.Abs(c.Repos[svc.Build.Repo].Dir))
	sort.Strings(branches)
	return branches, err
}

// --- environment ---------------------------------------------------------------------------------

// SetEnv overrides a container variable of a service (value nil: back to rihtim.yaml's) and
// recreates the container with it, unless the service runs on the developer's machine.
func (s *Stack) SetEnv(ctx context.Context, out io.Writer, name string, values map[string]*string) error {
	return s.setEnv(ctx, out, name, values, false)
}

// setEnv; start: its container is made again also where it does not run now.
func (s *Stack) setEnv(ctx context.Context, out io.Writer, name string, values map[string]*string, start bool) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	st, err := s.Store.Update(func(st *state.State) {
		if st.Env == nil {
			st.Env = map[string]map[string]string{}
		}
		env := st.Env[svc.Name]
		if env == nil {
			env = map[string]string{}
		}
		for k, v := range values {
			if base, ok := svc.Env.Get(k); v == nil || (ok && base == *v) {
				delete(env, k)
			} else {
				env[k] = *v
			}
		}
		st.Env[svc.Name] = env
	})
	if err != nil {
		return err
	}
	if !generate.Enabled(svc, st) || IsLocal(svc, st) || st.IsStopped(svc.Name) || !start && !s.running(ctx, c.Project, svc.Name) {
		_, err := generate.Write(c, st)
		return err
	}
	return s.compose(ctx, c, st, out, "up", "-d", svc.Name)
}

// HostEnv is a service's environment for running it on the developer's machine. In a compose
// workspace: its container's, with host_env over it (what differs there: localhost for another
// service, say).
func (s *Stack) HostEnv(name string) (*config.Service, config.Pairs, error) {
	c, st, err := s.Load()
	if err != nil {
		return nil, nil, err
	}
	svc, err := service(c, name)
	if err != nil {
		return nil, nil, err
	}
	return svc, IDEValues(c, st, svc), nil
}

// IDEValues is HostEnv for a configuration already loaded.
func IDEValues(c *config.Config, st state.State, svc *config.Service) config.Pairs {
	if !c.IsCompose() {
		return svc.HostEnv
	}
	// The container's, a value naming another service of the stack with localhost and the port
	// this machine reaches it on in its place (machineValues), host_env over it.
	docker := svc.Env.With(st.Env[svc.Name])
	host := machineValues(c, svc, docker)
	for _, p := range svc.HostEnv {
		host[p.Key] = p.Value
	}
	return docker.With(host)
}

// WriteHostEnvFile writes the host environment as a .env file, which IntelliJ (EnvFile) and VS Code
// load, and returns its path.
func (s *Stack) WriteHostEnvFile(name string) (string, error) {
	svc, env, err := s.HostEnv(name)
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.Store.Dir(), "env", svc.Name+".env")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(FormatDotenv(env)+"\n"), 0o600)
}

// FormatDotenv writes env as a .env file's lines. A value the readers would not take as it is (a #
// begins a comment for some, blanks around it are cut) is quoted: in single quotes, which every reader
// takes literally, unless it has one itself or several lines.
func FormatDotenv(env config.Pairs) string {
	lines := make([]string, len(env))
	for i, p := range env {
		v := p.Value
		switch {
		case !strings.ContainsAny(v, "#\r\n") && strings.TrimSpace(v) == v && (v == "" || !strings.ContainsRune("'\"`", rune(v[0]))):
		case !strings.ContainsAny(v, "'\r\n"):
			v = "'" + v + "'"
		default:
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", `\n`).Replace(v) + `"`
		}
		lines[i] = p.Key + "=" + v
	}
	return strings.Join(lines, "\n")
}

// FormatIntelliJ writes env for the Environment variables field of IntelliJ's run configurations:
// KEY=value;KEY=value. A value that would end early there is in double quotes, as IntelliJ writes it
// itself since 2025.3.
func FormatIntelliJ(env config.Pairs) string {
	pairs := make([]string, len(env))
	for i, p := range env {
		v := p.Value
		if strings.ContainsAny(v, ";\n") || strings.HasPrefix(v, `"`) {
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
		}
		pairs[i] = p.Key + "=" + v
	}
	return strings.Join(pairs, ";")
}

// --- logs ----------------------------------------------------------------------------------------

type LogOptions struct {
	Follow     bool
	Tail       int
	Timestamps bool
	// Only from this time on (Docker's timestamp of a line, that one included); of one service.
	Since string
	// Without the "service |" prefix: for one service's view.
	NoPrefix bool
}

// Logs writes the containers' logs to out until ctx ends (Follow) or they are written.
func (s *Stack) Logs(ctx context.Context, out io.Writer, opts LogOptions, names ...string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	// One service: its container's log straight from Docker. docker compose logs reads the whole
	// project (every compose file, include, env file) before the first line, seconds on Docker
	// Desktop.
	if len(names) == 1 {
		id, err := logContainer(ctx, c, names[0])
		if err != nil {
			return err
		}
		if id != "" {
			err := dockerLogs(ctx, out, id, opts)
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
	args := []string{"logs", "--no-color"}
	if opts.Follow {
		args = append(args, "--follow")
	}
	if opts.Tail > 0 {
		args = append(args, "--tail", strconv.Itoa(opts.Tail))
	}
	if opts.Timestamps {
		args = append(args, "--timestamps")
	}
	if opts.NoPrefix {
		args = append(args, "--no-log-prefix")
	}
	for _, name := range names {
		if isGenerated(c, name) {
			args = append(args, name)
			continue
		}
		svc, err := service(c, name)
		if err != nil {
			return err
		}
		args = append(args, svc.Name)
	}
	err = s.compose(ctx, c, st, out, args...)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// LogContainer is the container whose log is the service's, "" if it has none.
func (s *Stack) LogContainer(ctx context.Context, name string) (string, error) {
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	return logContainer(ctx, c, name)
}

func logContainer(ctx context.Context, c *config.Config, name string) (string, error) {
	if !isGenerated(c, name) {
		svc, err := service(c, name)
		if err != nil {
			return "", err
		}
		name = svc.Name
	}
	return containerOf(ctx, c.Project, name), nil
}

// containerOf is the container of a service of the compose project, "" if it has none.
func containerOf(ctx context.Context, project, service string) string {
	out, err := run.Output(ctx, "", "docker", "ps", "-a", "-q", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+project,
		"--filter", "label=com.docker.compose.service="+service)
	if err != nil {
		return ""
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// dockerLogs writes a container's log to out, its output and its errors in the order they came.
func dockerLogs(ctx context.Context, out io.Writer, id string, opts LogOptions) error {
	args := []string{"logs"}
	if opts.Follow {
		args = append(args, "--follow")
	}
	if opts.Tail > 0 {
		args = append(args, "--tail", strconv.Itoa(opts.Tail))
	}
	if opts.Timestamps {
		args = append(args, "--timestamps")
	}
	if opts.Since != "" {
		args = append(args, "--since", opts.Since)
	}
	cmd := run.Command(ctx, "docker", append(args, id)...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return run.Error("docker", args, err, "")
	}
	return nil
}

// Profile is a compose profile of the workspace: its services are in the stack while it is on.
type Profile struct {
	Name     string   `json:"name"`
	On       bool     `json:"on"`
	Services []string `json:"services"`
}

// Profiles are the workspace's compose profiles, in the order the services give them.
func (s *Stack) Profiles() ([]Profile, error) {
	c, st, err := s.Load()
	if err != nil {
		return nil, err
	}
	var out []Profile
	index := map[string]int{}
	for _, svc := range c.Services {
		for _, p := range svc.Profiles {
			i, ok := index[p]
			if !ok {
				i = len(out)
				index[p] = i
				out = append(out, Profile{Name: p, On: st.ProfileOn(p)})
			}
			out[i].Services = append(out[i].Services, svc.Name)
		}
	}
	return out, nil
}

// SetProfile turns a compose profile on (its services join the stack, not started: Start all, or
// each one's Start, starts them) or off (the services it alone kept in the stack are stopped and
// removed). A service turned on or off by hand follows the profile again.
func (s *Stack) SetProfile(ctx context.Context, out io.Writer, name string, on bool) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	var members []*config.Service
	before := map[string]bool{}
	for _, svc := range c.Services {
		for _, p := range svc.Profiles {
			if p == name {
				members = append(members, svc)
				before[svc.Name] = generate.Enabled(svc, st)
				break
			}
		}
	}
	if len(members) == 0 {
		return fmt.Errorf("no service has the profile %s", name)
	}
	change := func(st *state.State) {
		var kept []string
		for _, p := range st.Profiles {
			if p != name {
				kept = append(kept, p)
			}
		}
		if on {
			kept = append(kept, name)
		}
		st.Profiles = kept
		for _, m := range members {
			delete(st.Enabled, m.Name)
		}
	}
	// What leaves the stack is removed first, while the compose file still has it (as Enable does).
	next := st
	next.Enabled = map[string]bool{}
	for k, v := range st.Enabled {
		next.Enabled[k] = v
	}
	next.Profiles = append([]string(nil), st.Profiles...)
	change(&next)
	var gone, up, keptByOther []string
	for _, m := range members {
		now := generate.Enabled(m, next)
		if before[m.Name] && !now {
			gone = append(gone, m.Name)
		}
		if now {
			up = append(up, m.Name)
			if !on {
				keptByOther = append(keptByOther, m.Name)
			}
		}
	}
	if len(gone) > 0 {
		if err := s.compose(ctx, c, st, out, append([]string{"rm", "-s", "-f"}, gone...)...); err != nil {
			return err
		}
	}
	if st, err = s.Store.Update(change); err != nil {
		return err
	}
	if on && len(up) > 0 {
		fmt.Fprintf(out, "Added to stack (not started): %s. Start all starts them.\n", strings.Join(up, ", "))
	} else if !on {
		if len(gone) > 0 {
			fmt.Fprintf(out, "Removed from stack: %s.\n", strings.Join(gone, ", "))
		}
		if len(keptByOther) > 0 {
			fmt.Fprintf(out, "Still kept on by other active profile(s): %s.\n", strings.Join(keptByOther, ", "))
		}
	}
	// The gateway's routes changed.
	return s.refreshGenerated(ctx, c, st, out)
}

func profileExists(c *config.Config, name string) bool {
	for _, svc := range c.Services {
		for _, p := range svc.Profiles {
			if p == name {
				return true
			}
		}
	}
	return false
}

// EnsureProfile turns the first profile on in a workspace with profiles and none on, starting
// nothing: a workspace with profiles always has one on.
func (s *Stack) EnsureProfile() error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	first := ""
	for _, svc := range c.Services {
		for _, p := range svc.Profiles {
			if st.ProfileOn(p) {
				return nil
			}
			if first == "" {
				first = p
			}
		}
	}
	if first == "" {
		return nil
	}
	if st, err = s.Store.Update(func(st *state.State) { st.Profiles = append(st.Profiles, first) }); err != nil {
		return err
	}
	_, err = generate.Write(c, st)
	return err
}
