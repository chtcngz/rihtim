// Package wayhome lets the containers of a workspace on a server reach services in the IDE on the
// developer's computer. The helper (cmd/relay) runs beside them under the name host.docker.internal and
// listens on a port while something listens on that port here; each connection comes over the helper's
// own input and output, which Rıhtım holds. The server needs no address of this computer and no setting,
// and nothing is open on the server itself. When Rıhtım goes, the helper goes, and the switch starts the
// containers again.
package wayhome

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

func settings() *yamux.Config {
	c := yamux.DefaultConfig()
	c.KeepAliveInterval = 10 * time.Second // a line that went dead without a word is found out
	c.LogOutput = io.Discard
	return c
}

// Serve is the helper. The first stream from the developer's side tells which ports to listen on, one
// line each time they change; every connection to one of them goes back as a stream that starts with the
// port's number.
func Serve(in io.Reader, out io.Writer) error {
	s, err := yamux.Client(pipe{in, out}, settings())
	if err != nil {
		return err
	}
	defer s.Close()
	ctl, err := s.Accept()
	if err != nil {
		return err
	}
	open := map[int]net.Listener{}
	defer func() {
		for _, l := range open {
			l.Close()
		}
	}()
	lines := bufio.NewScanner(ctl)
	for lines.Scan() {
		want := map[int]bool{}
		for _, f := range strings.Fields(lines.Text()) {
			if p, err := strconv.Atoi(f); err == nil && p > 0 && p < 65536 {
				want[p] = true
			}
		}
		for p, l := range open {
			if !want[p] {
				l.Close()
				delete(open, p)
			}
		}
		for p := range want {
			if open[p] != nil {
				continue
			}
			l, err := net.Listen("tcp", ":"+strconv.Itoa(p))
			if err != nil {
				continue // asked again with the next line
			}
			open[p] = l
			go accept(l, p, s)
		}
	}
	return lines.Err()
}

func accept(l net.Listener, port int, s *yamux.Session) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			st, err := s.Open()
			if err != nil {
				return
			}
			defer st.Close()
			if binary.Write(st, binary.BigEndian, uint16(port)) == nil {
				join(c, st)
			}
		}()
	}
}

// Keep is the developer's side, over the helper's output and input, until ctx or the helper ends. listens
// tells which ports something listens on here now, asked every second. Only those are let through.
func Keep(ctx context.Context, from io.Reader, to io.Writer, listens func() []int) error {
	s, err := yamux.Server(pipe{from, to}, settings())
	if err != nil {
		return err
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	ctl, err := s.Open()
	if err != nil {
		return err
	}
	var mu sync.Mutex
	var now []int
	go func() {
		for {
			st, err := s.Accept()
			if err != nil {
				return
			}
			go func() {
				defer st.Close()
				var port uint16
				if binary.Read(st, binary.BigEndian, &port) != nil {
					return
				}
				mu.Lock()
				ok := slices.Contains(now, int(port))
				mu.Unlock()
				if !ok {
					return
				}
				c, err := dialHere(int(port))
				if err != nil {
					return
				}
				defer c.Close()
				join(c, st)
			}()
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for first := true; ; first = false {
		ports := slices.Clone(listens())
		slices.Sort(ports)
		mu.Lock()
		changed := first || !slices.Equal(ports, now)
		now = ports
		mu.Unlock()
		if changed {
			if _, err := fmt.Fprintln(ctl, strings.Trim(fmt.Sprint(ports), "[]")); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.CloseChan():
			return errors.New("the helper on the server ended")
		case <-tick.C:
		}
	}
}

var dialHere = dial // replaced in tests

// dial: a dev server told "localhost" may listen on one of its two addresses only.
func dial(port int) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		return net.DialTimeout("tcp", net.JoinHostPort("::1", strconv.Itoa(port)), 3*time.Second)
	}
	return c, nil
}

// join carries both ways; a side that said all it had still gets its answer.
func join(c, stream net.Conn) {
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(stream, c)
		stream.Close() // half: yamux still reads
		close(done)
	}()
	_, err := io.Copy(c, stream)
	if t, ok := c.(*net.TCPConn); ok && err == nil {
		_ = t.CloseWrite()
	} else {
		c.Close()
	}
	<-done
}

type pipe struct {
	io.Reader
	io.Writer
}

func (p pipe) Close() error {
	if c, ok := p.Writer.(io.Closer); ok {
		_ = c.Close()
	}
	if c, ok := p.Reader.(io.Closer); ok {
		_ = c.Close()
	}
	return nil
}
