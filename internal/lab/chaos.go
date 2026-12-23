package lab

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/fault"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

type Fault = fault.Fault

// Way is what a chaos test stands between.
type Way struct {
	Root, Service string
	Port          int    // of this machine; of the service's container when Docker
	Client        string // the service that is the client; "" is one pointed at the address by hand
	Docker        bool   // the address is inside the client's container
}

// ChaosSession is the way open now. It stays open after a test, passing everything on, so that a
// client pointed at it keeps its service, until it is closed.
type ChaosSession struct {
	Way
	Address, Target string
	File            string // the environment to start the client with from the IDE
	Fault           Fault  // the last one
	Until           string // when the one under way ends; "" when none is
}

// Chaos holds the one way open at a time.
type Chaos struct {
	mu  sync.Mutex // held while a way is opened
	cur *openWay

	starting sync.Mutex
	cancel   context.CancelFunc
}

type openWay struct {
	session ChaosSession
	until   time.Time
	set     func(Fault) error
	close   func()
	done    <-chan struct{} // closed when it ended, by itself too
}

func (w *openWay) alive() bool {
	select {
	case <-w.done:
		return false
	default:
		return true
	}
}

// Workspace is what opening a way needs to know.
type Workspace struct {
	Config   *config.Config
	State    state.State
	StateDir string
	// Image gives the image that has the relay, on the engine (explorer.Manager.AgentImage).
	Image func(context.Context) (string, error)
}

// Session is the way open now, the zero one when there is none.
func (p *Chaos) Session() ChaosSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now()
}

func (p *Chaos) now() ChaosSession {
	if p.cur == nil {
		return ChaosSession{}
	}
	if !p.cur.alive() {
		p.drop()
		return ChaosSession{}
	}
	s := p.cur.session
	if time.Now().Before(p.cur.until) {
		s.Until = p.cur.until.UTC().Format(time.RFC3339Nano)
	}
	return s
}

func (p *Chaos) drop() {
	if p.cur == nil {
		return
	}
	p.cur.close()
	if f := p.cur.session.File; f != "" {
		os.Remove(f)
	}
	p.cur = nil
}

// Start begins a fault on way, which is opened unless it is the one open.
func (p *Chaos) Start(ctx context.Context, w Workspace, way Way, f Fault) (ChaosSession, error) {
	if !f.Valid() {
		return ChaosSession{}, errors.New(i18n.T("Check the numbers of the test"))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	open := p.now()
	if open.Until != "" {
		return ChaosSession{}, errors.New(i18n.T("A chaos test is running, stop it first"))
	}
	if open.Address != "" && open.Way != way {
		return ChaosSession{}, errors.New(i18n.T("The address of another chaos test is open, close it first"))
	}
	if open.Address == "" {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		p.setCancel(cancel)
		defer p.setCancel(nil)
		var err error
		if way.Docker {
			p.cur, err = openDocker(ctx, w, way)
		} else {
			p.cur, err = openLocal(w, way)
		}
		if err == nil && ctx.Err() != nil { // closed meanwhile
			err = ctx.Err()
			p.drop()
		}
		if err != nil {
			return ChaosSession{}, err
		}
	}
	if err := p.set(f); err != nil {
		return ChaosSession{}, err
	}
	return p.now(), nil
}

func (p *Chaos) set(f Fault) error {
	// A relay that cannot be told is ended: nobody would know what it does.
	if err := p.cur.set(f); err != nil {
		p.drop()
		return err
	}
	p.cur.until = time.Now().Add(time.Duration(f.Seconds) * time.Second)
	if f != (Fault{}) {
		p.cur.session.Fault = f
	}
	return nil
}

func (p *Chaos) setCancel(c context.CancelFunc) {
	p.starting.Lock()
	p.cancel = c
	p.starting.Unlock()
}

// Stop ends the fault; the way stays open and passes everything on.
func (p *Chaos) Stop() (ChaosSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now().Until == "" {
		return p.now(), nil
	}
	err := p.set(Fault{})
	return p.now(), err
}

// Close closes the way, or gives up one that is being opened.
func (p *Chaos) Close() {
	p.starting.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	p.starting.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.drop()
}

// listen takes a free port that means nothing to the workspace: a listener on a service's
// local_port is the sign that it runs in the IDE, which stops its container (the switch).
func listen(c *config.Config) (net.Listener, error) {
	return listenBut(func(port int) bool {
		return port == c.Gateway.Port || port == c.Gateway.DashboardPort ||
			slices.ContainsFunc(c.Services, func(s *config.Service) bool { return slices.Contains(localPorts(c, s), port) })
	})
}

func listenBut(taken func(int) bool) (net.Listener, error) {
	for {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil || !taken(ln.Addr().(*net.TCPAddr).Port) {
			return ln, err
		}
		defer ln.Close() // after another is found, so that it is another
	}
}

func openLocal(w Workspace, way Way) (*openWay, error) {
	ln, err := listen(w.Config)
	if err != nil {
		return nil, err
	}
	file := ""
	if way.Client != "" {
		var env config.Pairs
		env, err = clientEnvironment(w.Config, w.State, way.Client, way.Service, way.Port, ln.Addr().(*net.TCPAddr).Port)
		if err == nil {
			file, err = writeClientEnv(w.StateDir, way.Client, env)
		}
		if err != nil {
			ln.Close()
			return nil, err
		}
	}
	target := net.JoinHostPort("127.0.0.1", strconv.Itoa(way.Port))
	r := fault.NewRelay(ln, target)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Serve()
	}()
	return &openWay{
		session: ChaosSession{Way: way, Address: ln.Addr().String(), Target: target, File: file},
		set:     func(f Fault) error { r.Set(f); return nil },
		close:   func() { r.Close(); <-done },
		done:    done,
	}, nil
}

// meet is an address of dst on a network src is on too.
func meet(src, dst member) (network, ip string) {
	for id, addr := range dst.IP {
		if src.IP[id] != "" && (network == "" || id < network) {
			network, ip = id, addr
		}
	}
	return network, ip
}

// openDocker runs the relay in a container of its own that shares the client's network, so its
// address is one of the client's 127.0.0.1. Nothing of either container is changed. It ends with
// its standard input, that is with this process, a crash included.
func openDocker(ctx context.Context, w Workspace, way Way) (*openWay, error) {
	svc := w.Config.Service(way.Service)
	if svc == nil || way.Client == way.Service || !slices.Contains(svc.ContainerPorts(), way.Port) {
		return nil, errors.New(i18n.F("Port %d is not one of %s's container", way.Port, way.Service))
	}
	engine := run.PinDocker(context.WithoutCancel(ctx))
	ctx, cancel := context.WithCancel(run.PinDocker(ctx))
	defer cancel()
	ms, err := members(ctx, w.Config)
	if err != nil {
		return nil, err
	}
	src, err := only(ms, way.Client)
	if err != nil {
		return nil, err
	}
	dst, err := only(ms, way.Service)
	if err != nil {
		return nil, err
	}
	network, ip := meet(src, dst)
	if ip == "" {
		return nil, errors.New(i18n.F("%s and %s share no Docker network", way.Client, way.Service))
	}
	image, err := w.Image(ctx)
	if err != nil {
		return nil, err
	}
	target := net.JoinHostPort(ip, strconv.Itoa(way.Port))
	name := "rihtim-chaos-" + strings.ToLower(rand.Text()[:12])
	life, kill := context.WithCancel(engine)
	cmd := run.Command(life, "docker", "run", "--rm", "-i", "--pull", "never", "--name", name,
		"--label", docker.HelperLabel+"=chaos", "--network", "container:"+src.ID, "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--read-only", "--memory", "128m", "--pids-limit", "64",
		"--log-driver", "none", image, "relay", target)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		kill()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		kill()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		kill()
		return nil, err
	}
	lines, done := make(chan string, 4), make(chan struct{})
	go func() {
		defer close(done)
		for s := bufio.NewScanner(stdout); s.Scan(); {
			select {
			case lines <- s.Text():
			case <-life.Done():
			}
		}
		_ = cmd.Wait()
	}()
	end := sync.OnceFunc(func() {
		stdin.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			kill()
			gone, stop := context.WithTimeout(engine, 10*time.Second)
			defer stop()
			_, _ = run.Output(gone, "", "docker", "rm", "-f", name)
			<-done
		}
		kill()
	})
	answer := func(ctx context.Context) (string, error) {
		select {
		case l := <-lines:
			return l, nil
		case <-done:
			return "", errors.New(i18n.F("The test's relay did not start: %s", strings.TrimSpace(stderr.String())))
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	addr, err := answer(ctx)
	if err == nil && !strings.HasPrefix(addr, "127.0.0.1:") {
		err = errors.New(i18n.F("The test's relay did not start: %s", addr))
	}
	if err != nil {
		end()
		return nil, err
	}
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Second):
			}
			if ms, err := members(life, w.Config); err == nil && !stillMeet(ms, src, dst, network) {
				end()
				return
			}
		}
	}()
	return &openWay{
		session: ChaosSession{Way: way, Address: addr, Target: target},
		set: func(f Fault) error {
			raw, _ := json.Marshal(f)
			if _, err := fmt.Fprintf(stdin, "%s\n", raw); err != nil {
				return err
			}
			wait, stop := context.WithTimeout(life, 10*time.Second)
			defer stop()
			_, err := answer(wait)
			return err
		},
		close: end,
		done:  done,
	}, nil
}

// stillMeet tells whether the client is the container it was, and the service, if it runs, at the
// address it had.
func stillMeet(ms []member, src, dst member, network string) bool {
	same := false
	for _, m := range ms {
		if m.ID == src.ID {
			same = m.Started.Equal(src.Started)
		}
		if m.Name == dst.Name && m.IP[network] != dst.IP[network] {
			return false
		}
	}
	return same
}
