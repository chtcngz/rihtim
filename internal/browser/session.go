package browser

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/pageprobe"
	"github.com/chtcngz/rihtim/internal/run"
)

// Service is one whose pages are collected from.
type Service struct {
	Key       string // the workspace and the service
	Name      string
	Port      int    // in its container
	Route     string // of its page at the gateway; "" for /
	Networks  []string
	Project   string // its compose project, whose switch leads the route
	SwitchDir string // what the switch reads (state.SwitchDir)
	// Image gives the relay's image (explorer.Manager.RelayImage).
	Image func(context.Context) (string, error)
	// Get reads a file of the service by its path in its container's server.
	Get func(ctx context.Context, path string) ([]byte, error)
	// Leads tells to which service the gateway leads a path, "" for none.
	Leads func(path string) string
	// Behind is the longest query a service runs on a database now, begun after since; nil: none.
	Behind func(ctx context.Context, service string, since time.Time) *Behind
	// Built names the build the service runs now, "" when it is not known.
	Built func(ctx context.Context) string
}

// Manager has the services collected from now. Everything ends with Rıhtım: the relays with their
// input, and the switch leads a route past a relay that is gone.
type Manager struct {
	mu   sync.Mutex
	open map[string]*session
	busy sync.Mutex // one is opened or closed at a time
}

type session struct {
	service  Service
	relay    string // its container
	problems *Problems
	close    func()
	done     chan struct{}
}

// relayFile is where the switch reads which routes go through a relay (switch.sh: through_page_relay).
const relayFile = "browser"

// standinLabel makes the relay one of the switch's own: they go with it, so that `down` finds the
// project's networks free, also from the command line.
const standinLabel = "rihtim.standin.project"

// Seen is what the service's pages told, and whether it is collected from now.
func (m *Manager) Seen(key string) (Seen, bool) {
	s := m.session(key)
	if s == nil {
		return Seen{Problems: []Problem{}, Visits: []Visits{}}, false
	}
	return s.problems.Seen(), true
}

func (m *Manager) session(key string) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open[key]
}

// Clear forgets what the service's pages told so far.
func (m *Manager) Clear(key string) {
	if s := m.session(key); s != nil {
		s.problems.Clear()
	}
}

// Forget drops the source maps read from the service: its container is another one.
func (m *Manager) Forget(key string) {
	if s := m.session(key); s != nil {
		s.problems.Forget()
	}
}

// Start puts a relay in front of the service and leads its route through it.
func (m *Manager) Start(ctx context.Context, v Service) error {
	m.busy.Lock()
	defer m.busy.Unlock()
	if m.session(v.Key) != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	s, err := start(ctx, v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.open == nil {
		m.open = map[string]*session{}
	}
	m.open[v.Key] = s
	m.mu.Unlock()
	if err = m.writeRoutes(v.SwitchDir); err == nil {
		err = routed(ctx, v.Project, s.relay)
	}
	if err != nil {
		m.stop(v.Key)
		return err
	}
	go func() { // stopped with the stack, say
		<-s.done
		m.mu.Lock()
		gone := m.open[v.Key] == s
		if gone {
			delete(m.open, v.Key)
		}
		m.mu.Unlock()
		if gone {
			_ = m.writeRoutes(v.SwitchDir)
		}
	}()
	return nil
}

// Stop leads the route to the service again and ends the relay.
func (m *Manager) Stop(key string) {
	m.busy.Lock()
	defer m.busy.Unlock()
	m.stop(key)
}

func (m *Manager) stop(key string) {
	m.mu.Lock()
	s := m.open[key]
	delete(m.open, key)
	m.mu.Unlock()
	if s == nil {
		return
	}
	_ = m.writeRoutes(s.service.SwitchDir)
	go func() {
		ledPast(s)
		s.close()
	}()
}

// Close ends every collecting.
func (m *Manager) Close() {
	m.busy.Lock()
	defer m.busy.Unlock()
	m.mu.Lock()
	keys := make([]string, 0, len(m.open))
	for k := range m.open {
		keys = append(keys, k)
	}
	m.mu.Unlock()
	for _, k := range keys {
		m.stop(k)
	}
}

// writeRoutes tells the switch of the workspace which services' routes go through a relay.
func (m *Manager) writeRoutes(dir string) error {
	var lines []string
	m.mu.Lock()
	for _, s := range m.open {
		if s.service.SwitchDir == dir {
			lines = append(lines, fmt.Sprintf("%s %s %d\n", s.service.Name, s.relay, pageprobe.Port))
		}
	}
	m.mu.Unlock()
	path := filepath.Join(dir, relayFile)
	if len(lines) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	slices.Sort(lines)
	return os.WriteFile(path, []byte(strings.Join(lines, "")), 0o644)
}

// Traefik takes a changed file at once, but not two within 2 s (its providersThrottleDuration), and
// says nothing of it: 1.9 s was the longest seen.
const taken = 2500 * time.Millisecond

const askEvery = 400 * time.Millisecond

var errNoSwitch = errors.New("no switch runs")

// routes are the gateway's as the workspace's switch wrote them last.
var routes = func(ctx context.Context, project string) (string, error) {
	ids, err := run.Output(run.PinDocker(ctx), "", "docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+project, "--filter", "volume=/routes")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(ids) == "" {
		return "", errNoSwitch
	}
	var all strings.Builder
	for _, id := range strings.Fields(ids) {
		out, err := run.Output(run.PinDocker(ctx), "", "docker", "exec", id, "cat", "/routes/rihtim.yml")
		if err != nil {
			return "", err
		}
		all.WriteString(out)
	}
	return all.String(), nil
}

// routed waits until the gateway's routes lead through the relay: a page opened before is not seen.
func routed(ctx context.Context, project, relay string) error {
	wait, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for wait.Err() == nil {
		out, err := routes(wait, project)
		if errors.Is(err, errNoSwitch) {
			break
		}
		if err == nil && strings.Contains(out, "http://"+relay+":") {
			select {
			case <-time.After(taken):
			case <-ctx.Done():
			}
			return ctx.Err()
		}
		select {
		case <-wait.Done():
		case <-time.After(askEvery):
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New(i18n.T("The gateway did not lead the page through Rıhtım. Press Update in the title bar so that the gateway takes this version's settings, then try again"))
}

// ledPast waits until the gateway's routes no longer lead through the relay, which would answer
// nothing once it is gone. One round of the switch takes a second more for every port that does not
// answer, as on Windows, so no fixed time is enough. Traefik takes the routes while the relay lingers.
func ledPast(s *session) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		if out, err := routes(ctx, s.service.Project); errors.Is(err, errNoSwitch) || err == nil && !strings.Contains(out, "http://"+s.relay+":") {
			return
		}
		select {
		case <-s.done:
			return
		case <-ctx.Done():
		case <-time.After(askEvery):
		}
	}
}

// start runs the relay in a container of its own on the service's networks.
func start(ctx context.Context, v Service) (*session, error) {
	if len(v.Networks) == 0 || v.Port == 0 {
		return nil, errors.New(i18n.F("%s is on no network the gateway reaches it by", v.Name))
	}
	image, err := v.Image(ctx)
	if err != nil {
		return nil, err
	}
	life, kill := context.WithCancel(run.PinDocker(context.WithoutCancel(ctx)))
	name := "rihtim-page-" + strings.ToLower(rand.Text()[:12])
	cmd := run.Command(life, "docker", "run", "--rm", "-i", "--pull", "never", "--name", name,
		"--label", docker.HelperLabel+"=page", "--label", standinLabel+"="+v.Project, "--label", "traefik.enable=false",
		"--network", v.Networks[0], "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only",
		"--memory", "128m", "--pids-limit", "128", "--log-driver", "none",
		image, "page", v.Name+":"+strconv.Itoa(v.Port), v.Route)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		kill()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		kill()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		kill()
		return nil, err
	}
	s := &session{service: v, relay: name, problems: NewProblems(v.Get), done: make(chan struct{})}
	s.problems.leads, s.problems.behind, s.problems.built = v.Leads, v.Behind, v.Built
	s.close = sync.OnceFunc(func() {
		in.Close() // which ends it by itself, a moment later: nobody waits for it
		go func() {
			defer kill()
			select {
			case <-s.done:
			case <-time.After(20 * time.Second):
				gone, cancel := context.WithTimeout(run.PinDocker(context.Background()), 10*time.Second)
				defer cancel()
				_, _ = run.Output(gone, "", "docker", "rm", "-f", name)
			}
		}()
	})
	ready := make(chan struct{})
	// What the pages tell waits here while a map is read, so that the relay never waits for it.
	batches := make(chan pageprobe.Batch, 256)
	go func() {
		for b := range batches {
			s.problems.Add(life, b)
		}
	}()
	go func() {
		defer close(s.done)
		defer close(batches)
		lines := bufio.NewReader(out)
		if l, err := lines.ReadString('\n'); err == nil && strings.HasPrefix(l, pageprobe.Hello+" ") {
			close(ready)
			for d := json.NewDecoder(lines); ; {
				var b pageprobe.Batch
				if d.Decode(&b) != nil {
					break
				}
				select {
				case batches <- b:
				default: // a page that floods: what it says over and over is known by now
				}
			}
		}
		_ = cmd.Wait()
	}()
	select {
	case <-ready:
	case <-s.done:
		kill()
		return nil, errors.New(i18n.F("Rıhtım's helper did not start: %s", strings.TrimSpace(stderr.String())))
	case <-ctx.Done():
		s.close()
		return nil, ctx.Err()
	}
	for _, n := range v.Networks[1:] {
		if _, err := run.Output(run.PinDocker(ctx), "", "docker", "network", "connect", n, name); err != nil {
			s.close()
			return nil, err
		}
	}
	return s, nil
}

// Clean removes what a Rıhtım that crashed left for the switch, which leads no route by it any more.
func Clean(switchDir string) { _ = os.Remove(filepath.Join(switchDir, relayFile)) }

// PathIn is a page's path as the service itself has it: without the route the gateway strips.
func PathIn(prefix, path string) string {
	if prefix = strings.TrimSuffix(prefix, "/"); prefix != "" {
		if rest, ok := strings.CutPrefix(path, prefix); ok && strings.HasPrefix(rest, "/") {
			path = rest
		}
	}
	return (&url.URL{Path: path}).EscapedPath()
}
