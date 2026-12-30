package stack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/plugins"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/server"
	"github.com/chtcngz/rihtim/internal/state"
)

// A workspace on a server: its files stay here, and docker compose runs here on the server's Docker.
// Before a start the project is changed for the server and what its containers mount is copied there
// (internal/server); while the workspace is open, FollowServer copies what changes and lets the ports
// published there answer on this computer's localhost.

// onServer is the Docker client in use when it is a server's, reached over SSH; else nil.
func onServer() *docker.Client {
	if cl := docker.DefaultManager().ActiveClient(); cl != nil && cl.OverSSH() {
		return cl
	}
	return nil
}

// UseItsEngine connects this process to the server the workspace was made for; for the command line,
// which has no window that chooses.
func (s *Stack) UseItsEngine() error {
	st, err := s.Store.Load()
	if err != nil || st.Engine == "" {
		return nil //nolint:nilerr // a state that cannot be read is told by what needs it
	}
	if docker.DefaultManager().Use(st.Engine) != nil {
		return onItsEngine(st)
	}
	return nil
}

// copied is what FollowServer needs to know of the last start.
type copied struct {
	Engine string        `json:"engine"` // the Docker environment's id
	Base   string        `json:"base"`
	Items  []server.Item `json:"items"`
}

func serverDir(c *config.Config) string { return filepath.Join(c.HomeDir(), state.Dir, "server") }

// One copying at a time for each workspace and server, and one home folder asked for each server.
var (
	placesMu    sync.Mutex
	places      = map[string]*server.Place{}
	serverHomes = map[string]string{}
	// The ports FollowServer brought here, by server and then project.
	brought = map[string]map[int]string{}
)

func placeOf(c *config.Config, engine, base string) *server.Place {
	note := filepath.Join(serverDir(c), engine+".json")
	placesMu.Lock()
	defer placesMu.Unlock()
	p := places[note]
	if p == nil {
		p = &server.Place{Base: base, Note: note, Skip: []string{serverDir(c)}}
		places[note] = p
	}
	return p
}

func serverHome(ctx context.Context, cl *docker.Client) (string, error) {
	id := cl.Context().ID
	placesMu.Lock()
	home := serverHomes[id]
	placesMu.Unlock()
	if home != "" {
		return home, nil
	}
	conn, err := cl.SSH(ctx)
	if err != nil {
		return "", err
	}
	if home, err = server.Home(ctx, conn); err != nil {
		return "", err
	}
	placesMu.Lock()
	serverHomes[id] = home
	placesMu.Unlock()
	return home, nil
}

// modelCommand reads the project with this computer's paths: they tell what has to be copied.
func modelCommand(ctx context.Context, c *config.Config, base []string) *exec.Cmd {
	cmd := run.Command(ctx, "docker", append(base, "config", "--format", "json")...)
	cmd.Dir = c.Root
	cmd.Env = config.ReadingEnv(composeEnv(ctx, c))
	return cmd
}

// forServer changes the project that base (docker compose and its files) reads for the server, and
// returns the compose arguments that read the changed one.
func forServer(ctx context.Context, cl *docker.Client, c *config.Config, base []string) ([]string, error) {
	home, err := serverHome(ctx, cl)
	if err != nil {
		return nil, err
	}
	data, err := modelCommand(ctx, c, base).Output()
	if err != nil {
		return nil, run.Error("docker compose", []string{"config"}, err, stderrOf(err))
	}
	var model map[string]any
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&model); err != nil {
		return nil, err
	}
	about := copied{Engine: cl.Context().ID, Base: path.Join(home, server.FolderName, c.Project)}
	w := server.Workspace{Root: c.Root, Base: about.Base, Socket: cl.Context().RemoteSocket,
		Back: []string{filepath.Join(c.HomeDir(), state.Dir, state.SeenDir)}}
	if about.Items, err = w.Fit(model); err != nil {
		return nil, err
	}
	comeHome(c, model)
	dir := serverDir(c)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "compose.json")
	for name, v := range map[string]any{file: model, filepath.Join(dir, "copied.json"): about} {
		out, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return nil, err
		}
		// It has the passwords of the environment in it.
		if old, err := os.ReadFile(name); err == nil && string(old) == string(out) {
			continue
		}
		if err := files.Replace(name, out, 0o600); err != nil {
			return nil, err
		}
	}
	return []string{"compose", "-p", c.Project, "--project-directory", c.Root, "-f", file}, nil
}

func lastCopied(c *config.Config) (copied, bool) {
	var about copied
	data, err := os.ReadFile(filepath.Join(serverDir(c), "copied.json"))
	return about, err == nil && json.Unmarshal(data, &about) == nil && about.Base != ""
}

// copyToServer brings the server's copy up to date and tells out of it.
func copyToServer(ctx context.Context, cl *docker.Client, c *config.Config, out io.Writer) error {
	about, ok := lastCopied(c)
	if !ok || about.Engine != cl.Context().ID {
		return nil
	}
	conn, err := cl.SSH(ctx)
	if err != nil {
		return err
	}
	r, err := placeOf(c, about.Engine, about.Base).Copy(ctx, conn, about.Items)
	if err != nil {
		return err
	}
	if r.Files > 0 {
		fmt.Fprintf(out, "Copied %d files (%s) to %s\n", r.Files, sizeText(r.Bytes), cl.Context().Name)
	}
	for _, k := range r.Kept {
		fmt.Fprintf(out, "Warning: %s changed on the server too, so it stays there as it is\n", strings.TrimPrefix(k, "workspace/"))
	}
	return nil
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// FollowServer is one look at a workspace on a server: files changed here go there, what the switch says
// comes back, and the ports its running containers publish answer here. Nothing for a workspace on this
// computer. It returns the ports that a program here holds, so they could not be brought.
func (s *Stack) FollowServer(ctx context.Context) ([]PortClash, error) {
	cl := onServer()
	if cl == nil {
		return nil, nil
	}
	c, _, err := s.Load()
	if err != nil {
		return nil, err
	}
	var failed []error
	if about, ok := lastCopied(c); ok && about.Engine == cl.Context().ID {
		p := placeOf(c, about.Engine, about.Base)
		if changed, err := p.Changed(about.Items); err != nil {
			failed = append(failed, err)
		} else if changed {
			failed = append(failed, copyToServer(ctx, cl, c, io.Discard))
		}
		failed = append(failed, s.bringSeen(ctx, cl, c, p, about))
	}
	clashes, err := bringPorts(ctx, cl, c)
	return clashes, errors.Join(append(failed, err)...)
}

// bringSeen reads what the switch's container wrote there.
func (s *Stack) bringSeen(ctx context.Context, cl *docker.Client, c *config.Config, p *server.Place, about copied) error {
	for _, it := range about.Items {
		if !it.Back {
			continue
		}
		conn, err := cl.SSH(ctx)
		if err != nil {
			return err
		}
		text, there, err := p.Read(ctx, conn, path.Join(it.Remote, state.SeenFile))
		if err != nil {
			return err
		}
		file := filepath.Join(it.Local, state.SeenFile)
		if !there {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		if old, err := os.ReadFile(file); err == nil && string(old) == text {
			continue
		}
		if err := os.MkdirAll(it.Local, 0o755); err != nil {
			return err
		}
		if err := files.Replace(file, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// bringPorts lets the ports published on the server by the workspace's and the extensions' running
// containers answer on localhost here, and ends those that are published no more.
func bringPorts(ctx context.Context, cl *docker.Client, c *config.Config) ([]PortClash, error) {
	list, err := docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	want, names := publishedBy(list, c.Project)
	placesMu.Lock()
	defer placesMu.Unlock()
	key := cl.Context().ID
	had := brought[key]
	for port := range had {
		if want[port] == "" {
			cl.Unforward(port)
		}
	}
	now := map[int]string{}
	var clashes []PortClash
	for port, addr := range want {
		if _, err := cl.Forward(port, addr); err != nil {
			if cl.PortsAreHere(ctx) { // what holds it here is that port itself
				continue
			}
			reason := err.Error()
			if _, after, ok := strings.Cut(reason, "bind: "); ok {
				reason = after
			}
			clashes = append(clashes, PortClash{Port: port, Service: names[port], Reason: reason})
			continue
		}
		now[port] = addr
	}
	brought[key] = now
	return clashes, nil
}

// publishedBy are the ports the running containers of project and of the extensions publish, with their
// address as the server sees it and their service.
func publishedBy(list []docker.Container, project string) (map[int]string, map[int]string) {
	want, names := map[int]string{}, map[int]string{}
	for _, ct := range list {
		of := cmp.Or(ct.Project, ct.Labels[standinProject]) // a stand-in has its service's ports
		if of != project && of != plugins.Project || !ct.HoldsPorts() {
			continue
		}
		for _, p := range ct.Ports {
			if p.Public == 0 || p.Protocol != "" && p.Protocol != "tcp" {
				continue
			}
			host := p.Host
			if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
				host = "127.0.0.1"
			}
			if want[p.Public] == "" || host == "127.0.0.1" {
				want[p.Public] = net.JoinHostPort(host, strconv.Itoa(p.Public))
			}
			names[p.Public] = cmp.Or(ct.Service, strings.TrimSuffix(strings.TrimPrefix(ct.Name, project+"-"), "-local")) // a stand-in has none
		}
	}
	return want, names
}

// ServerCopy is the server's folder with the copy of the workspace's files; empty when there is none.
func (s *Stack) ServerCopy() string {
	c, _, err := s.Load()
	if err != nil {
		return ""
	}
	about, _ := lastCopied(c)
	return about.Base
}

// DeleteServerCopy removes that folder, and what the switch's way home left on the server.
func (s *Stack) DeleteServerCopy(ctx context.Context) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	about, ok := lastCopied(c)
	if !ok {
		return nil
	}
	cl := onServer()
	if cl == nil || cl.Context().ID != about.Engine {
		return onItsEngine(st)
	}
	defer leaveHome(ctx, c.Project)()
	conn, err := cl.SSH(ctx)
	if err != nil {
		return err
	}
	return placeOf(c, about.Engine, about.Base).Delete(ctx, conn)
}

// LeaveServer ends what FollowServer brought here.
func LeaveServer() {
	placesMu.Lock()
	defer placesMu.Unlock()
	for id, ports := range brought {
		cl := docker.DefaultManager().Client(id)
		for port := range ports {
			cl.Unforward(port)
		}
		delete(brought, id)
	}
}

// onItsEngine refuses to run a workspace made for one server's Docker (or none) on another: there would
// be a second one of it, with other data.
func onItsEngine(st state.State) error {
	active := docker.DefaultManager().Active()
	if st.Engine == "" || st.Engine == active.ID {
		return nil
	}
	its, ok := docker.DefaultManager().Get(st.Engine)
	if !ok {
		return errors.New("the server this workspace runs on is not among the Docker environments any more: add it again")
	}
	return fmt.Errorf("this workspace runs on %s, but Rıhtım is connected to %s now: open the workspace again to go back to its server", its.Name, active.Name)
}
