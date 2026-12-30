package importer

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// Options say what to import and where to.
type Options struct {
	// The project folder, or one of its compose files.
	Source string `json:"source"`
	// The compose files docker compose reads, as -f gives them, relative to the project folder;
	// none: the main one (docker-compose.yml, compose.yaml...), which includes the rest.
	Files []string `json:"files"`
	// Services kept out of the stack (turned on in the app); the others start as docker compose
	// starts them (a service with profiles while one of them is on).
	Off []string `json:"off"`
	// The workspace folder: the project is copied there (all of it but .git, node_modules and the
	// like) and the original is not touched. Empty: a new folder under the workspaces folder
	// (workspaces.Home).
	Target string `json:"target"`
	// In the project's own folder instead: rihtim.yaml next to the compose file, and every edit in
	// the app goes to the project's files.
	InPlace bool `json:"inPlace"`
	// The project is opened where it is and nothing is written into its folder: Target holds only
	// rihtim.yaml, linked to it (config.LinkedDir), and every edit in the app goes to the project's
	// files. Its containers that are there already are the workspace's.
	Link bool `json:"link"`
	// The compose project name; empty: the project's.
	Name string `json:"name"`
	// Replace a rihtim.yaml already in the target.
	Overwrite bool `json:"overwrite"`
	// A bundle's: the values it was made without (bundle.Need), by name.
	Values map[string]string `json:"values,omitempty"`
	// The new workspace's first start deletes the volumes the compose project has from before and
	// installs it afresh, instead of using them. Only the CLI's --fresh asks for it: the app cannot.
	DeleteVolumes bool `json:"-"`
	// The Docker environment of the server the workspace runs on; empty: the Docker in use.
	Engine string `json:"engine,omitempty"`
	// NoPreview: the plan is made to be applied, not shown: what only the preview tells (what is
	// copied, how many files, the volumes Docker has) is not worked out. Walking a big project
	// once more, and asking Docker, would only make the creation longer.
	NoPreview bool `json:"-"`
}

// ServicePlan is one service as the workspace will have it.
type ServicePlan struct {
	Name      string   `json:"name"`
	Group     string   `json:"group"`
	File      string   `json:"file"`
	Image     string   `json:"image"`
	Build     string   `json:"build"`
	Enabled   bool     `json:"enabled"`
	Route     string   `json:"route"`
	Port      int      `json:"port"`
	LocalPort int      `json:"localPort"`
	EnvFiles  []string `json:"envFiles"`
	Profiles  []string `json:"profiles"`
	Notes     []string `json:"notes"`
}

// Plan is an import worked out and not yet written: what the user is shown before it is.
type Plan struct {
	Options    Options       `json:"options"`
	ProjectDir string        `json:"projectDir"`
	Name       string        `json:"name"`
	Target     string        `json:"target"`
	InPlace    bool          `json:"inPlace"`
	Link       bool          `json:"link"`
	Files      []string      `json:"files"`
	Gateway    string        `json:"gateway"`
	Services   []ServicePlan `json:"services"`
	// What of the project is copied into the target (its top-level files and folders, relative),
	// when not in place; how many files, how many bytes.
	Copies    []string `json:"copies"`
	CopyFiles int      `json:"copyFiles"`
	CopySize  int64    `json:"copySize"`
	// Left out of the copy: .git, node_modules...
	Skipped  []string `json:"skipped"`
	Warnings []string `json:"warnings"`
	YAML     string   `json:"yaml"`
	// A new workspace: its first start installs it afresh, deleting the volumes the compose project
	// has from before (Volumes), unless they are kept. Not so for a workspace imported again in
	// place: its data stays.
	Fresh   bool     `json:"fresh"`
	Volumes []string `json:"volumes"`
	// The gateway's port, when the one it would have is held on this computer (0: that one).
	GatewayPort int `json:"gatewayPort,omitempty"`
	// Linked: the project's services running now, as docker compose up started them.
	Running []string `json:"running,omitempty"`
	// Linked: what makes the workspace have on what the project has on. The profiles .env turns on,
	// and the running services of a profile.
	profiles []string
	enabled  []string
}

// copies tells whether the project is copied into the target.
func (p *Plan) copies() bool { return !p.InPlace && !p.Link }

// Make works out the import of opts: the project is read by docker compose itself, as it is; only
// rihtim.yaml (which files, which services are off, the checkouts to build branches of) is written.
func Make(opts Options) (*Plan, error) {
	d, err := Detect(opts.Source)
	if err != nil {
		return nil, err
	}
	if opts.Link {
		opts.InPlace, opts.DeleteVolumes = false, false
	}
	p := &Plan{Options: opts, ProjectDir: d.ProjectDir, Name: d.Name, Link: opts.Link}
	var up Up
	if p.Link {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		up = UpWith(ctx, d)
		cancel()
		p.Name = up.Name
	}
	p.Target = d.ProjectDir
	if !opts.InPlace && opts.Target != "" {
		if p.Target, err = filepath.Abs(opts.Target); err != nil {
			return nil, err
		}
	}
	if p.Link && opts.Target != "" && within(d.ProjectDir, p.Target) {
		return nil, fmt.Errorf("%s is in the project's folder: Rıhtım's own files go to a folder outside it", p.Target)
	}
	p.InPlace = opts.InPlace || (!p.Link && opts.Target != "" && samePath(p.Target, d.ProjectDir))
	// An older workspace imported again in place keeps its name, its services off and its builds.
	prev := d.Previous
	if !p.InPlace {
		prev = nil
	}
	switch {
	case opts.Name != "":
		p.Name = ProjectName(opts.Name)
	case prev != nil && prev.Project != "":
		p.Name = prev.Project
	}

	for _, f := range opts.Files {
		f = filepath.ToSlash(strings.TrimPrefix(filepath.ToSlash(f), "./"))
		if f != "" {
			p.Files = append(p.Files, f)
		}
	}
	if len(p.Files) == 0 && p.Link {
		p.Files = up.Files
	}
	if len(p.Files) == 0 {
		for _, c := range d.Candidates {
			if c.Selected {
				p.Files = append(p.Files, c.Path)
			}
		}
	}
	if len(p.Files) == 0 {
		return nil, fmt.Errorf("no compose file in %s", d.ProjectDir)
	}
	if !p.InPlace && opts.Target == "" {
		p.Target = workspaces.FreeFolder(workspaces.Home(), p.Name)
	}
	for _, w := range workspaces.List() {
		if w.Name == p.Name && !w.Missing && !samePath(w.Root, p.Target) {
			text := "The workspace %s has the same project name, %s: both would share containers and volumes. Give this one another name to run them side by side."
			if opts.DeleteVolumes {
				text = "The workspace %s has the same project name, %s: both would share containers and volumes, and this one's first start deletes the volumes. Give this one another name to run them side by side."
			}
			p.Warnings = append(p.Warnings, i18n.F(text, w.Root, p.Name))
			break
		}
	}

	// The project as docker compose reads it, from where it is.
	off := map[string]bool{}
	for _, n := range opts.Off {
		off[n] = true
	}
	at := d.ProjectDir
	if p.Link {
		at = p.Target
	}
	c, err := config.Parse([]byte(p.sidecar(off, nil)), at, vars(d.ProjectDir))
	if err != nil {
		return nil, err
	}
	if opts.Off == nil && prev != nil {
		// The older workspace's services off, those the compose files have.
		have := map[string]bool{}
		for _, s := range c.Services {
			have[s.Name] = true
		}
		for _, n := range prev.Off {
			if have[n] {
				off[n] = true
			}
		}
	}
	p.Options.Off = make([]string, 0, len(off))
	for n := range off {
		p.Options.Off = append(p.Options.Off, n)
	}
	sort.Strings(p.Options.Off)
	repos := map[string]config.BuildSettings{}
	switch {
	case p.copies():
		// In a copy, a build context in a git checkout is built from the checkout (the copy has no
		// .git): a branch of it can be built.
		for _, s := range c.Services {
			if s.Build != nil && s.Build.Repo != "" {
				repos[s.Name] = config.BuildSettings{Repo: filepath.ToSlash(c.Repos[s.Build.Repo].Dir), Context: s.Build.Context}
			}
		}
	case prev != nil:
		// The checkouts the older workspace built from, for the services the compose files build.
		for _, s := range c.Services {
			if b, ok := prev.Builds[s.Name]; ok && s.Build != nil && !s.Build.Remote {
				if _, err := os.Stat(c.Abs(b.Repo)); err == nil {
					repos[s.Name] = b
				}
			}
		}
		if len(repos) > 0 {
			if c, err = config.Parse([]byte(p.sidecar(off, repos)), at, vars(d.ProjectDir)); err != nil {
				return nil, err
			}
		}
	}
	// A new workspace whose gateway port is held on this computer (a web server, another
	// workspace's gateway) would not start its gateway: it gets a free port instead.
	if !isWorkspace(p.Target) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		held, free, err := stack.GatewayPortHeld(ctx, c)
		cancel()
		if err == nil && held != nil && free > 0 {
			was := c.Gateway.Port
			p.GatewayPort = free
			if c, err = config.Parse([]byte(p.sidecar(off, repos)), at, vars(d.ProjectDir)); err != nil {
				return nil, err
			}
			p.Warnings = append(p.Warnings, i18n.F("The gateway's %s: it gets port %d instead (gateway.port in %s). Once %d is free, delete that line to have it back.",
				i18n.Error(held.String()), free, config.FileName, was))
		}
	}
	p.YAML = p.sidecar(off, repos)
	p.Warnings = append(append(p.Warnings, c.Warnings...), c.Notes...)

	if c.Gateway.Service != "" {
		p.Gateway = i18n.F("Traefik: the project's %s service, run with its own configuration and Rıhtım's routes (http://localhost:%d)", c.Gateway.Service, c.Gateway.Port)
	} else {
		p.Gateway = i18n.F("Traefik, Rıhtım's own, on http://localhost:%d (gateway.port in rihtim.yaml)", c.Gateway.Port)
	}
	if p.Link {
		p.profiles = up.Profiles
		if slices.Contains(p.profiles, "*") {
			// Every profile, as COMPOSE_PROFILES=* means.
			p.profiles = nil
			for _, s := range c.Services {
				p.profiles = append(p.profiles, s.Profiles...)
			}
			slices.Sort(p.profiles)
			p.profiles = slices.Compact(p.profiles)
		}
		if up.Running != nil && up.Running.Project == p.Name {
			p.Running = up.Running.Services
		}
	}
	for _, s := range c.Services {
		sp := ServicePlan{Name: s.Name, Group: s.Group, Image: s.Image, Enabled: !off[s.Name] && len(s.Profiles) == 0,
			Route: s.Route, Port: s.Port, LocalPort: s.LocalPort, EnvFiles: s.EnvFiles, Profiles: s.Profiles}
		if p.Link && len(s.Profiles) > 0 && !off[s.Name] {
			byProfile := slices.ContainsFunc(s.Profiles, func(x string) bool { return slices.Contains(p.profiles, x) })
			if !byProfile && slices.Contains(p.Running, s.Name) {
				p.enabled = append(p.enabled, s.Name)
			}
			sp.Enabled = byProfile || slices.Contains(p.Running, s.Name)
		}
		if s.File != "" {
			sp.File = relTo(d.ProjectDir, s.File)
		}
		if b := s.Build; b != nil {
			switch {
			case b.Repo != "" && b.Ref != "" && b.Ref != config.WorkingTreeRef:
				sp.Build = i18n.F("repo %s at %s", relTo(d.ProjectDir, c.Repos[b.Repo].Dir), b.Ref)
			case b.Repo != "":
				sp.Build = i18n.F("repo %s, working tree (a branch can be picked)", relTo(d.ProjectDir, c.Repos[b.Repo].Dir))
			default:
				sp.Build = i18n.F("folder %s", relTo(d.ProjectDir, b.Context))
			}
		}
		if len(s.Profiles) > 0 {
			sp.Notes = append(sp.Notes, i18n.F("profiles %s: in the stack while one of them is on", strings.Join(s.Profiles, ", ")))
		}
		if s.Extends != nil {
			sp.Notes = append(sp.Notes, i18n.F("extends %s (%s)", s.Extends.Service, relTo(d.ProjectDir, s.Extends.File)))
		}
		if len(s.RouteLabels) > 0 {
			sp.Notes = append(sp.Notes, i18n.F("its Traefik router is the route %s: it can go to your machine", s.Route))
		}
		p.Services = append(p.Services, sp)
	}
	for _, t := range c.Templates {
		p.Warnings = append(p.Warnings, i18n.F("%s has no image: a base of extends, not a service of its own", t))
	}
	p.Fresh = opts.DeleteVolumes && !isWorkspace(p.Target)
	if opts.NoPreview {
		return p, nil
	}
	if p.copies() {
		if err := p.listCopy(); err != nil {
			return nil, err
		}
	}
	// What the first start uses, or deletes, as Docker has it now (nothing when Docker does not answer).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p.Volumes, _ = docker.ProjectVolumes(ctx, p.Name)
	return p, nil
}

func isWorkspace(dir string) bool {
	for _, n := range []string{"rihtim.yaml", "devenv.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	return false
}

// vars are what rihtim.yaml is expanded with in the project's folder.
func vars(dir string) map[string]string {
	dotenv, _ := config.ReadDotenv(filepath.Join(dir, ".env"))
	return config.Vars(dotenv, os.Environ())
}

// sidecar is the workspace's rihtim.yaml: the project's name and files, the services kept off, the
// checkouts of built services.
func (p *Plan) sidecar(off map[string]bool, repos map[string]config.BuildSettings) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Rıhtım workspace of the compose project in %s.\n", filepath.ToSlash(p.ProjectDir))
	b.WriteString(`#
# The services are the compose files' (compose.files below): docker compose reads them as it does
# without Rıhtım, and runs them with Rıhtım's override on top (the gateway, the switch, what you
# choose in the app). This file holds only what compose has no word for: a service's route
# (its path prefix on the gateway, by default the one of its Traefik PathPrefix router), port,
# local_port (where it listens when run from your IDE; the gateway prefers it there), switch: true
# (its container stops meanwhile), group, enabled: false (kept out of the stack until turned on).
`)
	fmt.Fprintf(&b, "project: %s\ncompose:\n", p.Name)
	if p.Link {
		b.WriteString("  # The project stays in its own folder: its files are read and edited there.\n")
		fmt.Fprintf(&b, "  dir: %s\n", yamlScalar(strings.ReplaceAll(filepath.ToSlash(p.ProjectDir), "$", "$$")))
	}
	b.WriteString("  files:\n")
	for _, f := range p.Files {
		fmt.Fprintf(&b, "    - %s\n", yamlScalar(f))
	}
	if p.GatewayPort > 0 {
		fmt.Fprintf(&b, "# The port the gateway would have was held on this computer when the workspace was made.\ngateway:\n  port: %d\n", p.GatewayPort)
	}
	var names []string
	seen := map[string]bool{}
	for n := range off {
		names, seen[n] = append(names, n), true
	}
	for n := range repos {
		if !seen[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) > 0 {
		b.WriteString("services:\n")
		for _, n := range names {
			fmt.Fprintf(&b, "  %s:\n", yamlScalar(n))
			if off[n] {
				b.WriteString("    enabled: false\n")
			}
			if r, ok := repos[n]; ok {
				fmt.Fprintf(&b, "    build:\n      repo: %s\n", yamlScalar(r.Repo))
				if r.Context != "" {
					fmt.Fprintf(&b, "      context: %s\n", yamlScalar(r.Context))
				}
				if r.Ref != "" && r.Ref != config.WorkingTreeRef {
					fmt.Fprintf(&b, "      ref: %s\n", yamlScalar(r.Ref))
				}
			}
		}
	}
	return b.String()
}

func yamlScalar(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Sprintf("%q", s)
	}
	return strings.TrimSpace(string(out))
}

func relTo(dir, path string) string {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// Progress is how far the writing of a workspace is, for the screen that follows it.
type Progress struct {
	// "list": the project's files are counted; "copy": they are copied; "write": rihtim.yaml.
	Step string `json:"step"`
	// A line for the log, when there is one.
	Text       string `json:"text,omitempty"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Bytes      int64  `json:"bytes"`
	TotalBytes int64  `json:"totalBytes"`
	// The file being copied now.
	Current string `json:"current,omitempty"`
}

// Apply writes the workspace and returns its folder.
func Apply(p *Plan) (string, error) {
	return ApplyWith(context.Background(), p, nil)
}

// copyWorkers copy a project's files side by side: on Windows each file costs far more to open and
// close (and to be scanned) than to read, so one at a time is what makes a big copy slow.
const copyWorkers = 8

// ApplyWith is Apply that tells how far it is (report may be nil) and stops when ctx is done. A
// workspace folder it made (one that was not there, or empty) is removed again when it fails or is
// stopped, so that it can be tried again at once.
func ApplyWith(ctx context.Context, p *Plan, report func(Progress)) (root string, err error) {
	if report == nil {
		report = func(Progress) {}
	}
	if !p.Options.Overwrite {
		for _, n := range []string{"rihtim.yaml", "devenv.yaml"} {
			if _, err := os.Stat(filepath.Join(p.Target, n)); err == nil {
				return "", fmt.Errorf("%s is already a workspace (%s)", p.Target, n)
			}
		}
	}
	made := false
	if !p.InPlace {
		entries, statErr := os.ReadDir(p.Target)
		if statErr == nil && len(entries) > 0 && !p.Options.Overwrite {
			return "", fmt.Errorf("%s is not empty: pick a new folder for the workspace", p.Target)
		}
		made = statErr != nil || len(entries) == 0
	}
	if err := os.MkdirAll(p.Target, 0o755); err != nil {
		return "", err
	}
	if made {
		defer func() {
			if err != nil {
				_ = os.RemoveAll(p.Target)
			}
		}()
	}
	if p.copies() {
		if err := p.copyTo(ctx, report); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("copying the project: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	report(Progress{Step: "write", Text: i18n.T("Writing rihtim.yaml")})
	path := filepath.Join(p.Target, "rihtim.yaml")
	if p.Options.Overwrite {
		// An older workspace's rihtim.yaml is kept next to the new one.
		if old, err := os.ReadFile(path); err == nil {
			_ = os.WriteFile(path+".bak", old, 0o644)
		}
	}
	if err := files.Overwrite(path, []byte(p.YAML), 0o644); err != nil {
		return "", err
	}
	if p.Fresh {
		if err := state.MarkFresh(p.Target); err != nil {
			return "", err
		}
	}
	if len(p.profiles) > 0 || len(p.enabled) > 0 {
		if _, err := state.NewStore(p.Target).Update(func(st *state.State) {
			st.Profiles = p.profiles
			for _, n := range p.enabled {
				if st.Enabled == nil {
					st.Enabled = map[string]bool{}
				}
				st.Enabled[n] = true
			}
		}); err != nil {
			return "", err
		}
	}
	return p.Target, nil
}

// copyTo copies the project into p.Target: its files are listed first (to tell how many there are),
// then copied by copyWorkers at once.
func (p *Plan) copyTo(ctx context.Context, report func(Progress)) error {
	type item struct {
		rel  string
		mode os.FileMode
		size int64
	}
	var dirs []string
	var files []item
	var total int64
	perTop := map[string]int{}
	last := time.Now()
	started := time.Now()
	unreadable, err := p.walkCopy(func(rel string, info os.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if info.IsDir() {
			dirs = append(dirs, rel)
			return nil
		}
		files = append(files, item{rel, info.Mode(), info.Size()})
		total += info.Size()
		top := strings.SplitN(rel, "/", 2)
		if len(top) == 2 {
			perTop[top[0]+"/"]++
		} else {
			perTop["(top-level files)"]++
		}
		if time.Since(last) > 150*time.Millisecond {
			last = time.Now()
			report(Progress{Step: "list", Total: len(files), TotalBytes: total, Current: rel})
		}
		return nil
	})
	if err != nil {
		return err
	}
	report(Progress{Step: "list", Total: len(files), TotalBytes: total,
		Text: i18n.F("Found %d files (%s) in %d folders to copy, in %s", len(files), sizeText(total), len(dirs), roundTime(time.Since(started)))})
	if len(unreadable) > 0 {
		report(Progress{Step: "list", Total: len(files), TotalBytes: total, Text: i18n.F("Not copied, they cannot be read: %s", strings.Join(unreadable, ", "))})
	}
	if len(files) >= 2000 {
		report(Progress{Step: "list", Total: len(files), TotalBytes: total, Text: i18n.F("Most files: %s", largest(perTop, 5))})
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(p.Target, filepath.FromSlash(d)), 0o755); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		next, done atomic.Int64
		bytes      atomic.Int64
		current    atomic.Value
		firstErr   error
		errOnce    sync.Once
		wg         sync.WaitGroup
	)
	current.Store("")
	started = time.Now()
	for w := 0; w < copyWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(files) {
					return
				}
				f := files[i]
				current.Store(f.rel)
				src := filepath.Join(p.ProjectDir, filepath.FromSlash(f.rel))
				if err := copyFile(src, filepath.Join(p.Target, filepath.FromSlash(f.rel)), f.mode); err != nil {
					errOnce.Do(func() { firstErr = fmt.Errorf("%s: %w", f.rel, err) })
					cancel()
					return
				}
				bytes.Add(f.size)
				done.Add(1)
			}
		}()
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			report(Progress{Step: "copy", Done: int(done.Load()), Total: len(files), Bytes: bytes.Load(), TotalBytes: total, Current: current.Load().(string)})
			continue
		case <-finished:
		}
		break
	}
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	report(Progress{Step: "copy", Done: len(files), Total: len(files), Bytes: total, TotalBytes: total,
		Text: i18n.F("Copied %d files (%s) in %s", len(files), sizeText(total), roundTime(time.Since(started)))})
	return nil
}

// largest names the n entries of counts with the most files.
func largest(counts map[string]int, n int) string {
	names := make([]string, 0, len(counts))
	for k := range counts {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > n {
		names = names[:n]
	}
	parts := make([]string, len(names))
	for i, k := range names {
		parts[i] = fmt.Sprintf("%s %d", k, counts[k])
	}
	return strings.Join(parts, ", ")
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func roundTime(d time.Duration) time.Duration {
	if d < time.Second {
		return d.Round(time.Millisecond)
	}
	return d.Round(100 * time.Millisecond)
}

var projectLine = regexp.MustCompile(`(?m)^project:.*$`)

// Rename sets the compose project name of a workspace's rihtim.yaml: two workspaces of one bundle
// side by side need two names.
func Rename(root, name string) error {
	path := filepath.Join(root, "rihtim.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	name = ProjectName(name)
	if !projectLine.Match(data) {
		return fmt.Errorf("%s has no project line", path)
	}
	return files.Overwrite(path, projectLine.ReplaceAll(data, []byte("project: "+name)), 0o644)
}

func samePath(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// --- files ----------------------------------------------------------------------------------------

// Left out of a project's copy: version control, dependencies, IDE and build caches, Rıhtım's own.
var copySkip = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".rihtim": true, ".dev": true, ".idea": true, ".vscode": true,
	"node_modules": true, ".gradle": true, ".venv": true, "venv": true, "__pycache__": true, ".mypy_cache": true,
}

// walkCopy calls fn for what of the project goes into the copy, parents first. Links and Windows
// reparse points are followed: a OneDrive file (Files On-Demand) is copied like any other file, a
// linked folder or a junction like a folder. What cannot be read (a link to nowhere) is returned.
func (p *Plan) walkCopy(fn func(rel string, info os.FileInfo) error) ([]string, error) {
	var unreadable []string
	seen := map[string]bool{}
	var walk func(dir, relDir string) error
	walk = func(dir, relDir string) error {
		// A folder linked into itself is walked once.
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			if seen[real] {
				return nil
			}
			seen[real] = true
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			rel := e.Name()
			if relDir != "" {
				rel = relDir + "/" + e.Name()
			}
			info, err := os.Stat(path)
			if err != nil {
				unreadable = append(unreadable, rel)
				continue
			}
			if info.IsDir() {
				if copySkip[e.Name()] || samePath(path, p.Target) {
					continue
				}
				if err := fn(rel, info); err != nil {
					return err
				}
				if err := walk(path, rel); err != nil {
					return err
				}
				continue
			}
			// A workspace of the project's own is not carried over: a new rihtim.yaml is written.
			if relDir == "" && (rel == "rihtim.yaml" || rel == "devenv.yaml") {
				continue
			}
			if files.Special(info.Mode()) {
				continue
			}
			if err := fn(rel, info); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(p.ProjectDir, "")
	return unreadable, err
}

// listCopy tells what is copied: the top-level entries, the files and their size, what is left out.
func (p *Plan) listCopy() error {
	top := map[string]bool{}
	skipped := map[string]bool{}
	_ = filepath.Walk(p.ProjectDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() && path != p.ProjectDir && copySkip[info.Name()] {
			rel, _ := filepath.Rel(p.ProjectDir, path)
			skipped[filepath.ToSlash(rel)] = true
			return filepath.SkipDir
		}
		return nil
	})
	unreadable, err := p.walkCopy(func(rel string, info os.FileInfo) error {
		top[strings.SplitN(rel, "/", 2)[0]] = true
		if !info.IsDir() {
			p.CopyFiles++
			p.CopySize += info.Size()
		}
		return nil
	})
	if len(unreadable) > 0 {
		p.Warnings = append(p.Warnings, i18n.F("Not copied, they cannot be read (a link to nowhere?): %s", strings.Join(unreadable, ", ")))
	}
	for t := range top {
		p.Copies = append(p.Copies, t)
	}
	for s := range skipped {
		p.Skipped = append(p.Skipped, s)
	}
	sort.Strings(p.Copies)
	sort.Strings(p.Skipped)
	return err
}

func copyFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
