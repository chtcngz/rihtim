package stack

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/run"
)

// KeycloakImportDir is where Keycloak's --import-realm reads realm files from.
const KeycloakImportDir = "/opt/keycloak/data/import"

// Drift is what changed under a running container since it started, which it does not see yet.
type Drift struct {
	// Files mounted into it (host paths) changed since it started: a restart reads them again.
	Files []string `json:"files,omitempty"`
	// Its compose configuration (image, variables, ports, mounts...) is not what it was created
	// with: only a new container has it (Recreate).
	Config bool `json:"config,omitempty"`
}

// Facts are what the compose configuration tells of the services, read now and then (Facts):
// what drifted, and which services import Keycloak realms.
type Facts struct {
	Drift map[string]Drift `json:"drift"`
	// Services whose realm import folder is mounted (Keycloak): ReplaceRealm can run on them.
	Realm map[string]bool `json:"realm"`
}

type composeService struct {
	Image       string            `json:"image"`
	Environment map[string]string `json:"environment"`
	Command     []string          `json:"command"`
	Volumes     []struct {
		Type     string `json:"type"`
		Source   string `json:"source"`
		Target   string `json:"target"`
		ReadOnly bool   `json:"read_only"`
	} `json:"volumes"`
}

// readComposeArgs: composeArgs without writing the generated files again; nil while they were
// never written (the stack never started).
func readComposeArgs(c *config.Config, args ...string) []string {
	files := generate.FilesOf(c.HomeDir())
	if c.IsCompose() {
		if _, err := os.Stat(files.Override); err != nil {
			return nil
		}
		return append(c.ComposeArgs(files.Override), args...)
	}
	if _, err := os.Stat(files.Compose); err != nil {
		return nil
	}
	return append([]string{"compose", "-p", c.Project, "--project-directory", c.Root,
		"--env-file", files.EnvFile, "-f", files.Compose}, args...)
}

func (s *Stack) composeOutput(ctx context.Context, c *config.Config, args ...string) (string, bool) {
	full := readComposeArgs(c, args...)
	if full == nil {
		return "", false
	}
	cmd := run.Command(ctx, "docker", full...)
	cmd.Dir = s.Root
	cmd.Env = composeEnv(ctx, c)
	if !slices.Contains(args, "--hash") { // the hash is of what compose runs
		cmd.Env = config.ReadingEnv(cmd.Env)
	}
	b, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return string(b), true
}

// Facts reads the compose configuration and the running containers: what each service's
// container does not see yet, and where realms are imported. Services it cannot tell are left
// out: this is a hint, never an error.
func (s *Stack) Facts(ctx context.Context) Facts {
	f := Facts{Drift: map[string]Drift{}, Realm: map[string]bool{}}
	c, _, err := s.Load()
	if err != nil {
		return f
	}
	out, ok := s.composeOutput(ctx, c, "config", "--format", "json")
	if !ok {
		return f
	}
	var project struct {
		Services map[string]composeService `json:"services"`
	}
	if json.Unmarshal([]byte(out), &project) != nil {
		return f
	}
	for name, svc := range project.Services {
		if realmDir(svc) {
			f.Realm[name] = true
		}
	}

	containers, err := containers(ctx, c.Project)
	if err != nil {
		return f
	}
	running := map[string]string{} // container id -> service
	var ids []string
	for name, ct := range containers {
		if ct.State == "running" || ct.State == "restarting" {
			running[ct.ID] = name
			ids = append(ids, ct.ID)
		}
	}
	if len(ids) == 0 {
		return f
	}
	insp, err := run.Output(ctx, "", "docker", append([]string{"inspect", "--format",
		`{{.Id}}	{{.State.StartedAt}}	{{index .Config.Labels "com.docker.compose.config-hash"}}`}, ids...)...)
	if err != nil {
		return f
	}
	hashes := s.configHashes(ctx, c)
	labels := map[string]string{} // service -> its container's config-hash label
	for _, line := range strings.Split(strings.TrimSpace(insp), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		name := ""
		for id, n := range running {
			if strings.HasPrefix(parts[0], id) {
				name = n
			}
		}
		svc, known := project.Services[name]
		if name == "" || !known {
			continue
		}
		started, err := time.Parse(time.RFC3339Nano, parts[1])
		if err != nil {
			continue
		}
		if parts[2] != "" {
			labels[name] = parts[2]
		}
		if files := changedMounts(svc, started); len(files) > 0 {
			f.Drift[name] = Drift{Files: files}
		}
	}
	for name := range configDrift(c, hashes, labels) {
		d := f.Drift[name]
		d.Config = true
		f.Drift[name] = d
	}
	return f
}

// realmDir: the service mounts a folder or file into Keycloak's realm import folder.
func realmDir(svc composeService) bool {
	for _, v := range svc.Volumes {
		t := path.Clean(v.Target)
		if t == KeycloakImportDir || strings.HasPrefix(t, KeycloakImportDir+"/") {
			return true
		}
	}
	return false
}

// A folder with more files than this is not configuration (a source tree, a database's data):
// not watched.
const maxMountFiles = 200

// changedMounts are the files bind-mounted into the service that changed after started: each
// file mounted by itself, and the files of a folder mounted read-only or into Keycloak's import
// folder (a folder the container writes to changes by itself: not counted).
func changedMounts(svc composeService, started time.Time) []string {
	var out []string
	for _, v := range svc.Volumes {
		if v.Type != "bind" || v.Source == "" {
			continue
		}
		fi, err := os.Stat(v.Source)
		if err != nil {
			continue
		}
		if fi.Mode().IsRegular() {
			if fi.ModTime().After(started) {
				out = append(out, v.Source)
			}
			continue
		}
		t := path.Clean(v.Target)
		if !fi.IsDir() || !(v.ReadOnly || t == KeycloakImportDir || strings.HasPrefix(t, KeycloakImportDir+"/")) {
			continue
		}
		var newer []string
		n := 0
		err = filepath.WalkDir(v.Source, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() {
				if e.Name() == ".git" || e.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if n++; n > maxMountFiles {
				return fs.SkipAll
			}
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().After(started) {
				newer = append(newer, p)
			}
			return nil
		})
		if err == nil && n <= maxMountFiles {
			out = append(out, newer...)
		}
	}
	sort.Strings(out)
	return out
}

// ReplaceRealm imports the realm files of a Keycloak service's import folder afresh, each realm
// that exists replaced as a whole (deleted and created again from its file: what is not in the
// file is gone, its users too), and starts it in a new container. Keycloak's --import-realm skips a
// realm that exists, so a changed realm file is otherwise never read again while the realm is in
// its database. With no database of its own outside the container (dev-file), a new container
// imports it anyway: it is only recreated.
func (s *Stack) ReplaceRealm(ctx context.Context, out io.Writer, name string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if IsLocal(svc, st) {
		return fmt.Errorf("%s runs on your machine: import its realm there", svc.Name)
	}
	if _, err := s.composeArgs(c, st, io.Discard); err != nil {
		return err
	}
	conf, ok := s.composeOutput(ctx, c, "config", "--format", "json", svc.Name)
	if !ok {
		return fmt.Errorf("could not read %s's compose configuration", svc.Name)
	}
	var project struct {
		Services map[string]composeService `json:"services"`
	}
	if err := json.Unmarshal([]byte(conf), &project); err != nil {
		return err
	}
	cs, ok := project.Services[svc.Name]
	if !ok || !realmDir(cs) {
		return fmt.Errorf("%s mounts nothing into %s: there is no realm file to import", svc.Name, KeycloakImportDir)
	}
	if inContainerDB(cs) {
		fmt.Fprintf(out, "%s keeps its database in its container (KC_DB %q): a new container imports the realms afresh.\n",
			svc.Name, cs.Environment["KC_DB"])
		return s.up(ctx, out, true, svc.Name)
	}

	// Keycloak must not run while realms are imported with --override.
	fmt.Fprintf(out, "Stopping %s for the import.\n", svc.Name)
	if err := s.compose(ctx, c, st, out, "stop", svc.Name); err != nil {
		return err
	}
	fmt.Fprintf(out, "Importing the realms of %s, replacing those that exist.\n", KeycloakImportDir)
	if err := s.compose(ctx, c, st, out, "run", "--rm", "--entrypoint", "/opt/keycloak/bin/kc.sh",
		svc.Name, "import", "--dir", KeycloakImportDir, "--override", "true"); err != nil {
		fmt.Fprintf(out, "The import failed; starting %s again as it was.\n", svc.Name)
		if uerr := s.up(ctx, out, false, svc.Name); uerr != nil {
			fmt.Fprintf(out, "warning: %v\n", uerr)
		}
		return err
	}
	fmt.Fprintf(out, "Starting %s in a new container.\n", svc.Name)
	return s.up(ctx, out, true, svc.Name)
}

// inContainerDB: Keycloak's database is H2 in its container's own data folder, with no volume or
// folder mounted there: a run of its own would import into another container's.
func inContainerDB(svc composeService) bool {
	db := strings.TrimSpace(svc.Environment["KC_DB"])
	for i, a := range svc.Command {
		if v, ok := strings.CutPrefix(a, "--db="); ok {
			db = v
		} else if a == "--db" && i+1 < len(svc.Command) {
			db = svc.Command[i+1]
		}
	}
	switch db {
	case "", "dev-file", "dev-mem":
	default:
		return false
	}
	for _, v := range svc.Volumes {
		t := path.Clean(v.Target)
		if t == "/opt/keycloak/data" || strings.HasPrefix(t, "/opt/keycloak/data/h2") {
			return false
		}
	}
	return true
}
