package docker

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// An engine on another computer, reached by SSH, is brought here in two ways, both over the client's
// one login: the engine's own address (a socket only this user can open) for the docker command, which
// would otherwise log in anew for every request, and ports of that computer, so that what a workspace
// there publishes answers on localhost as if it ran here.

// sshLocal is what a client listens on here.
type sshLocal struct {
	mu       sync.Mutex
	closed   bool
	endpoint string // DOCKER_HOST of the socket, once it is made
	socket   net.Listener
	ports    map[int]*portWay // by the port here
}

type portWay struct {
	to        string // the address there
	listeners []net.Listener
}

// SSH is the client's login at the engine's computer; nil and an error for an engine reached otherwise.
func (c *Client) SSH(ctx context.Context) (*ssh.Client, error) {
	u, err := url.Parse(c.EffectiveHost())
	if err != nil || !c.OverSSH() {
		return nil, errors.New("this Docker is not reached over SSH")
	}
	return c.ensureSSHClient(ctx, u)
}

// OverSSH tells whether the engine is another computer's, reached by SSH.
func (c *Client) OverSSH() bool {
	return strings.HasPrefix(strings.ToLower(c.EffectiveHost()), "ssh://")
}

// localEndpoint is the engine's address for programs of this computer; empty when none can be made.
func (c *Client) localEndpoint() string {
	c.here.mu.Lock()
	defer c.here.mu.Unlock()
	if c.here.endpoint != "" || c.here.closed {
		return c.here.endpoint
	}
	l, host, err := listenLocal()
	if err != nil {
		log.Warn("no local address for an engine over SSH", "err", err)
		return ""
	}
	c.here.socket, c.here.endpoint = l, host
	go serveWay(l, func() (net.Conn, error) {
		ctx, cancel := context.WithTimeout(context.Background(), sshTimeout)
		defer cancel()
		return c.dial(ctx, "", "")
	})
	return host
}

// Forward lets port (0: a free one) of this computer's localhost lead to addr as the engine's computer
// sees it. It returns the port here. Asked again for the same it changes nothing.
func (c *Client) Forward(port int, addr string) (int, error) {
	c.here.mu.Lock()
	defer c.here.mu.Unlock()
	if c.here.closed {
		return 0, net.ErrClosed
	}
	if w := c.here.ports[port]; port != 0 && w != nil {
		if w.to == addr {
			return port, nil
		}
		w.close()
		delete(c.here.ports, port)
	}
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return 0, err
	}
	w := &portWay{to: addr, listeners: []net.Listener{l}}
	port = l.Addr().(*net.TCPAddr).Port
	// Some programs try localhost's IPv6 address first. Without it they come to the other one.
	if six, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port))); err == nil {
		w.listeners = append(w.listeners, six)
	}
	for _, l := range w.listeners {
		go serveWay(l, func() (net.Conn, error) {
			ctx, cancel := context.WithTimeout(context.Background(), sshTimeout)
			defer cancel()
			sc, err := c.SSH(ctx)
			if err != nil {
				return nil, err
			}
			conn, err := sc.DialContext(ctx, "tcp", addr)
			if err != nil && ctx.Err() != nil {
				go c.probeSSH(sc)
			}
			return conn, err
		})
	}
	if c.here.ports == nil {
		c.here.ports = map[int]*portWay{}
	}
	c.here.ports[port] = w
	return port, nil
}

// PortsAreHere tells whether the ports of the engine's computer are this one's too: the server is this
// computer, or a Linux in its WSL, whose ports Windows brings to localhost by itself. It is tried with
// a port that is open there for a moment, once for each client.
func (c *Client) PortsAreHere(ctx context.Context) bool {
	c.portsHere.Lock()
	defer c.portsHere.Unlock()
	if c.portsHere.known {
		return c.portsHere.are
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sc, err := c.SSH(ctx)
	if err != nil {
		return false // asked again next time
	}
	l, err := sc.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		c.portsHere.known = true // the server allows no such port
		return false
	}
	defer l.Close()
	came := make(chan struct{}, 1)
	go func() {
		if conn, err := l.Accept(); err == nil {
			_ = conn.Close()
			came <- struct{}{}
		}
	}()
	for {
		// WSL takes a moment to bring a new port.
		if conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", l.Addr().String()); err == nil {
			select {
			case <-came: // not another program that has the number here
				c.portsHere.are = true
			case <-time.After(time.Second):
			}
			_ = conn.Close()
			c.portsHere.known = true
			return c.portsHere.are
		}
		select {
		case <-ctx.Done():
			c.portsHere.known = true
			return false
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// HeldThere tells whether something answers on port at the engine's computer.
func (c *Client) HeldThere(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	sc, err := c.SSH(ctx)
	if err != nil {
		return false
	}
	conn, err := sc.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Unforward ends Forward; connections under way go on.
func (c *Client) Unforward(port int) {
	c.here.mu.Lock()
	defer c.here.mu.Unlock()
	if w := c.here.ports[port]; w != nil {
		w.close()
		delete(c.here.ports, port)
	}
}

// Forwards tells whether port of this computer leads to the engine's.
func (c *Client) Forwards(port int) bool {
	c.here.mu.Lock()
	defer c.here.mu.Unlock()
	return c.here.ports[port] != nil
}

// Brought are the ports of this computer that lead to the engine's.
func (c *Client) Brought() []int {
	c.here.mu.Lock()
	defer c.here.mu.Unlock()
	out := []int{}
	for p := range c.here.ports {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func (w *portWay) close() {
	for _, l := range w.listeners {
		_ = l.Close()
	}
}

func (s *sshLocal) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.socket != nil {
		_ = s.socket.Close()
		s.endpoint, s.socket = "", nil
	}
	for p, w := range s.ports {
		w.close()
		delete(s.ports, p)
	}
}

func serveWay(l net.Listener, dial func() (net.Conn, error)) {
	for {
		in, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer in.Close()
			out, err := dial()
			if err != nil {
				return
			}
			defer out.Close()
			join(in, out)
		}()
	}
}

// join carries both directions, and the end of each on its own: a docker build or an attached container
// ends its input long before the answer is over.
func join(a, b net.Conn) {
	done := make(chan struct{}, 2)
	one := func(to, from net.Conn) {
		_, err := io.Copy(to, from)
		if w, ok := to.(interface{ CloseWrite() error }); ok && err == nil {
			_ = w.CloseWrite()
		} else {
			_ = to.Close()
			_ = from.Close()
		}
		done <- struct{}{}
	}
	go one(a, b)
	go one(b, a)
	<-done
	<-done
}

// CloseWrite tells the server that nothing more is sent.
func (s *sshStream) CloseWrite() error {
	if w, ok := s.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return errors.ErrUnsupported
}

// OtherProcessor tells whether the engine's computer has another kind of processor than this one.
func (c *Client) OtherProcessor(ctx context.Context) bool {
	if !c.OverSSH() {
		return false
	}
	info, err := c.InfoAPI(ctx)
	arch, known := map[string]string{"x86_64": "amd64", "aarch64": "arm64"}[info.Arch]
	return err == nil && known && arch != runtime.GOARCH
}
