// rihtim (Rıhtım) runs a workspace from rihtim.yaml: every service in Docker behind one gateway
// until you start it on your machine, where the gateway then sends its requests and the switch
// stops its container. It makes workspaces of docker compose projects (import) and moves them
// between machines (export).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/report"
	runner "github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// Set by the release build.
var version = "dev"

const usage = `Usage: rihtim [-C <workspace>] <command> [arguments]

Workspaces
  import <folder | compose file | bundle.zip> [--to <folder>] [--link | --in-place] [--name <project>]
         [-f <compose file>]... [--off <service>]... [--fresh] [--dry-run | --json] [--force]
                           make a workspace of a docker compose project: the project is copied
                           into a new folder (default: <workspaces folder>/<name>), the original
                           is not touched; --in-place: rihtim.yaml next to its compose file, edits
                           go to the project's own files; --link: nothing is copied or written
                           into the project, edits go to its files, rihtim.yaml is in a folder of
                           its own (for a project docker compose up runs already). docker compose reads the project as it
                           is (-f: its compose files, default the main one); rihtim.yaml only
                           names them and holds what compose has no word for. --off keeps a
                           service out of the stack until it is turned on. The volumes the
                           project has in Docker from before are kept and used; --fresh: the new
                           workspace's first start deletes them, for a fresh install. A bundle (export zip) is unpacked the same way
  migrate [-f <compose file>]... [--dry-run]
                           an older workspace, whose rihtim.yaml defines the services itself:
                           rihtim.yaml names the compose files instead (kept: the project name,
                           the services off, the builds' checkouts; the old file is rihtim.yaml.bak)
  export zip <file.zip> [--with-env] [--leave-out <id>] [--keep <id>]
                           the workspace with every file it uses, for another machine (import it)
  export compose <folder>  the workspace as a plain docker compose project, no rihtim needed
  workspaces [add <folder> | remove <folder or name>]
                           the workspaces this machine knows; -C takes their names too
  workspaces delete [--yes] <folder or name>
                           delete a workspace and all it left: its folder (in a project's own
                           folder, only Rıhtım's files), containers, volumes, built images, backup jobs
  workspaces home [<folder> | --default]
                           the workspaces folder, where new ones are made (Documents\Rihtim)

The stack
  up [service...]          start the stack (or the services); builds images it lacks
  watch [service...]       start the services with develop.watch in their compose entry and follow
                           their source files (docker compose watch) until Ctrl+C
  down                     stop the stack, keeping its data
  reset [-y]               stop the stack and delete its data (after a schema change: fresh install)
  status [--json]          what runs where, and which commit each image was built from

Services
  start|stop|restart <service>
                           a stopped service stays stopped: the switch does not start it again
  recreate <service>       remove its container and create it afresh, keeping its volumes
                           (picks up changed mounted files and variables a restart does not)
  replace-realm <service>  Keycloak: import its realm files again, replacing the realms that exist
  update [service...] [--ref <ref>]
                           rebuild from the ref's latest commit (pull, for images) and restart
  build [service...] [--ref <ref>]
                           the same without restarting
  ref <service> [<ref> | --reset]
                           the ref a service is built from from now on (rihtim update applies it)
  branches <service>       the branches of the service's repository
  enable|disable <service> put a service in the stack, or take it out
  profiles                 the compose profiles, which are on and their services
  profile on|off <profile> turn a profile on (its services start) or off, like compose --profile
  logs [-n <lines>] [--no-follow] [service...]
                           the containers' logs (switch: what was stopped and started, and why)

Running a service on your machine
  env <service> [--intellij]
                           its environment there; also written to .rihtim/env/<service>.env
  local <service>          keep its container stopped even while yours is not up (debugging its
                           startup); prints its environment
  docker <service>         undo local: its container starts whenever yours is not up

Configuration
  files <service> [--json] the files of the workspace it reads: env files, mounted files and folders
  yaml <service> [--compose | --json]
                           its entry in its compose file and in rihtim.yaml (--compose: what
                           docker compose gets for it, Rıhtım's override merged)
  traefik                  the gateway as JSON: the routes' routers, the project's middlewares and
                           certificates, the running Traefik's routers and entry points
  trace <url or path> [--json]
                           follow a request through its route and middlewares: the path the
                           service gets (rihtim trace https://localhost/api/train/health)
  check                    validate rihtim.yaml and .env
  generate                 write Rıhtım's override and the gateway's config (.rihtim/generated)
  version

When something goes wrong
  why [service...] [--json]
                           why a service does not work: the cause, the log line that shows it and
                           what to do (without a name: every service that does not work)
  mcp                      let an AI tool (Claude Code, or a program with a local model) ask the same:
                           the tool starts this command itself and speaks MCP with it. It only reads,
                           and passwords are taken out of every answer
  report [<folder>]        write a problem report: Rıhtım's log, and how the computer, Docker and the
                           workspace are, without passwords, addresses and names (default: Downloads)

Services are named as in the compose files, or by their short names. The workspace is the directory with
rihtim.yaml: -C (a folder or a listed workspace's name), else RIHTIM_HOME, else the current
directory or a parent, else the program's own.
`

// The commands of a workspace. Any other word is a mistake wherever it is typed, so it is told before a
// workspace is looked for.
var workspaceCommands = []string{
	"check", "generate", "up", "watch", "down", "reset", "status", "start", "stop", "restart", "recreate", "replace-realm",
	"update", "build", "ref", "branches", "enable", "disable", "profiles", "profile", "logs", "env", "local", "docker",
	"export", "files", "yaml", "traefik", "trace", "why",
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "rihtim:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	global := flag.NewFlagSet("rihtim", flag.ContinueOnError)
	global.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	dir := global.String("C", "", "the workspace: the directory with rihtim.yaml")
	showVersion := global.Bool("version", false, "print the version")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = global.Args()
	if *showVersion {
		args = []string{"version"}
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	if args[0] == "version" {
		fmt.Println("rihtim", version)
		return nil
	}
	cmd, args := args[0], args[1:]
	names, _ := report.Start(report.CommandLog, version)
	defer applog.Close()
	began := time.Now()
	applog.For("command").Info("rihtim "+cmd, "cmd", args)
	err := runCommand(*dir, cmd, args, names)
	if err != nil {
		applog.For("command").Error("rihtim "+cmd+" failed", "ms", time.Since(began).Milliseconds(), "err", err)
	}
	return err
}

func runCommand(dir, cmd string, args []string, names *anon.Anon) error {
	// Commands that need no workspace.
	switch cmd {
	case "import":
		return importCmd(args)
	case "workspaces":
		return workspacesCmd(args)
	case "report":
		return reportCmd(dir, args, names)
	case "mcp":
		return mcpCmd(dir)
	case "migrate":
		root, err := workspace(dir)
		if err != nil {
			return err
		}
		return migrateCmd(root, args)
	}
	if !slices.Contains(workspaceCommands, cmd) {
		return fmt.Errorf("unknown command %q (rihtim help)", cmd)
	}

	root, err := workspace(dir)
	if err != nil {
		return err
	}
	s, err := stack.Open(root)
	if err != nil {
		return err
	}
	var once sync.Once // its names are not to be in the log
	s.Loaded = func(c *config.Config) { once.Do(func() { report.Learn(names, c) }) }
	if err := s.UseItsEngine(); err != nil {
		return err
	}
	// The docker commands go to the engine the rest of Rıhtım asks.
	runner.SetExtraEnv(func() []string { return docker.DefaultManager().ActiveClient().CLIEnv() })
	defer docker.DefaultManager().Close()
	ctx, stop := untilStopped()
	defer stop()
	out := os.Stdout

	needs := func(n int) error {
		if len(args) < n {
			return fmt.Errorf("%s needs a service (rihtim help)", cmd)
		}
		return nil
	}
	switch cmd {
	case "check":
		c, _, err := s.Load()
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d services, project %s", config.FileName, len(c.Services), c.Project)
		if c.Gateway.Kind != config.NoGateway {
			fmt.Printf(", gateway http://localhost:%d", c.Gateway.Port)
		}
		fmt.Println()
		for _, w := range c.Warnings {
			fmt.Println("warning:", w)
		}
		return nil
	case "generate":
		c, st, err := s.Load()
		if err != nil {
			return err
		}
		warnings, err := generate.Write(c, st)
		for _, w := range warnings {
			fmt.Println("warning:", w)
		}
		if err == nil {
			fmt.Println("Written to", generate.FilesOf(c.HomeDir()).Dir)
		}
		return err
	case "up":
		if err := dockerCheck(ctx); err != nil {
			return err
		}
		return s.Up(ctx, out, args...)
	case "watch":
		return s.Watch(ctx, out, args...)
	case "down":
		return s.Down(ctx, out)
	case "reset":
		if !(len(args) > 0 && args[0] == "-y") && !confirm("Deletes the stack's database and every other volume. Continue?") {
			return errors.New("cancelled")
		}
		return s.Reset(ctx, out)
	case "status":
		if len(args) > 0 && args[0] == "--json" {
			services, err := s.Status(ctx)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(services)
		}
		return status(ctx, s)
	case "start", "stop", "restart", "recreate", "replace-realm":
		if err := needs(1); err != nil {
			return err
		}
		for _, name := range args {
			var err error
			switch cmd {
			case "start":
				err = s.Start(ctx, out, name)
			case "stop":
				err = s.Stop(ctx, out, name)
			case "recreate":
				err = s.Recreate(ctx, out, name)
			case "replace-realm":
				err = s.ReplaceRealm(ctx, out, name)
			default:
				err = s.Restart(ctx, out, name)
			}
			if err != nil {
				return err
			}
		}
		return nil
	case "update", "build":
		ref, names, err := refArgs(args)
		if err != nil {
			return err
		}
		if err := dockerCheck(ctx); err != nil {
			return err
		}
		if cmd == "build" {
			return s.Build(ctx, out, ref, names...)
		}
		return s.Update(ctx, out, ref, names...)
	case "ref":
		if err := needs(1); err != nil {
			return err
		}
		ref := ""
		if len(args) > 1 && args[1] != "--reset" {
			ref = args[1]
		}
		if len(args) == 1 {
			c, st, err := s.Load()
			if err != nil {
				return err
			}
			svc := c.Service(args[0])
			if svc == nil || svc.Build == nil {
				return fmt.Errorf("%s is not a built service", args[0])
			}
			fmt.Println(stack.RefOf(svc, st))
			return nil
		}
		if err := s.SetRef(args[0], ref); err != nil {
			return err
		}
		what := ref
		if what == "" || what == config.WorkingTreeRef {
			what = "its default"
			if c, st, err := s.Load(); err == nil {
				if svc := c.Service(args[0]); svc != nil && svc.Build != nil {
					what = stack.RefOf(svc, st)
				}
			}
		}
		if what == config.WorkingTreeRef {
			what = "the working tree as it is"
		}
		fmt.Printf("%s: built from %s from now on; rihtim update %s builds it.\n", args[0], what, args[0])
		return nil
	case "branches":
		if err := needs(1); err != nil {
			return err
		}
		branches, err := s.Branches(ctx, args[0])
		if err != nil {
			return err
		}
		fmt.Println(strings.Join(branches, "\n"))
		return nil
	case "enable", "disable":
		if err := needs(1); err != nil {
			return err
		}
		return s.Enable(ctx, out, args[0], cmd == "enable")
	case "profiles":
		profiles, err := s.Profiles()
		if err != nil {
			return err
		}
		if len(profiles) == 0 {
			fmt.Println("No compose profiles in this workspace.")
			return nil
		}
		for _, p := range profiles {
			fmt.Printf("%-3s %-16s %s\n", map[bool]string{true: "on", false: "off"}[p.On], p.Name, strings.Join(p.Services, ", "))
		}
		return nil
	case "profile":
		if err := needs(2); err != nil {
			return err
		}
		if args[0] != "on" && args[0] != "off" {
			return errors.New("rihtim profile on|off <profile>")
		}
		return s.SetProfile(ctx, out, args[1], args[0] == "on")
	case "logs":
		fs := flag.NewFlagSet("logs", flag.ContinueOnError)
		tail := fs.Int("n", 200, "lines of the past to show")
		noFollow := fs.Bool("no-follow", false, "print and exit")
		if err := fs.Parse(args); err != nil {
			return err
		}
		return s.Logs(ctx, out, stack.LogOptions{Follow: !*noFollow, Tail: *tail}, fs.Args()...)
	case "env":
		if err := needs(1); err != nil {
			return err
		}
		return printEnv(s, args[0], len(args) > 1 && args[1] == "--intellij")
	case "local":
		if err := needs(1); err != nil {
			return err
		}
		if err := s.Pin(ctx, out, args[0]); err != nil {
			return err
		}
		fmt.Println()
		return printEnv(s, args[0], false)
	case "docker":
		if err := needs(1); err != nil {
			return err
		}
		return s.Unpin(ctx, out, args[0])
	case "export":
		return exportCmd(s, args)
	case "files":
		if err := needs(1); err != nil {
			return err
		}
		return filesCmd(s, args[0], len(args) > 1 && args[1] == "--json")
	case "yaml":
		if err := needs(1); err != nil {
			return err
		}
		y, err := s.YAML(args[0])
		if err != nil {
			return err
		}
		if len(args) > 1 && args[1] == "--compose" {
			fmt.Print(y.Compose)
			return nil
		}
		if len(args) > 1 && args[1] == "--json" {
			return printJSON(y)
		}
		for i, sec := range y.Sections {
			if i > 0 {
				fmt.Println()
			}
			missing := ""
			if sec.Missing {
				missing = " (not in the file yet: the defaults apply)"
			}
			fmt.Printf("# %s › %s%s\n%s", sec.File, sec.Path, missing, sec.Text)
		}
		return nil
	case "why":
		return whyCmd(ctx, s, args)
	case "traefik":
		info, err := s.Traefik(ctx)
		if err != nil {
			return err
		}
		return printJSON(info)
	case "trace":
		if err := needs(1); err != nil {
			return err
		}
		info, err := s.Traefik(ctx)
		if err != nil {
			return err
		}
		t, err := s.Trace(info, args[0])
		if err != nil {
			return err
		}
		if len(args) > 1 && args[1] == "--json" {
			return printJSON(t)
		}
		return printTrace(t)
	}
	return fmt.Errorf("unknown command %q (rihtim help)", cmd)
}

func workspace(flagDir string) (string, error) {
	if flagDir != "" {
		if _, err := os.Stat(flagDir); err != nil {
			if root := workspaces.Resolve(flagDir); root != "" {
				return root, nil
			}
		}
		return stack.Find(flagDir)
	}
	if home := os.Getenv("RIHTIM_HOME"); home != "" {
		return stack.Find(home)
	}
	if wd, err := os.Getwd(); err == nil {
		if root, err := stack.Find(wd); err == nil {
			return root, nil
		}
		// In the folder of a project opened where it is: its workspace is elsewhere.
		for dir := wd; ; dir = filepath.Dir(dir) {
			if root := workspaces.LinkedTo(dir); root != "" {
				return root, nil
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		if root, err := stack.Find(filepath.Dir(exe)); err == nil {
			return root, nil
		}
	}
	return "", fmt.Errorf("no %s found: run rihtim in a workspace folder, or give one with -C", config.FileName)
}

func dockerCheck(ctx context.Context) error {
	return stack.CheckDocker(ctx)
}

func refArgs(args []string) (string, []string, error) {
	var ref string
	var names []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--ref" {
			if i+1 >= len(args) {
				return "", nil, errors.New("--ref needs a branch, tag or commit")
			}
			ref = args[i+1]
			i++
			continue
		}
		names = append(names, args[i])
	}
	return ref, names, nil
}

func printEnv(s *stack.Stack, name string, intellij bool) error {
	svc, env, err := s.HostEnv(name)
	if err != nil {
		return err
	}
	path, err := s.WriteHostEnvFile(name)
	if err != nil {
		return err
	}
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	if intellij {
		fmt.Println(stack.FormatIntelliJ(env))
		return nil
	}
	fmt.Printf("Environment for %s on your machine (also in %s, which IntelliJ's EnvFile and VS Code load):\n\n", svc.Name, path)
	fmt.Println(stack.FormatDotenv(env))
	if svc.LocalPort != 0 {
		fmt.Printf("\nRun it on port %d", svc.LocalPort)
		if svc.Route != "" {
			fmt.Printf("; the gateway sends http://localhost:%d%s to it", c.Gateway.Port, svc.Route)
		}
		fmt.Println(".")
	}
	return nil
}

func status(ctx context.Context, s *stack.Stack) error {
	services, err := s.Status(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SERVICE\tWHERE\tCONTAINER\tBUILT FROM\tURL")
	for _, ss := range services {
		where := ss.Where
		switch ss.Where {
		case stack.WhereHost:
			where = fmt.Sprintf("your machine :%d", ss.LocalPort)
		case stack.WherePinned:
			where = fmt.Sprintf("NOWHERE: pinned, nothing on :%d", ss.LocalPort)
		case stack.WhereStopped:
			where = "stopped by you"
		case stack.WhereDown:
			where = "DOWN"
		case stack.WhereRestarting:
			where = "RESTARTING (crash loop)"
		case stack.WhereDone:
			where = "done (exited 0)"
		}
		if ss.Unreached {
			where += fmt.Sprintf(" (your :%d is on localhost only: Docker cannot reach it)", ss.LocalPort)
		}
		container := "-"
		if ss.Container != nil {
			container = ss.Container.Status
		}
		built := ""
		if ss.Built {
			built = "not built yet"
			if ss.Image.Exists {
				built = ss.Image.Ref + " @ " + ss.Image.Revision
			}
			if ss.DesiredRef != "" && ss.Image.Exists && ss.Image.Ref != ss.DesiredRef {
				built += " (rihtim update: " + ss.DesiredRef + ")"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", ss.Label, where, container, built, ss.URL)
	}
	return w.Flush()
}

func confirm(question string) bool {
	fmt.Printf("%s [y/N] ", question)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))
	return answer == "y" || answer == "yes"
}

// untilStopped is a context that ends with Ctrl+C, and when rihtim is told to end or its terminal is
// closed: what it has started then is ended with it.
func untilStopped() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}
