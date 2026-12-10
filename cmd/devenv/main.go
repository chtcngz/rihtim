// devenv runs the local stack from devenv.yaml: every service in Docker until you start it on your
// machine, where the gateway then sends its requests and the switch stops its container.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/chtcngz/device-management-dev-env/internal/config"
	"github.com/chtcngz/device-management-dev-env/internal/generate"
	"github.com/chtcngz/device-management-dev-env/internal/stack"
)

// Set by the release build.
var version = "dev"

const usage = `Usage: devenv [-C <workspace>] <command> [arguments]

The stack
  up [service...]          start the stack (or the services); builds images it lacks
  down                     stop the stack, keeping its data
  reset [-y]               stop the stack and delete its data (after a schema change: fresh install)
  status                   what runs where, and which commit each image was built from

Services
  start|stop|restart <service>
                           a stopped service stays stopped: the switch does not start it again
  update [service...] [--ref <ref>]
                           rebuild from the ref's latest commit (pull, for images) and restart
  build [service...] [--ref <ref>]
                           the same without restarting
  ref <service> [<ref> | --reset]
                           the ref a service is built from from now on (devenv update applies it)
  branches <service>       the branches of the service's repository
  enable|disable <service> put a service in the stack, or take it out
  logs [-n <lines>] [--no-follow] [service...]
                           the containers' logs (switch: what was stopped and started, and why)

Running a service on your machine
  env <service> [--intellij]
                           its environment there; also written to .dev/env/<service>.env
  local <service>          keep its container stopped even while yours is not up (debugging its
                           startup); prints its environment
  docker <service>         undo local: its container starts whenever yours is not up

Configuration
  check                    validate devenv.yaml and .env
  generate                 write the compose file and the gateway's config (.dev/generated)
  version

Services are named as in devenv.yaml, or by their short names. The workspace is the directory with
devenv.yaml: -C, else DEVENV_HOME, else the current directory or a parent, else the program's own.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "devenv:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	global := flag.NewFlagSet("devenv", flag.ContinueOnError)
	global.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	dir := global.String("C", "", "the workspace: the directory with devenv.yaml")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = global.Args()
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	if args[0] == "version" {
		fmt.Println("devenv", version)
		return nil
	}
	cmd, args := args[0], args[1:]

	root, err := workspace(*dir)
	if err != nil {
		return err
	}
	s, err := stack.Open(root)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	out := os.Stdout

	needs := func(n int) error {
		if len(args) < n {
			return fmt.Errorf("%s needs a service (devenv help)", cmd)
		}
		return nil
	}
	switch cmd {
	case "check":
		c, _, err := s.Load()
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d services, project %s, gateway http://localhost:%d\n", config.FileName, len(c.Services), c.Project, c.Gateway.Port)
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
			fmt.Println("Written to", generate.FilesOf(c.Root).Dir)
		}
		return err
	case "up":
		if err := dockerCheck(ctx); err != nil {
			return err
		}
		return s.Up(ctx, out, args...)
	case "down":
		return s.Down(ctx, out)
	case "reset":
		if !(len(args) > 0 && args[0] == "-y") && !confirm("Deletes the stack's database and every other volume. Continue?") {
			return errors.New("cancelled")
		}
		return s.Reset(ctx, out)
	case "status":
		return status(ctx, s)
	case "start", "stop", "restart":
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
		fmt.Printf("%s: built from %s from now on; devenv update %s builds it.\n", args[0], orDefault(ref, "devenv.yaml's ref"), args[0])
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
	default:
		return fmt.Errorf("unknown command %q (devenv help)", cmd)
	}
}

func workspace(flagDir string) (string, error) {
	if flagDir != "" {
		return stack.Find(flagDir)
	}
	if home := os.Getenv("DEVENV_HOME"); home != "" {
		return stack.Find(home)
	}
	if wd, err := os.Getwd(); err == nil {
		if root, err := stack.Find(wd); err == nil {
			return root, nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		if root, err := stack.Find(filepath.Dir(exe)); err == nil {
			return root, nil
		}
	}
	return "", fmt.Errorf("no %s found: run devenv in the dev-env checkout, or give it with -C", config.FileName)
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
		fmt.Println(stack.FormatEnv(env, ";"))
		return nil
	}
	fmt.Printf("Environment for %s on your machine (also in %s, which IntelliJ's EnvFile and VS Code load):\n\n", svc.Name, path)
	fmt.Println(stack.FormatEnv(env, "\n"))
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
				built += " (devenv update: " + ss.DesiredRef + ")"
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

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
