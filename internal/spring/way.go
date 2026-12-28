package spring

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/reach"
	"github.com/chtcngz/rihtim/internal/run"
)

// Way opens connections to a service's ports.
type Way interface {
	Listening(ctx context.Context) ([]int, error)
	Dial(ctx context.Context, port int) (net.Conn, error)
	Close()
}

// Machine is the way to a process on this computer: only the ports it is known by.
type Machine struct{}

func (Machine) Listening(context.Context) ([]int, error) { return nil, nil }
func (Machine) Close()                                   {}
func (Machine) Dial(ctx context.Context, port int) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// Container is the way to a container's ports, published or not: each connection is a helper of its
// own in the container's network (internal/reach), and ends with it.
type Container struct {
	ID    string
	Image func(context.Context) (string, error) // the helper's (explorer.Manager.RelayImage)

	mu    sync.Mutex
	spare *helper // started to ask for the ports, not connected yet
}

func (c *Container) Listening(ctx context.Context) ([]int, error) {
	h, err := c.start(ctx)
	if err != nil {
		return nil, err
	}
	c.keep(h)
	return h.ports, nil
}

func (c *Container) keep(h *helper) {
	c.mu.Lock()
	old := c.spare
	c.spare = h
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (c *Container) Close() { c.keep(nil) }

// patience is how long the first helper gets, which takes about a second: Docker behind WSL's relay loses a
// container's output at times, and who waits for that one waits for nothing. The second gets all of ctx.
var patience = 8 * time.Second

func (c *Container) Dial(ctx context.Context, port int) (net.Conn, error) {
	first, cancel := context.WithTimeout(ctx, patience)
	conn, err := c.dial(first, port)
	late := first.Err() != nil
	cancel()
	if err != nil && late && ctx.Err() == nil {
		return c.dial(ctx, port)
	}
	return conn, err
}

func (c *Container) dial(ctx context.Context, port int) (net.Conn, error) {
	c.mu.Lock()
	h := c.spare
	c.spare = nil
	c.mu.Unlock()
	if h == nil {
		var err error
		if h, err = c.start(ctx); err != nil {
			return nil, err
		}
	}
	stop := context.AfterFunc(ctx, func() { h.Close() })
	defer stop()
	if _, err := fmt.Fprintf(h.in, "%d\n", port); err != nil {
		h.Close()
		return nil, err
	}
	line, err := h.out.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "ok" {
		h.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errRefused
	}
	return h, nil
}

var errRefused = errors.New("connection refused")

func (c *Container) start(ctx context.Context) (*helper, error) {
	image, err := c.Image(ctx)
	if err != nil {
		return nil, err
	}
	// The helper outlives the call that needed it; it ends with its input.
	life, kill := context.WithCancel(run.PinDocker(context.WithoutCancel(ctx)))
	cmd := run.Command(life, "docker", "run", "--rm", "-i", "--pull", "never", "--name", "rihtim-spring-"+strings.ToLower(rand.Text()[:12]),
		"--label", docker.HelperLabel+"=spring", "--network", "container:"+c.ID, "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--read-only", "--memory", "64m", "--pids-limit", "64",
		"--log-driver", "none", image, "reach")
	h := &helper{cmd: cmd, kill: kill, done: make(chan struct{})}
	cmd.Stderr = &h.stderr
	if h.in, err = cmd.StdinPipe(); err != nil {
		kill()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		kill()
		return nil, err
	}
	h.out = bufio.NewReader(out)
	if err := cmd.Start(); err != nil {
		kill()
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { h.Close() })
	defer stop()
	line, err := h.out.ReadString('\n')
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), reach.Hello)
	if err != nil || !ok {
		h.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New(i18n.F("Rıhtım's helper did not start: %s", strings.TrimSpace(h.stderr.String())))
	}
	for _, f := range strings.Fields(rest) {
		if p, err := strconv.Atoi(f); err == nil {
			h.ports = append(h.ports, p)
		}
	}
	return h, nil
}

// helper is a helper's container as a connection.
type helper struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr bytes.Buffer // read once the command ended
	ports  []int
	kill   context.CancelFunc
	once   sync.Once
	done   chan struct{}
}

func (h *helper) Read(p []byte) (int, error)  { return h.out.Read(p) }
func (h *helper) Write(p []byte) (int, error) { return h.in.Write(p) }

// Close ends the helper and waits for it, at most some seconds.
func (h *helper) Close() error {
	h.once.Do(func() {
		h.in.Close()
		t := time.AfterFunc(5*time.Second, h.kill)
		go func() {
			_ = h.cmd.Wait()
			t.Stop()
			h.kill()
			close(h.done)
		}()
	})
	<-h.done
	return nil
}

type helperAddr struct{}

func (helperAddr) Network() string { return "docker" }
func (helperAddr) String() string  { return "docker" }

func (h *helper) LocalAddr() net.Addr              { return helperAddr{} }
func (h *helper) RemoteAddr() net.Addr             { return helperAddr{} }
func (h *helper) SetDeadline(time.Time) error      { return nil }
func (h *helper) SetReadDeadline(time.Time) error  { return nil }
func (h *helper) SetWriteDeadline(time.Time) error { return nil }
