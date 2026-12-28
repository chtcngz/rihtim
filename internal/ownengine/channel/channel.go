// Package channel is how the two halves of Rıhtım's own Docker engine speak: the helper on Windows
// (internal/ownengine) and the agent in the engine's WSL distribution (internal/ownengine/agent). One
// wsl.exe's input and output carry any number of connections, so nothing listens on a port.
package channel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

// HostIP is Windows as the containers see it (host.docker.internal). It is Docker Desktop's: projects
// have it written in them.
const HostIP = "192.168.65.254"

// Ended is the last a command of the setup says when it went well. wsl.exe tells of a failure that was
// none when something was still on its way to a program that had just ended.
const Ended = "rihtim-agent: it went well"

// Kind is what a connection is for, told in its first three bytes: the kind and a port.
type Kind byte

const (
	Docker Kind = 'D' // the engine's socket
	Agent  Kind = 'A' // the agent itself (HTTP: /status, /start, /stop)
	Port   Kind = 'P' // a port in the distribution
	Host   Kind = 'H' // a port of Windows, opened by the agent
	// What leaves the engine by way of Windows, opened by the agent. After TCP and UDP comes the
	// address (To).
	TCP  Kind = 'T'
	UDP  Kind = 'U' // each datagram as one frame
	Web  Kind = 'W' // what a program sends to an HTTP proxy
	Name Kind = 'N' // one DNS question and its answer, as frames
)

// Gate is the engine's side of the network it shares with Windows. dockerd finds a web proxy there, and
// the containers their name server; neither listens on an address other computers reach.
const (
	Gate    = "192.168.65.1"
	WebPort = 3128
)

// Session is the many connections over one.
type Session struct{ *yamux.Session }

func config() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	// 256 KB by default, which made an image's download through the channel slow.
	c.MaxStreamWindowSize = 4 << 20
	// A computer that wakes up needs a moment.
	c.KeepAliveInterval, c.ConnectionWriteTimeout = 30*time.Second, 30*time.Second
	return c
}

func Client(c io.ReadWriteCloser) (Session, error) {
	s, err := yamux.Client(c, config())
	return Session{s}, err
}

func Server(c io.ReadWriteCloser) (Session, error) {
	s, err := yamux.Server(c, config())
	return Session{s}, err
}

// Dial opens a connection of its kind.
func (s Session) Dial(k Kind, port int) (net.Conn, error) {
	if s.Session == nil {
		return nil, errors.New("not connected to the engine")
	}
	c, err := s.OpenStream()
	if err != nil {
		return nil, err
	}
	head := [3]byte{byte(k)}
	binary.BigEndian.PutUint16(head[1:], uint16(port))
	if _, err := c.Write(head[:]); err != nil {
		c.Close()
		return nil, err
	}
	return Conn{c}, nil
}

// DialHost opens a port of Windows. The helper tells with one byte once it has it (Opened); without
// that, nothing listens there.
func (s Session) DialHost(ctx context.Context, port int) (net.Conn, error) {
	c, err := s.Dial(Host, port)
	if err != nil {
		return nil, err
	}
	if end, ok := ctx.Deadline(); ok {
		_ = c.SetReadDeadline(end)
	}
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		c.Close()
		return nil, fmt.Errorf("port %d of Windows: %w", port, err)
	}
	_ = c.SetReadDeadline(time.Time{})
	return c, nil
}

// DialTo opens an address by way of Windows; an error where Windows does not reach it.
func (s Session) DialTo(ctx context.Context, k Kind, address string) (net.Conn, error) {
	c, err := s.Dial(k, 0)
	if err != nil {
		return nil, err
	}
	if end, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(end)
	}
	if err := Frame(c, []byte(address)); err != nil {
		c.Close()
		return nil, err
	}
	// Nothing: it is open. Anything else is why it is not.
	why, err := Framed(c)
	if err == nil && len(why) > 0 {
		err = errors.New(string(why))
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// To reads the address of a TCP or UDP connection; Reached answers it.
func To(c net.Conn) (string, error) {
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	b, err := Framed(c)
	_ = c.SetReadDeadline(time.Time{})
	return string(b), err
}

func Reached(c net.Conn, err error) error {
	why := ""
	if err != nil {
		if why = err.Error(); why == "" {
			why = "not reached"
		}
	}
	return Frame(c, []byte(why[:min(len(why), 1<<10)]))
}

// Frame writes b with its length before it, as DNS does over TCP.
func Frame(w io.Writer, b []byte) error {
	if len(b) > 0xffff {
		return errors.New("too long")
	}
	_, err := w.Write(append(binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(b)), uint16(len(b))), b...))
	return err
}

func Framed(r io.Reader) ([]byte, error) {
	var n [2]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(n[:]))
	_, err := io.ReadFull(r, b)
	return b, err
}

// Opened tells the other side that the port it asked for is open.
func Opened(c net.Conn) error {
	_, err := c.Write([]byte{1})
	return err
}

// Conn's Close ends both directions: yamux's own ends only what is sent.
type Conn struct{ *yamux.Stream }

func (c Conn) CloseWrite() error { return c.Stream.Close() }

func (c Conn) Close() error {
	err := c.Stream.Close()
	// Whoever still reads is let go of; the other side's end frees the stream.
	_ = c.Stream.SetDeadline(time.Now())
	return err
}

// Serve hands each connection the other side opens to handle, until the session ends.
func (s Session) Serve(handle func(k Kind, port int, c net.Conn)) error {
	for {
		st, err := s.AcceptStream()
		if err != nil {
			return err
		}
		go func() {
			var head [3]byte
			_ = st.SetReadDeadline(time.Now().Add(30 * time.Second))
			if _, err := io.ReadFull(st, head[:]); err != nil {
				st.Close()
				return
			}
			_ = st.SetReadDeadline(time.Time{})
			handle(Kind(head[0]), int(binary.BigEndian.Uint16(head[1:])), Conn{st})
		}()
	}
}

// Join passes on what each side sends until both have ended. The end of one direction is passed on as
// such: a program in a container still answers after its input has ended.
func Join(a, b io.ReadWriteCloser) {
	var wg sync.WaitGroup
	pass := func(to, from io.ReadWriteCloser) {
		defer wg.Done()
		_, err := io.Copy(to, from)
		if w, ok := to.(interface{ CloseWrite() error }); ok && err == nil {
			_ = w.CloseWrite()
			return
		}
		to.Close()
		if err != nil {
			from.Close()
		}
	}
	wg.Add(2)
	go pass(a, b)
	go pass(b, a)
	wg.Wait()
	a.Close()
	b.Close()
}

// Pair is one connection made of a program's output and input.
type Pair struct {
	io.Reader
	io.WriteCloser
}

// Listener gives the connections put in it to a server that wants a net.Listener.
type Listener struct {
	conns chan net.Conn
	once  sync.Once
	done  chan struct{}
}

func NewListener() *Listener { return &Listener{conns: make(chan net.Conn), done: make(chan struct{})} }

func (l *Listener) Put(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.done:
		c.Close()
	}
}

func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *Listener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *Listener) Addr() net.Addr { return addr{} }

type addr struct{}

func (addr) Network() string { return "channel" }
func (addr) String() string  { return "channel" }

func (k Kind) String() string { return fmt.Sprintf("%c", byte(k)) }
