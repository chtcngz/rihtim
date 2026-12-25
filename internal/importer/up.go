package importer

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
)

// Up is what a plain `docker compose up` in the project's folder runs: a project opened where it is
// has to be the very same one, or its containers would not be recognised (and a second set would
// want the same ports).
type Up struct {
	Name string `json:"name"`
	// The compose files, relative to the project's folder (absolute outside it).
	Files    []string `json:"files"`
	Profiles []string `json:"profiles,omitempty"`
	Running  *Running `json:"running,omitempty"`
}

// Running is a compose project's containers started from a folder.
type Running struct {
	Project  string   `json:"project"`
	Files    []string `json:"files"`
	Services []string `json:"services"`
}

// The files docker compose reads next to the main one without being told, in its order.
var overrideNames = []string{"compose.override.yml", "compose.override.yaml", "docker-compose.override.yml", "docker-compose.override.yaml"}

// UpOf works out Up as docker compose does: COMPOSE_FILE, COMPOSE_PROJECT_NAME and COMPOSE_PROFILES of
// the environment or .env, else the main file with its override, its name: or the folder's name.
func UpOf(d *Detection) Up {
	v := vars(d.ProjectDir)
	var u Up
	main := ""
	for _, c := range d.Candidates {
		if c.Main {
			main = c.Path
		}
	}
	if list := v["COMPOSE_FILE"]; list != "" && slices.Contains(mainNames, main) {
		sep := v["COMPOSE_PATH_SEPARATOR"]
		if sep == "" {
			sep = string(os.PathListSeparator)
		}
		for _, f := range strings.Split(list, sep) {
			if f = strings.TrimSpace(f); f != "" {
				u.Files = append(u.Files, inProject(d.ProjectDir, f))
			}
		}
	} else if main != "" {
		u.Files = []string{main}
		// Only next to a main file docker compose finds by itself.
		if slices.Contains(mainNames, main) {
			for _, n := range overrideNames {
				if _, err := os.Stat(filepath.Join(d.ProjectDir, n)); err == nil {
					u.Files = append(u.Files, n)
					break
				}
			}
		}
	}
	u.Name = composeName(v["COMPOSE_PROJECT_NAME"])
	for i := len(u.Files) - 1; i >= 0 && u.Name == ""; i-- {
		path := u.Files[i]
		if !filepath.IsAbs(path) {
			path = filepath.Join(d.ProjectDir, filepath.FromSlash(path))
		}
		_, name, _ := peekCompose(path)
		if text, err := config.Interpolate(name, func(n string) (string, bool) { x, ok := v[n]; return x, ok }); err == nil {
			u.Name = composeName(text)
		}
	}
	if u.Name == "" {
		u.Name = composeName(filepath.Base(d.ProjectDir))
	}
	if u.Name == "" {
		u.Name = d.Name
	}
	for _, p := range strings.Split(v["COMPOSE_PROFILES"], ",") {
		if p = strings.TrimSpace(p); p != "" {
			u.Profiles = append(u.Profiles, p)
		}
	}
	return u
}

// UpWith is UpOf, or what runs from the folder already. Docker not answering, the project is opened
// all the same: its state shows once it does.
func UpWith(ctx context.Context, d *Detection) Up {
	u := UpOf(d)
	if r, _ := RunningIn(ctx, d.ProjectDir); r != nil {
		u = u.as(r)
	}
	return u
}

// as is u with the name and the files the containers were started with: -p and -f of the command line.
func (u Up) as(r *Running) Up {
	u.Name, u.Running = r.Project, r
	if len(r.Files) > 0 {
		u.Files = r.Files
	}
	return u
}

var notInName = regexp.MustCompile(`[^-_a-z0-9]+`)

// composeName is a project name as docker compose makes it of any text: what does not fit is left out.
func composeName(s string) string {
	return strings.TrimLeft(notInName.ReplaceAllString(strings.ToLower(s), ""), "_-")
}

// RunningIn is the compose project whose containers run and were started from the folder dir, nil when
// there is none. With several (one project run twice under two names), the one with more running.
func RunningIn(ctx context.Context, dir string) (*Running, error) {
	list, err := docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	return runningIn(list, dir), nil
}

func runningIn(list []docker.Container, dir string) *Running {
	found := map[string]*Running{}
	var best *Running
	for _, c := range list {
		from := c.Labels["com.docker.compose.project.working_dir"]
		if c.Project == "" || c.Service == "" || from == "" || !c.HoldsPorts() || !sameFolder(from, dir) {
			continue
		}
		r := found[c.Project]
		if r == nil {
			r = &Running{Project: c.Project}
			for _, f := range strings.Split(c.Labels["com.docker.compose.project.config_files"], ",") {
				if f = strings.TrimSpace(f); f == "" {
					continue
				}
				if _, err := os.Stat(f); err != nil || strings.Contains(filepath.ToSlash(f), "/.rihtim/generated/") {
					// Not there any more (or -f -); or a workspace's override, written anew.
					continue
				}
				r.Files = append(r.Files, inProject(dir, f))
			}
			found[c.Project] = r
		}
		if !slices.Contains(r.Services, c.Service) {
			r.Services = append(r.Services, c.Service)
		}
		if best == nil || len(r.Services) > len(best.Services) {
			best = r
		}
	}
	if best != nil {
		slices.Sort(best.Services)
	}
	return best
}

// inProject is a compose file's path as rihtim.yaml names it. Docker keeps the folder as it was typed:
// through a link, or by Windows' short name (RUNNER~1), it is still the project's.
func inProject(dir, file string) string {
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	if !within(dir, file) {
		real, err := filepath.EvalSymlinks(dir)
		from, err2 := filepath.EvalSymlinks(filepath.Dir(file))
		if at := filepath.Join(from, filepath.Base(file)); err == nil && err2 == nil && within(real, at) {
			return relTo(real, at)
		}
	}
	return relTo(dir, file)
}

// sameFolder: the same folder, through links too (/tmp and /private/tmp).
func sameFolder(a, b string) bool {
	real := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	a, b = real(a), real(b)
	return a == b || (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && strings.EqualFold(a, b)
}

// within tells whether path is dir or under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
