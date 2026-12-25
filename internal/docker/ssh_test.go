package docker

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func sshSigner(t testing.TB, key crypto.Signer) ssh.Signer {
	t.Helper()
	s, err := ssh.NewSignerFromSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// sshServer accepts any key and hands each socket channel to handle.
func sshServer(t testing.TB, keys []ssh.Signer, handle func(ssh.NewChannel)) (string, *atomic.Int32) {
	t.Helper()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	for _, k := range keys {
		cfg.AddHostKey(k)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var logins atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				logins.Add(1)
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					go handle(ch)
				}
			}()
		}
	}()
	return l.Addr().String(), &logins
}

// freezable forwards to addr. freeze stops the traffic of the connections open
// at that moment without closing them; later ones work.
func freezable(t testing.TB, addr string) (string, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var frozen atomic.Pointer[chan struct{}]
	first := make(chan struct{})
	frozen.Store(&first)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", addr)
			if err != nil {
				c.Close()
				continue
			}
			state := *frozen.Load()
			pipe := func(dst, src net.Conn) {
				b := make([]byte, 32<<10)
				for {
					n, err := src.Read(b)
					select {
					case <-state:
						<-stop
						err = net.ErrClosed
					default:
					}
					if err == nil {
						_, err = dst.Write(b[:n])
					}
					if err != nil {
						dst.Close()
						src.Close()
						return
					}
				}
			}
			go pipe(up, c)
			go pipe(c, up)
		}
	}()
	return l.Addr().String(), func() {
		next := make(chan struct{})
		close(*frozen.Swap(&next))
	}
}

func echo(n ssh.NewChannel) {
	ch, reqs, err := n.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	io.Copy(ch, ch)
	ch.Close()
}

// sshHome isolates the test from the developer's own keys and known hosts.
func sshHome(t testing.TB, addr string, known ...ssh.PublicKey) *Client {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	lines := ""
	for _, k := range known {
		lines += knownhosts.Line([]string{knownhosts.Normalize(addr)}, k) + "\n"
	}
	for name, data := range map[string][]byte{"id_ed25519": pem.EncodeToMemory(block), "known_hosts": []byte(lines)} {
		if err := os.WriteFile(filepath.Join(home, ".ssh", name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := NewClient(DockerContext{ID: "s", Name: "s", Type: ContextSSH, Host: "ssh://root@" + addr})
	t.Cleanup(func() { c.Close() })
	return c
}

// OpenSSH stores the one key it saw first, often ed25519 only, while servers
// offer several. The known key must be asked for, and no other accepted.
func TestSSHUsesTheKnownHostKey(t *testing.T) {
	r, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, d, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, stranger, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := []ssh.Signer{sshSigner(t, r), sshSigner(t, e), sshSigner(t, d)}
	addr, logins := sshServer(t, keys, echo)
	cases := map[string]struct {
		known []ssh.PublicKey
		ok    bool
	}{
		"rsa":     {[]ssh.PublicKey{keys[0].PublicKey()}, true},
		"ecdsa":   {[]ssh.PublicKey{keys[1].PublicKey()}, true},
		"ed25519": {[]ssh.PublicKey{keys[2].PublicKey()}, true},
		"all":     {[]ssh.PublicKey{keys[0].PublicKey(), keys[1].PublicKey(), keys[2].PublicKey()}, true},
		"changed": {[]ssh.PublicKey{sshSigner(t, stranger).PublicKey()}, false},
		"unknown": {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := sshHome(t, addr, tc.known...)
			logins.Store(0)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			conn, err := c.Dial(ctx)
			if err == nil {
				conn.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want success %v", err, tc.ok)
			}
			if !tc.ok && logins.Load() != 0 {
				t.Fatal("logged in to an unverified host")
			}
		})
	}
}

// A lost network leaves the connection open but silent. Nothing may wait for
// it past the caller's deadline, or the window using it never recovers.
func TestSSHSilentHost(t *testing.T) {
	_, d, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	host := sshSigner(t, d)
	returns := func(t *testing.T, what string, f func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); f() }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal(what, "still blocked")
		}
	}
	dial := func(t *testing.T, c *Client) {
		t.Helper()
		returns(t, "dial", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			if conn, err := c.Dial(ctx); err == nil {
				conn.Close()
				t.Error("silent host connected")
			}
		})
	}
	t.Run("handshake", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		c := sshHome(t, l.Addr().String(), host.PublicKey())
		dial(t, c)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := c.Dial(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the time limit named", err)
		}
	})
	t.Run("opening the socket", func(t *testing.T) {
		addr, logins := sshServer(t, []ssh.Signer{host}, echo)
		addr, freeze := freezable(t, addr)
		c := sshHome(t, addr, host.PublicKey())
		conn, err := c.Dial(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		freeze()
		dial(t, c)
		// The dead connection is noticed and replaced without a restart. The wait is for it to be dropped,
		// not for a hurried dial to get through: on a busy computer those are cut off while they log in,
		// and each counts as a login.
		for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
			c.sshMu.Lock()
			dropped := c.sshClient == nil
			c.sshMu.Unlock()
			if dropped {
				break
			}
			if time.Since(start) > 3*sshProbe {
				t.Fatal("dead connection kept")
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*sshProbe)
		defer cancel()
		again, err := c.Dial(ctx)
		if err != nil {
			t.Fatal("not reconnected: ", err)
		}
		again.Close()
		if n := logins.Load(); n != 2 {
			t.Fatalf("%d logins, want a new connection", n)
		}
	})
	// Without a caller giving up, as the HTTP transport's dials: the one waiting
	// is the one to notice, and it gets its stream on a new connection.
	t.Run("opening the socket, no hurry", func(t *testing.T) {
		addr, _ := sshServer(t, []ssh.Signer{host}, echo)
		addr, freeze := freezable(t, addr)
		c := sshHome(t, addr, host.PublicKey())
		conn, err := c.Dial(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		freeze()
		ctx, cancel := context.WithTimeout(context.Background(), 3*sshProbe)
		defer cancel()
		again, err := c.Dial(ctx)
		if err != nil {
			t.Fatal("not reconnected: ", err)
		}
		again.Close()
	})
	t.Run("closing while reading", func(t *testing.T) {
		addr, _ := sshServer(t, []ssh.Signer{host}, echo)
		addr, freeze := freezable(t, addr)
		c := sshHome(t, addr, host.PublicKey())
		conn, err := c.Dial(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		freeze()
		time.AfterFunc(100*time.Millisecond, func() { conn.Close() })
		returns(t, "read", func() {
			if _, err := conn.Read(make([]byte, 1)); err == nil {
				t.Error("read from a closed connection")
			}
		})
	})
	t.Run("end of stream", func(t *testing.T) {
		addr, _ := sshServer(t, []ssh.Signer{host}, func(n ssh.NewChannel) {
			if ch, reqs, err := n.Accept(); err == nil {
				go ssh.DiscardRequests(reqs)
				io.WriteString(ch, "last words")
				ch.Close()
			}
		})
		conn, err := sshHome(t, addr, host.PublicKey()).Dial(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if b, err := io.ReadAll(conn); err != nil || string(b) != "last words" {
			t.Fatalf("%q %v", b, err)
		}
	})
	// One caller giving up must not cut the streams other windows have open.
	t.Run("cancel keeps other streams", func(t *testing.T) {
		var silent atomic.Bool
		addr, _ := sshServer(t, []ssh.Signer{host}, func(n ssh.NewChannel) {
			if !silent.Load() {
				echo(n)
			}
		})
		c := sshHome(t, addr, host.PublicKey())
		other, err := c.Dial(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		silent.Store(true)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		returns(t, "cancelled dial", func() {
			if _, err := c.Dial(ctx); err == nil {
				t.Error("connected")
			}
		})
		time.Sleep(sshProbe + 500*time.Millisecond)
		returns(t, "other stream", func() {
			b := make([]byte, 4)
			if _, err := io.WriteString(other, "ping"); err != nil {
				t.Error(err)
			} else if _, err := io.ReadFull(other, b); err != nil || string(b) != "ping" {
				t.Error(string(b), err)
			}
		})
	})
}

// A screen asks for many things at once. They share one login.
func TestSSHOneLogin(t *testing.T) {
	_, d, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	host := sshSigner(t, d)
	addr, logins := sshServer(t, []ssh.Signer{host}, echo)
	c := sshHome(t, addr, host.PublicKey())
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			conn, err := c.Dial(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			conn.Close()
		})
	}
	wg.Wait()
	if n := logins.Load(); n != 1 {
		t.Fatalf("%d logins, want 1", n)
	}
}

// The throughput of a stream (logs, a file copied out of a container) and the
// cost of opening one, on a connection already made.
func BenchmarkSSH(b *testing.B) {
	_, d, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	host := sshSigner(b, d)
	b.Run("open", func(b *testing.B) {
		addr, _ := sshServer(b, []ssh.Signer{host}, echo)
		c := sshHome(b, addr, host.PublicKey())
		for b.Loop() {
			conn, err := c.Dial(context.Background())
			if err != nil {
				b.Fatal(err)
			}
			conn.Close()
		}
	})
	b.Run("read", func(b *testing.B) {
		addr, _ := sshServer(b, []ssh.Signer{host}, func(n ssh.NewChannel) {
			if ch, reqs, err := n.Accept(); err == nil {
				go ssh.DiscardRequests(reqs)
				for chunk := make([]byte, 32<<10); err == nil; {
					_, err = ch.Write(chunk)
				}
			}
		})
		conn, err := sshHome(b, addr, host.PublicKey()).Dial(context.Background())
		if err != nil {
			b.Fatal(err)
		}
		defer conn.Close()
		buf := make([]byte, 1<<20)
		b.SetBytes(int64(len(buf)))
		for b.Loop() {
			if _, err := io.ReadFull(conn, buf); err != nil {
				b.Fatal(err)
			}
		}
	})
}
