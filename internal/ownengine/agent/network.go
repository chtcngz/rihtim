package agent

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
)

const webProxy = "http://" + channel.Gate + ":3128"

// directTimeout is how long the engine's own way out has, before Windows is asked.
const directTimeout = 6 * time.Second

func (s *Server) Network() Network {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.net
}

func (s *Server) setWay(byWindows bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.route != nil {
		if err := s.route(byWindows); err != nil {
			return err
		}
	}
	if s.net.ByWindows != byWindows {
		log.Print("the engine's connections go by way of Windows: ", byWindows)
	}
	s.net.ByWindows = byWindows
	return nil
}

// dial opens a connection for dockerd by the engine's own way; where that leads nowhere it is tried
// through Windows, whose helper sees by that that this is the better one here.
func (s *Server) dial(ctx context.Context, address string) (net.Conn, error) {
	short, cancel := context.WithTimeout(ctx, directTimeout)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(short, "tcp", address)
	if err == nil || errors.Is(err, syscall.ECONNREFUSED) || ctx.Err() != nil {
		return c, err
	}
	if by, e := s.session().DialTo(ctx, channel.TCP, address); e == nil {
		return by, nil
	}
	return nil, err
}

// serveWeb answers what comes to the proxy at the gate.
func (s *Server) serveWeb(l net.Listener) {
	own := outside.Web{Dial: s.dial}
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			if s.Network().ByWindows {
				if to, err := s.session().Dial(channel.Web, 0); err == nil {
					channel.Join(c, to)
					return
				}
			}
			own.Serve(c)
		}()
	}
}

// ask has Windows answer a DNS question; what it cannot answer, WSL's own name server does.
func (s *Server) ask(q []byte) []byte {
	if c, err := s.session().Dial(channel.Name, 0); err == nil {
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		err = channel.Frame(c, q)
		var a []byte
		if err == nil {
			a, err = channel.Framed(c)
		}
		c.Close()
		if err == nil && len(a) > 0 {
			return a
		}
	}
	if s.names == "" {
		return outside.Failed(q)
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(s.names, "53"), 3*time.Second)
	if err != nil {
		return outside.Failed(q)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if err := channel.Frame(c, q); err != nil {
		return outside.Failed(q)
	}
	a, err := channel.Framed(c)
	if err != nil {
		return outside.Failed(q)
	}
	return a
}

const plainDNS = 512 // what a datagram may hold for one who did not say otherwise

func (s *Server) serveNames(u net.PacketConn, t net.Listener) {
	go func() {
		for {
			c, err := t.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for {
					_ = c.SetDeadline(time.Now().Add(30 * time.Second))
					q, err := channel.Framed(c)
					if err != nil || channel.Frame(c, s.ask(q)) != nil {
						return
					}
				}
			}()
		}
	}()
	b := make([]byte, 64<<10)
	for {
		n, from, err := u.ReadFrom(b)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		q := append([]byte(nil), b[:n]...)
		go func() { _, _ = u.WriteTo(outside.Short(s.ask(q), plainDNS), from) }()
	}
}

// --- certificates ----------------------------------------------------------------------------------

// Where Go looks for them (dockerd and docker's builder are Go programs): the file is Alpine's own and
// stays as it is, and every file of the folder is read beside it.
var (
	usualRoots = "/etc/ssl/certs/ca-certificates.crt"
	addedRoots = "/etc/ssl/certs/rihtim-windows.pem"
	everyRoot  = "/run/rihtim/roots.pem" // both in one, for programs that take one file
)

func certificates(data []byte) (out []*x509.Certificate) {
	for {
		var b *pem.Block
		if b, data = pem.Decode(data); b == nil {
			return out
		}
		if c, err := x509.ParseCertificate(b.Bytes); err == nil {
			out = append(out, c)
		}
	}
}

// addRoots has the distribution trust what Windows does, beside what Alpine comes with. It tells what
// is new to Alpine.
func addRoots(in io.Reader) (names []string, err error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	usual, err := os.ReadFile(usualRoots)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	seen := map[[32]byte]bool{}
	for _, c := range certificates(usual) {
		seen[sha256.Sum256(c.Raw)] = true
	}
	var added []byte
	for _, c := range certificates(data) {
		if k := sha256.Sum256(c.Raw); !seen[k] {
			seen[k] = true
			names = append(names, c.Subject.String())
			added = append(added, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
		}
	}
	slices.Sort(names)
	if was, err := os.ReadFile(addedRoots); err != nil || string(was) != string(added) {
		if err := files.Replace(addedRoots, added, 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(everyRoot), 0o700); err != nil {
		return nil, err
	}
	return names, files.Replace(everyRoot, append(append(usual, '\n'), added...), 0o644)
}

func (s *Server) setRoots(in io.Reader) error {
	before, _ := os.ReadFile(addedRoots)
	names, err := addRoots(in)
	if err != nil {
		return err
	}
	now, _ := os.ReadFile(addedRoots)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.net.Roots = names
	if string(before) != string(now) {
		s.net.NewRoots = s.Engine.Status().State == Running
		log.Printf("Windows trusts %d certificates Alpine does not know", len(names))
	}
	return nil
}

// rootsUsed is told when a new engine starts: it reads what is there now.
func (s *Server) rootsUsed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.net.NewRoots = false
}

// --- the check -------------------------------------------------------------------------------------

// Checked is the engine's part of the network check.
type Checked struct {
	// The engine's own way out, to the address given.
	Direct outside.Seen `json:"direct"`
	// The name, as dockerd and the containers have it found.
	Names outside.Seen `json:"names"`
	// A web request on the way dockerd's go, with the certificates it trusts.
	Web outside.Seen `json:"web"`
}

// check looks at host, a name; address is ip:port of it, as Windows found it, or empty.
// directly leaves out the rest.
func (s *Server) check(ctx context.Context, host, address string, directly bool) Checked {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var out Checked
	var all sync.WaitGroup
	all.Go(func() {
		if address == "" {
			out.Direct.Error = "Windows found no address"
			return
		}
		out.Direct = outside.Timed(func() error {
			short, cancel := context.WithTimeout(ctx, directTimeout)
			defer cancel()
			c, err := (&net.Dialer{}).DialContext(short, "tcp", address)
			if err == nil {
				c.Close()
			}
			return err
		})
	})
	if directly {
		all.Wait()
		return out
	}
	all.Go(func() {
		out.Names = outside.Timed(func() error {
			_, err := net.DefaultResolver.LookupHost(ctx, host)
			return err
		})
	})
	all.Go(func() {
		var by func(*http.Request) (*url.URL, error)
		if s.gate { // dockerd is told of it only then
			by = http.ProxyURL(&url.URL{Scheme: "http", Host: net.JoinHostPort(channel.Gate, strconv.Itoa(channel.WebPort))})
		}
		out.Web = outside.Look(ctx, host, by, trusted())
	})
	all.Wait()
	return out
}

func trusted() *x509.CertPool {
	pool := x509.NewCertPool()
	for _, f := range []string{usualRoots, addedRoots} {
		b, _ := os.ReadFile(f)
		pool.AppendCertsFromPEM(b)
	}
	return pool
}
