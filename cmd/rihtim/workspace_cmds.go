package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/chtcngz/rihtim/internal/backup"
	"github.com/chtcngz/rihtim/internal/bundle"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/importer"
	"github.com/chtcngz/rihtim/internal/snapshot"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func importCmd(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	to := fs.String("to", "", "the new workspace's folder (default: <workspaces folder>/<name>)")
	inPlace := fs.Bool("in-place", false, "no copy: rihtim.yaml next to the compose file, edits go to the project's own files")
	link := fs.Bool("link", false, "no copy and nothing written into the project: it is opened where it is, rihtim.yaml in a folder of its own under the workspaces folder")
	name := fs.String("name", "", "the compose project name")
	dry := fs.Bool("dry-run", false, "show what would be written, write nothing")
	force := fs.Bool("force", false, "replace a rihtim.yaml already there")
	asJSON := fs.Bool("json", false, "print the plan as JSON, write nothing")
	fresh := fs.Bool("fresh", false, "the first start deletes the volumes the compose project has from before and installs it afresh")
	keep := fs.Bool("keep-volumes", false, "what import does anyway; kept for older scripts")
	var files, off list
	fs.Var(&files, "f", "a compose file docker compose reads, as its -f (repeatable; default: the main one)")
	fs.Var(&off, "off", "a service kept out of the stack until turned on (repeatable)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("import needs a project folder, a compose file or a bundle (rihtim help)")
	}
	source := fs.Arg(0)
	if *fresh && *keep {
		return errors.New("import: --fresh or --keep-volumes, not both")
	}
	if *fresh && *link {
		return errors.New("import: --link keeps the project's data, --fresh does not go with it")
	}

	var unpacked *bundle.Manifest
	if bundle.IsZip(source) {
		target := *to
		if target == "" {
			folder := *name
			if folder == "" {
				folder = strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
			}
			target = workspaces.FreeFolder(workspaces.Home(), importer.ProjectName(folder))
		}
		m, err := bundle.Extract(source, target, *fresh)
		if err != nil {
			return err
		}
		fmt.Printf("Unpacked into %s\n", target)
		if _, err := stack.Find(target); err == nil {
			if *name != "" {
				if err := importer.Rename(target, *name); err != nil {
					return err
				}
			}
			if _, err := stack.Open(target); err != nil {
				return err
			}
			if err := workspaces.Add(*name, target, false); err != nil {
				return err
			}
			printMissing(target, m)
			fmt.Printf("Workspace ready: rihtim -C %s up\n", target)
			return nil
		}
		// A compose project: imported where it was unpacked (a copy already).
		if err := bundle.EnvFromExample(target); err != nil {
			return err
		}
		unpacked = m
		source, *to, *inPlace = target, "", true
	}

	if *link && *inPlace {
		return errors.New("import: --link or --in-place, not both")
	}
	if *link {
		if root := linkedTo(source); root != "" && *name == "" && *to == "" && !*dry && !*asJSON {
			if err := workspaces.Add("", root, false); err != nil {
				return err
			}
			fmt.Printf("Opened already, as the workspace %s\n", root)
			return nil
		}
	}
	plan, err := importer.Make(importer.Options{Source: source, Files: files, Off: off, Target: *to, InPlace: *inPlace, Link: *link, Name: *name, Overwrite: *force, DeleteVolumes: *fresh})
	if err != nil {
		return err
	}
	if *fresh && !plan.Fresh {
		return fmt.Errorf("import: --fresh is for a new workspace, and %s is one already: rihtim reset deletes its data", plan.Target)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(plan)
	}
	printPlan(plan)
	if *dry {
		fmt.Println("\n--- rihtim.yaml ---")
		fmt.Print(plan.YAML)
		return nil
	}
	root, err := importer.Apply(plan)
	if err != nil {
		return err
	}
	if _, err := stack.Open(root); err != nil {
		return err
	}
	if err := workspaces.Add(plan.Name, root, false); err != nil {
		return err
	}
	printMissing(root, unpacked)
	fmt.Printf("\nWritten %s\nStart it: rihtim -C %s up   (or open it in the app)\n", filepath.Join(root, "rihtim.yaml"), plan.Name)
	return nil
}

// linkedTo is the workspace the project of source, its folder or a compose file in it, is open as.
func linkedTo(source string) string {
	if info, err := os.Stat(source); err == nil && !info.IsDir() {
		source = filepath.Dir(source)
	}
	return workspaces.LinkedTo(source)
}

// migrateCmd imports an older workspace again in place: rihtim.yaml names its compose files instead
// of defining the services itself.
func migrateCmd(root string, args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dry := fs.Bool("dry-run", false, "show what would be written, write nothing")
	var files list
	fs.Var(&files, "f", "a compose file docker compose reads, as its -f (repeatable; default: the main one)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	d, err := importer.Detect(root)
	if err != nil {
		return err
	}
	if d.Previous == nil {
		return fmt.Errorf("%s: rihtim.yaml does not define services itself (it names compose files already, or is a variant's): nothing to migrate", root)
	}
	if len(d.Candidates) == 0 {
		return fmt.Errorf("%s has no compose file: its rihtim.yaml stays as it is, and runs as before", root)
	}
	plan, err := importer.Make(importer.Options{Source: root, Files: files, InPlace: true, Overwrite: true})
	if err != nil {
		return err
	}
	printPlan(plan)
	if *dry {
		fmt.Println("\n--- rihtim.yaml ---")
		fmt.Print(plan.YAML)
		return nil
	}
	if _, err := importer.Apply(plan); err != nil {
		return err
	}
	fmt.Printf("\nWritten %s; the old one is rihtim.yaml.bak.\n", filepath.Join(root, "rihtim.yaml"))
	fmt.Println("What only the old rihtim.yaml said (env, volumes, routes it added) is not carried over: see rihtim.yaml.bak, and put what is still needed into the compose files.")
	fmt.Printf("Start it again: rihtim -C %s up\n", root)
	return nil
}

var boolFlag = map[string]bool{"dry-run": true, "force": true, "json": true, "in-place": true, "link": true, "keep-volumes": true, "fresh": true}

// reorder puts flags before the positional argument: rihtim import ./project --to x.
func reorder(args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && !boolFlag[strings.TrimLeft(a, "-")] && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		rest = append(rest, a)
	}
	return append(flags, rest...)
}

func printPlan(p *importer.Plan) {
	where := p.Target + " (in place: edits go to the project's own files)"
	if p.Link {
		where = fmt.Sprintf("%s\n  linked to %s: nothing is copied or written there; edits go to the project's own files", p.Target, p.ProjectDir)
	} else if !p.InPlace {
		where = fmt.Sprintf("%s\n  a copy of %s: %d files, %.1f MB; the original is not touched", p.Target, p.ProjectDir, p.CopyFiles, float64(p.CopySize)/(1<<20))
		if len(p.Skipped) > 0 {
			where += "\n  left out: " + strings.Join(p.Skipped, ", ")
		}
	}
	fmt.Printf("Project %s → workspace %s\n", p.Name, where)
	fmt.Printf("Compose files: %s\n", strings.Join(p.Files, ", "))
	fmt.Printf("Gateway: %s\n\n", p.Gateway)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SERVICE\tGROUP\tON\tFROM\tROUTE\tNOTES")
	for _, s := range p.Services {
		from := s.Image
		if s.Build != "" {
			from = "build: " + s.Build
		}
		route := ""
		if s.Route != "" {
			route = fmt.Sprintf("%s → :%d", s.Route, s.Port)
			if s.LocalPort != 0 {
				route += fmt.Sprintf(" (local :%d)", s.LocalPort)
			}
		}
		on := "on"
		if !s.Enabled {
			on = "off"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, s.Group, on, from, route, strings.Join(s.Notes, "; "))
	}
	w.Flush()
	for _, warning := range p.Warnings {
		fmt.Println("warning:", warning)
	}
	switch {
	case p.Fresh && len(p.Volumes) > 0:
		fmt.Printf("\nThe project %s has volumes in Docker from before: %s.\nThe workspace's first start deletes them, so it is installed afresh (without --fresh they are kept).\n",
			p.Name, strings.Join(p.Volumes, ", "))
	case p.Fresh:
		fmt.Println("\nThe first start installs the workspace afresh: volumes the project gets in Docker meanwhile are deleted then.")
	case len(p.Volumes) > 0:
		fmt.Printf("\nThe project %s has volumes in Docker from before: %s.\nThe workspace uses them, their data is kept (import --fresh starts without it).\n",
			p.Name, strings.Join(p.Volumes, ", "))
	}
}

func exportCmd(s *stack.Stack, args []string) error {
	if len(args) < 2 {
		return errors.New("export zip <file.zip> [--with-env] [--leave-out <id>] [--keep <id>] | export compose <folder>")
	}
	switch args[0] {
	case "zip":
		opts, err := zipOptions(args[2:])
		if err != nil {
			return err
		}
		m, report, err := bundle.ExportZip(s.Root, args[1], version, opts)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d files of %s\n", args[1], m.Files, m.Project)
		printReport(report, opts)
		fmt.Println("On another machine: rihtim import " + filepath.Base(args[1]))
		return nil
	case "compose":
		c, st, err := s.Load()
		if err != nil {
			return err
		}
		warnings, err := bundle.ExportCompose(c, st, args[1])
		for _, w := range warnings {
			fmt.Println("warning:", w)
		}
		if err != nil {
			return err
		}
		fmt.Printf("Written to %s: %s\nIt runs as it is: your .env and every password are in it.\n", args[1], bundle.RunCommand(c))
		return nil
	}
	return fmt.Errorf("export %s: zip or compose", args[0])
}

func zipOptions(args []string) (bundle.ZipOptions, error) {
	opts := bundle.ZipOptions{Choices: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--with-env":
			opts.WithEnv = true
		case (args[i] == "--leave-out" || args[i] == "--keep") && i+1 < len(args):
			opts.Choices[args[i+1]] = args[i] == "--leave-out"
			i++
		default:
			return opts, fmt.Errorf("export zip: %s: --with-env, --leave-out <id> or --keep <id>", args[i])
		}
	}
	return opts, nil
}

// whyTexts are the reasons of a bundle's report, for the command line.
var whyTexts = map[string]string{
	"env": "your own values, .env.example stands in for it", "key": "a private key or a store of keys", "login": "somebody's own logins",
	"secret": "a secret of several lines", "whole": "a secret in it cannot be taken out of the text", "name": "written under a password's name",
	"random": "looks random", "code": "written out in code", "certificate": "a certificate without its key", "opaque": "not text",
	"large": "too large to look through",
}

func printReport(r bundle.Report, opts bundle.ZipOptions) {
	if opts.WithEnv {
		fmt.Println("Everything went as it is, .env and every password included.")
		return
	}
	if len(r.Taken) > 0 {
		fmt.Println("\nTaken out (FILL_IN_… is in their place):")
		for _, t := range r.Taken {
			fmt.Printf("  %s: %s\n", t.File, strings.Join(t.Names, ", "))
		}
	}
	if len(r.LeftOut) > 0 {
		fmt.Println("\nLeft out:")
		for _, l := range r.LeftOut {
			fmt.Printf("  %s (%s)\n", l.File, whyTexts[l.Why])
		}
	}
	if len(r.Questions) > 0 {
		fmt.Println("\nNot certain, look at these (--leave-out or --keep with the word in brackets changes it):")
		for _, q := range r.Questions {
			out, said := opts.Choices[q.ID]
			if !said {
				out = q.Out
			}
			state := "KEPT"
			if out {
				state = "taken out"
			}
			what := q.File
			if len(q.Names) > 0 {
				what += ": " + strings.Join(q.Names, ", ")
			}
			fmt.Printf("  %s, %s: %s [%s]\n", what, whyTexts[q.Why], state, q.ID)
		}
	}
	fmt.Println()
}

// printMissing tells what an unpacked bundle was made without.
func printMissing(root string, m *bundle.Manifest) {
	if left := bundle.Unfilled(root); len(left) > 0 {
		fmt.Println("Taken out of the bundle, fill these in before the first start:")
		for _, n := range left {
			var files []string
			for _, p := range n.Places {
				files = append(files, p.File)
			}
			fmt.Printf("  %s in %s\n", n.Name, strings.Join(files, ", "))
		}
	}
	if m != nil && len(m.Missing) > 0 {
		fmt.Printf("Not in the bundle, put them back where they are needed: %s\n", strings.Join(m.Missing, ", "))
	}
}

func workspacesCmd(args []string) error {
	if len(args) >= 1 && args[0] == "home" {
		if len(args) >= 2 {
			dir := args[1]
			if dir == "--default" {
				dir = ""
			}
			if err := workspaces.SetHome(dir); err != nil {
				return err
			}
		}
		home := workspaces.Home()
		fmt.Printf("New workspaces go to %s\n", home)
		if workspaces.Synced(home) {
			fmt.Println("warning: it is a cloud-synced folder (OneDrive...): the sync can lock or offload files a container mounts")
		}
		return nil
	}
	if len(args) >= 2 && args[0] == "add" {
		root, err := stack.Find(args[1])
		if err != nil {
			return err
		}
		return workspaces.Add("", root, false)
	}
	if len(args) >= 2 && args[0] == "remove" {
		root := args[1]
		if r := workspaces.Resolve(root); r != "" {
			root = r
		}
		abs, _ := filepath.Abs(root)
		return workspaces.Remove(abs)
	}
	if len(args) >= 2 && args[0] == "delete" {
		return deleteWorkspaceCmd(args[1:])
	}
	list := workspaces.List()
	if len(list) == 0 {
		fmt.Printf("No workspaces yet: rihtim import <docker compose project> (made in %s)\n", workspaces.Home())
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tFOLDER\t")
	for _, e := range list {
		missing := ""
		if e.Missing {
			missing = "missing"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", e.Name, e.Root, missing)
	}
	return w.Flush()
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// filesCmd lists the files of the workspace a service reads.
func filesCmd(s *stack.Stack, name string, asJSON bool) error {
	files, err := s.Files(name)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(files)
	}
	if len(files.Mounts) == 0 {
		fmt.Printf("%s reads no file of the workspace\n", name)
	}
	for _, m := range files.Mounts {
		where := m.Kind
		if m.Target != "" {
			where = "-> " + m.Target
			if m.ReadOnly {
				where += " (ro)"
			}
		}
		if m.Missing {
			where += "  MISSING"
		}
		fmt.Printf("%s  %s\n", m.Source, where)
		if m.Kind == "dir" {
			for _, f := range m.Files {
				kind := "text"
				if !f.Text {
					kind = "binary"
				}
				fmt.Printf("    %-40s %8d  %s\n", f.Name, f.Size, kind)
			}
			if m.More > 0 {
				fmt.Printf("    ... and %d more\n", m.More)
			}
		}
	}
	for _, v := range files.Volumes {
		fmt.Printf("volume %s\n", v)
	}
	return nil
}

// printTrace shows a request followed through a route and its middlewares.
func printTrace(t stack.Trace) error {
	if t.Error != "" {
		return errors.New(t.Error)
	}
	fmt.Printf("%s → %s (route %s)\n", t.URL, t.Service, t.Route)
	for _, step := range t.Steps {
		mark := map[string]string{"changed": "→", "same": "·", "stop": "✗", "note": "!"}[step.Effect]
		line := fmt.Sprintf("  %s %-28s %s", mark, step.What, step.Path)
		if step.Note != "" {
			line += "   (" + step.Note + ")"
		}
		fmt.Println(line)
	}
	if t.Ended {
		fmt.Println("The request ends before the service.")
		return nil
	}
	fmt.Printf("The service gets %s\n  in its container: %s\n", t.Path, t.Container)
	if t.Local != "" {
		fmt.Printf("  on your machine:  %s\n", t.Local)
	}
	return nil
}

// deleteWorkspaceCmd deletes a workspace and all it left, after asking (--yes: without).
func deleteWorkspaceCmd(args []string) error {
	fs := flag.NewFlagSet("workspaces delete", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "do not ask first")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("workspaces delete needs a workspace folder or name")
	}
	root := fs.Arg(0)
	if r := workspaces.Resolve(root); r != "" {
		root = r
	}
	d, err := workspaces.PlanDelete(root)
	if err != nil {
		return err
	}
	if len(d.Variants) > 0 {
		return fmt.Errorf("delete its variants first: %s", strings.Join(d.Variants, ", "))
	}
	fmt.Printf("Deleting the workspace %s:\n", d.Name)
	if d.WholeFolder {
		fmt.Printf("  the folder %s, with all in it\n", d.Root)
	} else {
		fmt.Printf("  Rıhtım's files in %s (the project's own files are kept): %s\n", d.Root, strings.Join(d.Files, ", "))
	}
	if d.Dir != "" {
		fmt.Printf("  (the project's own folder, %s, is kept as it is)\n", d.Dir)
	}
	if d.Project != "" && d.SharedWith == "" {
		fmt.Printf("  the compose project %s: its containers, networks, volumes (their data) and built images\n", d.Project)
		fmt.Println("  its backup jobs (the backup files made are kept)")
	} else if d.SharedWith != "" {
		fmt.Printf("  (its containers and volumes are kept: %s runs the same compose project)\n", d.SharedWith)
	}
	if s, err := snapshot.For(d.Root); err == nil {
		if list, _ := s.List(); len(list) > 0 {
			fmt.Printf("  its %d snapshot(s), with the data in them\n", len(list))
		}
	}
	ctx := context.Background()
	if d.Project != "" && d.SharedWith == "" {
		var running []string
		if list, err := docker.Containers(ctx); err == nil {
			for _, c := range list {
				if c.Project == d.Project && (c.State == "running" || c.State == "restarting") {
					running = append(running, c.Name)
				}
			}
		}
		if len(running) > 0 {
			fmt.Printf("  its running services are stopped first: %s\n", strings.Join(running, ", "))
		}
	}
	if !*yes {
		fmt.Print("This cannot be undone. Delete it? [y/N] ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Kept.")
			return nil
		}
	}
	if d.Project != "" && d.SharedWith == "" {
		volumes, _ := docker.ProjectVolumes(ctx, d.Project)
		res, err := docker.PurgeProject(ctx, d.Project, nil)
		fmt.Printf("Removed %d containers, %d networks, %d volumes, %d images\n", len(res.Containers), len(res.Networks), len(res.Volumes), len(res.Images))
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: docker: %v\n", err)
		}
		gone := map[string]bool{}
		for _, v := range volumes {
			gone[v] = true
		}
		jobs, err := backup.NewManager(backup.DefaultConfigPath(), nil).ForgetVolumes(func(v string) bool {
			return gone[v] || strings.HasPrefix(v, d.Project+"_")
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: backup jobs: %v\n", err)
		} else if len(jobs) > 0 {
			fmt.Printf("Deleted the backup jobs %s\n", strings.Join(jobs, ", "))
		}
	}
	if err := workspaces.DeleteFiles(d); err != nil {
		return err
	}
	if err := snapshot.DeleteAll(d.Root); err != nil {
		fmt.Fprintf(os.Stderr, "warning: snapshots: %v\n", err)
	}
	fmt.Printf("Deleted %s\n", d.Name)
	return nil
}
