package importer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chtcngz/rihtim/internal/workspaces"
)

// Options say what to import and where to.
type Options struct {
	// The project folder, or one of its compose files.
	Source string `json:"source"`
	// The compose files to read, relative to the project folder; none: every one found.
	Files []string `json:"files"`
	// The files whose services start on; none: the main file only. The others' are imported off,
	// to be turned on one by one.
	On []string `json:"on"`
	// The workspace folder: the project is copied there (all of it but .git, node_modules and the
	// like) and the original is not touched. Empty: a new folder under the workspaces folder
	// (workspaces.Home).
	Target string `json:"target"`
	// In the project's own folder instead: rihtim.yaml next to the compose file, and every edit in
	// the app goes to the project's files.
	InPlace bool `json:"inPlace"`
	// The compose project name; empty: the project's.
	Name string `json:"name"`
	// Replace a rihtim.yaml already in the target.
	Overwrite bool `json:"overwrite"`
}

// ServicePlan is one service as it is imported.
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
}

// Make works out the import of opts.
func Make(opts Options) (*Plan, error) {
	d, err := Detect(opts.Source)
	if err != nil {
		return nil, err
	}
	p := &Plan{Options: opts, ProjectDir: d.ProjectDir, Name: d.Name}
	if opts.Name != "" {
		p.Name = ProjectName(opts.Name)
	}
	p.Target = d.ProjectDir
	if !opts.InPlace && opts.Target != "" {
		if p.Target, err = filepath.Abs(opts.Target); err != nil {
			return nil, err
		}
	}
	p.InPlace = opts.InPlace || (opts.Target != "" && samePath(p.Target, d.ProjectDir))

	files := opts.Files
	if len(files) == 0 {
		for _, c := range d.Candidates {
			files = append(files, c.Path)
		}
	}
	on := map[string]bool{}
	for _, f := range opts.On {
		on[filepath.ToSlash(f)] = true
	}
	if len(opts.On) == 0 && len(d.Candidates) > 0 {
		on[d.Candidates[0].Path] = true
	}

	l := newLoader(d.ProjectDir)
	for _, f := range files {
		// Like docker compose -f a -f b: every file's relative paths are the project folder's.
		if err := l.load(resolve(d.ProjectDir, f), d.ProjectDir, 0); err != nil {
			return nil, err
		}
	}
	l.applyExtends()
	if opts.Name == "" && l.name != "" && !strings.Contains(l.name, "$") {
		p.Name = ProjectName(l.name)
	}
	if !p.InPlace && opts.Target == "" {
		p.Target = workspaces.FreeFolder(workspaces.Home(), p.Name)
	}
	for _, w := range workspaces.List() {
		if w.Name == p.Name && !w.Missing && !samePath(w.Root, p.Target) {
			p.Warnings = append(p.Warnings, fmt.Sprintf("The workspace %s has the same project name, %s: both would share containers and volumes. Give this one another name to run them side by side.", w.Root, p.Name))
			break
		}
	}
	p.Warnings = append(p.Warnings, l.warnings...)

	cv := &converter{plan: p, l: l, copies: map[string]bool{}, repos: map[string]map[string]any{}}
	doc, err := cv.convert(on)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(d.ProjectDir, ".env")); err == nil {
		cv.copy(".env")
	}
	if !p.InPlace {
		if err := p.listCopy(); err != nil {
			return nil, err
		}
	}
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	enc.Close()
	p.YAML = header(p) + buf.String()
	return p, nil
}

func header(p *Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Rıhtım workspace, imported from %s.\n", filepath.ToSlash(p.ProjectDir))
	b.WriteString(`#
# Values are expanded like docker compose does: ${VAR}, ${VAR:-default}, $$ for a literal $, from
# the process environment, then .env. A service: image or build; port (its container's) and route
# (the gateway's path prefix) put it behind the gateway; local_port is where it listens when run on
# your machine (the gateway prefers it there), switch: true stops its container meanwhile; env_files
# and env are its environment; compose holds the rest of the compose service as it is.
`)
	return b.String()
}

// Apply writes the workspace and returns its folder.
func Apply(p *Plan) (string, error) {
	if !p.Options.Overwrite {
		for _, n := range []string{"rihtim.yaml", "devenv.yaml"} {
			if _, err := os.Stat(filepath.Join(p.Target, n)); err == nil {
				return "", fmt.Errorf("%s is already a workspace (%s)", p.Target, n)
			}
		}
	}
	if !p.InPlace && !p.Options.Overwrite {
		if entries, err := os.ReadDir(p.Target); err == nil && len(entries) > 0 {
			return "", fmt.Errorf("%s is not empty: pick a new folder for the workspace", p.Target)
		}
	}
	if err := os.MkdirAll(p.Target, 0o755); err != nil {
		return "", err
	}
	if !p.InPlace {
		err := p.walkCopy(func(rel string, info os.FileInfo) error {
			dst := filepath.Join(p.Target, filepath.FromSlash(rel))
			if info.IsDir() {
				return os.MkdirAll(dst, 0o755)
			}
			return copyFile(filepath.Join(p.ProjectDir, filepath.FromSlash(rel)), dst, info.Mode())
		})
		if err != nil {
			return "", fmt.Errorf("copying the project: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.Target, "rihtim.yaml"), []byte(p.YAML), 0o644); err != nil {
		return "", err
	}
	return p.Target, nil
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
	return os.WriteFile(path, projectLine.ReplaceAll(data, []byte("project: "+name)), 0o644)
}

// --- conversion ---------------------------------------------------------------------------------

type converter struct {
	plan   *Plan
	l      *loader
	copies map[string]bool
	repos  map[string]map[string]any
	// The :80 entry points of the project's Traefik: a router on one of them becomes a route.
	webEntryPoints map[string]bool
	published      map[string]bool
	localPorts     map[int]bool
}

func (cv *converter) warn(format string, args ...any) {
	cv.plan.Warnings = append(cv.plan.Warnings, fmt.Sprintf(format, args...))
}

func (cv *converter) convert(on map[string]bool) (omap, error) {
	l := cv.l
	cv.published = map[string]bool{}
	cv.localPorts = map[int]bool{}
	for _, name := range l.order {
		for _, hp := range publishedPorts(l.services[name]["ports"]) {
			cv.published[hp] = true
		}
	}

	doc := omap{{"project", cv.plan.Name}}
	traefikName := ""
	for _, name := range l.order {
		img, _ := l.services[name]["image"].(string)
		if name == "traefik" || strings.Contains(strings.ToLower(img), "traefik") {
			traefikName = name
			break
		}
	}
	gateway := omap{}
	if traefikName != "" {
		gateway = cv.gatewayOf(traefikName)
		cv.plan.Gateway = fmt.Sprintf("Traefik, from the project's %s service (%s): its entry points, ports, mounts and labels kept; rihtim adds the routes", traefikName, l.file[traefikName])
	} else {
		gateway = omap{{"kind", "traefik"}, {"port", plain("${GATEWAY_PORT:-80}")}, {"dashboard_port", cv.freePort(8099)}}
		cv.webEntryPoints = map[string]bool{"web": true}
		cv.plan.Gateway = "Traefik, rihtim's own, on http://localhost (GATEWAY_PORT in .env)"
	}
	doc = append(doc, kv{"gateway", gateway})

	services := omap{}
	for _, name := range l.order {
		if name == traefikName {
			continue
		}
		if l.template(name) {
			var users []string
			for _, other := range l.order {
				if ref, ok := l.extends[other]; ok && ref.service == name {
					users = append(users, other)
				}
			}
			cv.warn("%s (%s) has no image: a base of %s (extends), not a service of its own", name, l.file[name], strings.Join(users, ", "))
			continue
		}
		svc, sp := cv.service(name, l.services[name], on[l.file[name]])
		services = append(services, kv{name, svc})
		cv.plan.Services = append(cv.plan.Services, sp)
	}
	if len(cv.repos) > 0 {
		repos := omap{}
		names := make([]string, 0, len(cv.repos))
		for n := range cv.repos {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			r := cv.repos[n]
			repos = append(repos, kv{n, omap{{"dir", r["dir"]}, {"ref", r["ref"]}}})
		}
		doc = append(doc, kv{"repos", repos})
	}
	doc = append(doc, kv{"services", services})
	if len(l.volumes) > 0 {
		doc = append(doc, kv{"volumes", nullsToEmpty(l.volumes)})
	}
	if len(l.networks) > 0 {
		doc = append(doc, kv{"networks", nullsToEmpty(l.networks)})
	}
	return doc, nil
}

// service converts one compose service.
func (cv *converter) service(name string, raw map[string]any, on bool) (omap, ServicePlan) {
	base := cv.l.base[name]
	sp := ServicePlan{Name: name, File: cv.l.file[name], Group: groupOf(cv.l.file[name]), Enabled: on}
	svc := deepCopy(raw).(map[string]any)
	out := omap{{"group", sp.Group}}

	// Profiles say when it is in the stack, as with compose: while one of them is on.
	if profiles := stringsOf(svc["profiles"]); len(profiles) > 0 {
		out = append(out, kv{"profiles", profiles})
		sp.Profiles = profiles
		sp.Enabled = false
		sp.Notes = append(sp.Notes, "profiles "+strings.Join(profiles, ", ")+": in the stack while one of them is on")
	} else if !on {
		out = append(out, kv{"enabled", false})
	}
	delete(svc, "profiles")
	ref, extended := cv.l.extends[name]
	if extended {
		out = append(out, kv{"extends", omap{{"file", cv.pathFor(ref.file, false)}, {"service", ref.service}}})
		sp.Notes = append(sp.Notes, fmt.Sprintf("extends %s (%s): read from there each time", ref.service, cv.pathFor(ref.file, false)))
	}

	if b, ok := svc["build"]; ok {
		build, desc := cv.buildOf(name, base, b)
		out = append(out, kv{"build", build})
		sp.Build = desc
		if img, ok := svc["image"].(string); ok {
			sp.Notes = append(sp.Notes, "built; tagged by rihtim instead of "+img)
		}
	} else if img, ok := svc["image"].(string); ok {
		out = append(out, kv{"image", img})
		sp.Image = img
	} else if img, ok := cv.l.mergedOf(name)["image"].(string); ok && extended {
		// The base's image: rihtim takes it from there.
		sp.Image = img
	} else if b, ok := cv.l.mergedOf(name)["build"]; ok && extended {
		build, desc := cv.buildOf(name, base, b)
		out = append(out, kv{"build", build})
		sp.Build = desc
	} else {
		sp.Notes = append(sp.Notes, "has neither image nor build")
		out = append(out, kv{"image", "SET-AN-IMAGE"})
	}
	delete(svc, "build")
	delete(svc, "image")

	// The gateway: a Traefik router of the project on the :80 entry point becomes the route.
	labels := labelsOf(svc["labels"])
	if r, ok := cv.routeOf(name, svc, labels); ok {
		sp.Route, sp.Port = r.path, r.port
		out = append(out, kv{"port", r.port})
		if lp := cv.localPortFor(r.port); lp != 0 {
			out = append(out, kv{"local_port", lp})
			sp.LocalPort = lp
		}
		out = append(out, kv{"route", r.path})
		if !r.strip && r.path != "/" {
			out = append(out, kv{"strip_prefix", false})
		}
		if router := r.routerYAML(); router != nil {
			out = append(out, kv{"router", router})
		}
		for _, k := range r.drop {
			delete(labels, k)
		}
		sp.Notes = append(sp.Notes, fmt.Sprintf("Traefik router %s → route %s%s", r.router, r.path, r.describe()))
	}
	if len(labels) > 0 {
		svc["labels"] = labelsAs(svc["labels"], labels)
	} else {
		delete(svc, "labels")
	}

	if files := cv.envFiles(base, svc["env_file"]); len(files) > 0 {
		out = append(out, kv{"env_files", files})
		sp.EnvFiles = files
	}
	delete(svc, "env_file")
	if env := envOf(svc["environment"]); len(env) > 0 {
		out = append(out, kv{"env", env})
	}
	delete(svc, "environment")

	cv.rewriteVolumes(base, svc)
	// A dependency on the project's Traefik: the gateway is always there.
	if deps, ok := svc["depends_on"]; ok {
		svc["depends_on"] = withoutDependency(deps, "traefik")
		if empty(svc["depends_on"]) {
			delete(svc, "depends_on")
		}
	}
	for k := range svc {
		if strings.HasPrefix(k, "x-") {
			delete(svc, k)
		}
	}
	if len(svc) > 0 {
		out = append(out, kv{"compose", svc})
	}
	return out, sp
}

// stringsOf reads a YAML list of strings (or one string).
func stringsOf(v any) []string {
	var out []string
	switch t := v.(type) {
	case string:
		if t != "" {
			out = append(out, t)
		}
	case []any:
		for _, x := range t {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" && x != nil {
				out = append(out, s)
			}
		}
	}
	return out
}

// freePort is the first port from p up the project does not publish.
func (cv *converter) freePort(p int) int {
	for cv.published[strconv.Itoa(p)] {
		p++
	}
	return p
}

func groupOf(file string) string {
	stem := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	switch strings.ToLower(stem) {
	case "compose", "docker-compose":
		return "core"
	}
	return stem
}

// localPortFor proposes the port a service listens on when run on the developer's machine: its
// container port, unless the stack publishes it (the gateway would take the container for it) or
// another service has it already.
func (cv *converter) localPortFor(port int) int {
	if port < 1024 || cv.published[strconv.Itoa(port)] || cv.localPorts[port] {
		return 0
	}
	cv.localPorts[port] = true
	return port
}

// --- build ----------------------------------------------------------------------------------------

func (cv *converter) buildOf(name, base string, b any) (omap, string) {
	var context, dockerfile, target string
	args := map[string]string{}
	switch t := b.(type) {
	case string:
		context = t
	case map[string]any:
		context, _ = t["context"].(string)
		dockerfile, _ = t["dockerfile"].(string)
		target, _ = t["target"].(string)
		if _, inline := t["dockerfile_inline"]; inline {
			cv.warn("%s: build.dockerfile_inline is not carried over; give it a Dockerfile", name)
		}
		switch a := t["args"].(type) {
		case map[string]any:
			for k, v := range a {
				args[k] = scalar(v)
			}
		case []any:
			for _, x := range a {
				k, v, _ := strings.Cut(fmt.Sprint(x), "=")
				args[k] = v
			}
		}
	}
	if context == "" {
		context = "."
	}
	var out omap
	desc := ""
	if strings.Contains(context, "://") {
		// A git URL: compose builds it itself.
		cv.warn("%s: builds from %s; give it a local checkout (repos) to build it with rihtim", name, context)
		out = omap{{"context", context}}
		desc = context
	} else {
		abs := resolve(base, context)
		if root := gitRoot(abs); root != "" {
			repo := cv.repoFor(root)
			out = omap{{"repo", repo}}
			if rel, _ := filepath.Rel(root, abs); rel != "." {
				out = append(out, kv{"context", filepath.ToSlash(rel)})
			}
			desc = "repo " + repo + ", working tree (a branch can be picked)"
		} else {
			out = omap{{"context", cv.pathFor(abs, false)}}
			desc = "folder " + cv.pathFor(abs, false)
		}
	}
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	out = append(out, kv{"dockerfile", dockerfile})
	if target != "" {
		out = append(out, kv{"target", target})
	}
	if len(args) > 0 {
		out = append(out, kv{"args", args})
	}
	return out, desc
}

func (cv *converter) repoFor(root string) string {
	name := ProjectName(filepath.Base(root))
	if samePath(root, cv.plan.ProjectDir) {
		name = cv.plan.Name
	}
	for n, r := range cv.repos {
		if r["abs"] == root {
			return n
		}
	}
	// A repository is built from where it is, the copy has no .git: the build reads it, never writes.
	dir := cv.pathFor(root, false)
	if !cv.plan.InPlace {
		dir = filepath.ToSlash(root)
	}
	cv.repos[name] = map[string]any{"dir": dir, "ref": ".", "abs": root}
	return name
}

func gitRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// --- paths ----------------------------------------------------------------------------------------

// pathFor is how the workspace names an absolute path: relative inside the project (the workspace
// is the project, or its copy), absolute otherwise.
func (cv *converter) pathFor(abs string, copy bool) string {
	rel, err := filepath.Rel(cv.plan.ProjectDir, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(abs)
	}
	// In the workspace: the project's folder, or its copy.
	rel = filepath.ToSlash(rel)
	if rel == "." {
		return "."
	}
	return "./" + rel
}

func (cv *converter) copy(rel string) {
	// A folder already copied holds it.
	for have := range cv.copies {
		if rel == have || strings.HasPrefix(rel, have+"/") {
			return
		}
	}
	for have := range cv.copies {
		if strings.HasPrefix(have, rel+"/") {
			delete(cv.copies, have)
		}
	}
	cv.copies[rel] = true
}

func (cv *converter) envFiles(base string, v any) []string {
	var out []string
	add := func(p string, required bool) {
		abs := resolve(base, p)
		if _, err := os.Stat(abs); err != nil {
			if required {
				cv.warn("env file %s is missing; left out", p)
			}
			return
		}
		out = append(out, cv.pathFor(abs, true))
	}
	switch t := v.(type) {
	case string:
		add(t, true)
	case []any:
		for _, x := range t {
			switch e := x.(type) {
			case string:
				add(e, true)
			case map[string]any:
				p, _ := e["path"].(string)
				req, set := e["required"].(bool)
				add(p, !set || req)
			}
		}
	}
	return out
}

// rewriteVolumes points the binds' relative sources at the workspace.
func (cv *converter) rewriteVolumes(base string, svc map[string]any) {
	list, ok := svc["volumes"].([]any)
	if !ok {
		return
	}
	for i, v := range list {
		switch t := v.(type) {
		case string:
			src, dst, mode := splitVolume(t)
			if src == "" || !isPath(src) || strings.Contains(src, "$") {
				continue
			}
			if filepath.IsAbs(src) || strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") {
				continue
			}
			s := cv.pathFor(resolve(base, src), true) + ":" + dst
			if mode != "" {
				s += ":" + mode
			}
			list[i] = s
		case map[string]any:
			if t["type"] != "bind" {
				continue
			}
			if src, ok := t["source"].(string); ok && !filepath.IsAbs(src) && !strings.HasPrefix(src, "/") && !strings.Contains(src, "$") {
				t["source"] = cv.pathFor(resolve(base, src), true)
			}
		}
	}
}

func splitVolume(v string) (src, dst, mode string) {
	prefix := ""
	if len(v) > 2 && v[1] == ':' && (v[2] == '\\' || v[2] == '/') {
		prefix, v = v[:2], v[2:]
	}
	parts := strings.Split(v, ":")
	switch len(parts) {
	case 1:
		return "", prefix + parts[0], ""
	case 2:
		return prefix + parts[0], parts[1], ""
	default:
		return prefix + parts[0], parts[1], strings.Join(parts[2:], ":")
	}
}

func isPath(src string) bool {
	return strings.HasPrefix(src, ".") || strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") ||
		(len(src) > 1 && src[1] == ':') || strings.ContainsAny(src, `/\`)
}

func samePath(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// --- environment ---------------------------------------------------------------------------------

func envOf(v any) omap {
	var out omap
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if t[k] == nil {
				// Passed from the shell: here from .env or the process environment.
				out = append(out, kv{k, plain("${" + k + ":-}")})
				continue
			}
			out = append(out, kv{k, scalar(t[k])})
		}
	case []any:
		for _, x := range t {
			k, val, has := strings.Cut(fmt.Sprint(x), "=")
			if !has {
				out = append(out, kv{k, plain("${" + k + ":-}")})
				continue
			}
			out = append(out, kv{k, val})
		}
	}
	return out
}

func scalar(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

// --- labels and Traefik -----------------------------------------------------------------------------

func labelsOf(v any) map[string]string {
	out := map[string]string{}
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			out[k] = scalar(x)
		}
	case []any:
		for _, x := range t {
			k, val, _ := strings.Cut(fmt.Sprint(x), "=")
			out[k] = val
		}
	}
	return out
}

// labelsAs writes labels back in the form the project wrote them.
func labelsAs(original any, labels map[string]string) any {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if _, isList := original.([]any); isList {
		out := make([]any, 0, len(keys))
		for _, k := range keys {
			out = append(out, k+"="+labels[k])
		}
		return out
	}
	out := map[string]any{}
	for _, k := range keys {
		out[k] = labels[k]
	}
	return out
}

type routeOf struct {
	router, path string
	port         int
	strip        bool
	drop         []string
	// The router's own entry points (none: the gateway's :80 one), TLS and middlewares.
	entryPoints, middlewares []string
	tls                      bool
	tlsOptions               omap
}

// routerYAML is the route's router for rihtim.yaml; nil if it is the plain default one.
func (r routeOf) routerYAML() omap {
	var out omap
	if len(r.entryPoints) > 0 {
		out = append(out, kv{"entrypoints", r.entryPoints})
	}
	if len(r.tlsOptions) > 0 {
		out = append(out, kv{"tls", r.tlsOptions})
	} else if r.tls {
		out = append(out, kv{"tls", true})
	}
	if len(r.middlewares) > 0 {
		out = append(out, kv{"middlewares", r.middlewares})
	}
	return out
}

// describe says what of the project's router the route keeps.
func (r routeOf) describe() string {
	var parts []string
	if len(r.entryPoints) > 0 {
		parts = append(parts, strings.Join(r.entryPoints, ", "))
	}
	if r.tls || len(r.tlsOptions) > 0 {
		parts = append(parts, "TLS")
	}
	parts = append(parts, r.middlewares...)
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

var pathPrefixRule = regexp.MustCompile("^\\s*PathPrefix\\(\\s*`(/[^`]*)`\\s*\\)\\s*$")

// routeOf turns a service's one HTTP router of the project with a plain PathPrefix rule into a route
// of the gateway: one rihtim can send to the developer's machine. Its entry points, TLS and the
// middlewares of the file provider (simple-chain@file) are kept on the route's router; a stripprefix
// of the same prefix is the route's own. A Host rule, TLS domains, or a middleware defined in the
// service's own labels (Traefik forgets it while the container is stopped) keep it a label.
func (cv *converter) routeOf(name string, svc map[string]any, labels map[string]string) (routeOf, bool) {
	routers := map[string]bool{}
	for k := range labels {
		if rest, ok := strings.CutPrefix(k, "traefik.http.routers."); ok {
			routers[strings.SplitN(rest, ".", 2)[0]] = true
		}
	}
	if len(routers) != 1 {
		if len(routers) > 1 {
			cv.warn("%s: %d Traefik HTTP routers; kept as labels", name, len(routers))
		}
		return routeOf{}, false
	}
	var router string
	for r := range routers {
		router = r
	}
	prefix := "traefik.http.routers." + router + "."
	m := pathPrefixRule.FindStringSubmatch(labels[prefix+"rule"])
	if m == nil {
		return routeOf{}, false
	}
	r := routeOf{router: router, path: strings.TrimSuffix(m[1], "/")}
	if r.path == "" {
		r.path = "/"
	}
	// On entry points other than the :80 one (websecure): kept on the route's router.
	if eps := labels[prefix+"entrypoints"]; eps != "" {
		var list []string
		web := true
		for _, ep := range strings.Split(eps, ",") {
			ep = strings.TrimSpace(ep)
			list = append(list, ep)
			web = web && cv.webEntryPoints[ep]
		}
		if !web {
			r.entryPoints = list
		}
	}
	for k, v := range labels {
		rest, ok := strings.CutPrefix(k, prefix+"tls")
		if !ok {
			continue
		}
		switch strings.ToLower(rest) {
		case "":
			r.tls = v == "true"
		case ".certresolver":
			r.tlsOptions = append(r.tlsOptions, kv{"certresolver", v})
		case ".options":
			r.tlsOptions = append(r.tlsOptions, kv{"options", v})
		default:
			cv.warn("%s: Traefik router %s has %s; kept as labels", name, router, k)
			return routeOf{}, false
		}
	}
	sort.Slice(r.tlsOptions, func(i, j int) bool { return r.tlsOptions[i].k < r.tlsOptions[j].k })
	for k := range labels {
		if strings.HasPrefix(k, prefix) {
			r.drop = append(r.drop, k)
		}
	}
	if mws := labels[prefix+"middlewares"]; mws != "" {
		for _, mw := range strings.Split(mws, ",") {
			mw = strings.TrimSpace(mw)
			if mw == "" {
				continue
			}
			local := strings.TrimSuffix(mw, "@docker")
			key := "traefik.http.middlewares." + local + ".stripprefix.prefixes"
			if p, ok := labels[key]; ok && strings.TrimSuffix(p, "/") == strings.TrimSuffix(m[1], "/") {
				r.strip = true
				r.drop = append(r.drop, key)
				continue
			}
			if strings.Contains(mw, "@") && !strings.HasSuffix(mw, "@docker") {
				// The file provider's (the project's middleware.yml) or Traefik's own.
				r.middlewares = append(r.middlewares, mw)
				continue
			}
			for k := range labels {
				if strings.HasPrefix(k, "traefik.http.middlewares."+local+".") {
					cv.warn("%s: Traefik router %s uses %s, defined in its own labels; kept as labels (move it to the dynamic configuration file to route it to your machine)", name, router, local)
					return routeOf{}, false
				}
			}
			// Another container's: the docker provider's.
			r.middlewares = append(r.middlewares, local+"@docker")
		}
	}
	// The service's port: its Traefik service's, else the one it exposes.
	for k, v := range labels {
		if strings.HasPrefix(k, "traefik.http.services.") {
			if strings.HasSuffix(k, ".loadbalancer.server.port") {
				r.port, _ = strconv.Atoi(v)
			}
			r.drop = append(r.drop, k)
		}
	}
	if r.port == 0 {
		r.port = singlePort(svc)
	}
	if r.port == 0 {
		cv.warn("%s: Traefik router %s has no port (loadbalancer.server.port); kept as labels", name, router)
		return routeOf{}, false
	}
	// traefik.enable alone means nothing once the router is gone.
	others := 0
	for k := range labels {
		if strings.HasPrefix(k, "traefik.") && k != "traefik.enable" && !contains(r.drop, k) {
			others++
		}
	}
	if others == 0 {
		if _, ok := labels["traefik.enable"]; ok {
			r.drop = append(r.drop, "traefik.enable")
		}
	}
	return r, true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// singlePort is the one port a service exposes or publishes (its container side), 0 if not one.
func singlePort(svc map[string]any) int {
	var ports []string
	for _, key := range []string{"expose", "ports"} {
		if list, ok := svc[key].([]any); ok {
			for _, p := range list {
				switch t := p.(type) {
				case map[string]any:
					ports = append(ports, scalar(t["target"]))
				default:
					s := strings.SplitN(scalar(t), "/", 2)[0]
					parts := strings.Split(s, ":")
					ports = append(ports, parts[len(parts)-1])
				}
			}
		}
	}
	if len(ports) != 1 {
		return 0
	}
	n, _ := strconv.Atoi(ports[0])
	return n
}

// publishedPorts are the host ports a service publishes.
func publishedPorts(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, p := range list {
		switch t := p.(type) {
		case map[string]any:
			if pub := scalar(t["published"]); pub != "" {
				out = append(out, pub)
			}
		default:
			s := strings.SplitN(scalar(t), "/", 2)[0]
			parts := strings.Split(s, ":")
			if len(parts) >= 2 {
				out = append(out, parts[len(parts)-2])
			}
		}
	}
	return out
}

func withoutDependency(v any, name string) any {
	switch t := v.(type) {
	case []any:
		var out []any
		for _, x := range t {
			if x != name {
				out = append(out, x)
			}
		}
		return out
	case map[string]any:
		delete(t, name)
		return t
	}
	return v
}

func empty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

func nullsToEmpty(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		if v == nil {
			v = map[string]any{}
		}
		out[k] = v
	}
	return out
}

// --- files ----------------------------------------------------------------------------------------

// Left out of a project's copy: version control, dependencies, IDE and build caches, Rıhtım's own.
var copySkip = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".rihtim": true, ".dev": true, ".idea": true, ".vscode": true,
	"node_modules": true, ".gradle": true, ".venv": true, "venv": true, "__pycache__": true, ".mypy_cache": true,
}

// walkCopy calls fn for what of the project goes into the copy, parents first.
func (p *Plan) walkCopy(fn func(rel string, info os.FileInfo) error) error {
	return filepath.Walk(p.ProjectDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == p.ProjectDir {
			return nil
		}
		rel, _ := filepath.Rel(p.ProjectDir, path)
		rel = filepath.ToSlash(rel)
		if info.IsDir() && (copySkip[info.Name()] || samePath(path, p.Target)) {
			return filepath.SkipDir
		}
		// A workspace of the project's own is not carried over: a new rihtim.yaml is written.
		if !strings.Contains(rel, "/") && (rel == "rihtim.yaml" || rel == "devenv.yaml") {
			return nil
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		return fn(rel, info)
	})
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
	err := p.walkCopy(func(rel string, info os.FileInfo) error {
		top[strings.SplitN(rel, "/", 2)[0]] = true
		if !info.IsDir() {
			p.CopyFiles++
			p.CopySize += info.Size()
		}
		return nil
	})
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

func copyPath(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return copyFile(src, dst, info.Mode())
	}
	return filepath.Walk(src, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if fi.IsDir() {
			if fi.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		return copyFile(path, target, fi.Mode())
	})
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

// --- ordered YAML ---------------------------------------------------------------------------------

type kv struct {
	k string
	v any
}

// omap is a mapping written in its order.
type omap []kv

func (m omap) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range m {
		var v yaml.Node
		if node, ok := e.v.(*yaml.Node); ok {
			v = *node
		} else if err := v.Encode(e.v); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: e.k}, &v)
	}
	return n, nil
}

// plain is a scalar written without quotes: ${PORT:-80} is a number once expanded.
func plain(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: s, Tag: "!!str"}
}
