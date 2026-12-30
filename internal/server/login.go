// Package server is another computer that workspaces run on, reached by SSH: logging in to it, and
// looking whether it has what Rıhtım needs. Nothing of Rıhtım is installed there.
package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/files"
)

// Login is how a server is reached. The password is only ever in memory.
type Login struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"` // 0: 22
	User     string `json:"user"`
	Password string `json:"password"`
	// The fingerprint the person said yes to, of a server seen for the first time.
	Trust string `json:"trust"`
}

// Addr is the server's host and port.
func (l Login) Addr() string {
	port := l.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(strings.Trim(strings.TrimSpace(l.Host), "[]"), strconv.Itoa(port))
}

func (l Login) user() string { return strings.TrimSpace(l.User) }

// Why a login did not come about.
const (
	Unreachable = "unreachable" // no answer at the address
	NotSSH      = "notssh"      // something else answers there
	NewHost     = "newhost"     // seen for the first time: the person is asked before the password goes out
	ChangedHost = "changedhost" // not the server known_hosts has at this address
	Refused     = "refused"     // user name, password or key
	NoName      = "noname"      // nobody knows the name
	Closed      = "closed"      // the computer answers, and nothing listens on the port
	NoPassword  = "nopassword"  // the server takes keys only
	Expired     = "expired"     // the password has to be changed first
)

// Error is a login that did not come about.
type Error struct {
	Why         string
	Fingerprint string // NewHost, ChangedHost
	Key         string // NoPassword: this computer's key, for the server's list
	Err         error
}

func (e *Error) Error() string { return e.Why + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

const loginTimeout = 15 * time.Second

// Conn is an open login.
type Conn struct {
	*ssh.Client
	// Key: it came about with a key, so it does without the password.
	Key bool
}

// Dial logs in: with a key when one is taken, else with the password.
func Dial(ctx context.Context, l Login) (*Conn, error) {
	keys, _ := docker.SSHKeys("") // none is no fault: there is the password
	if len(keys) > 0 {
		c, err := dial(ctx, l, keys)
		if err == nil {
			return &Conn{c, true}, nil
		}
		var e *Error
		if l.Password == "" || !errors.As(err, &e) || e.Why != Refused {
			return nil, err
		}
	}
	asked := false
	c, err := dial(ctx, l, []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) { asked = true; return l.Password, nil }),
		// The same password where the server asks for it as a question (PAM).
		ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
			asked = asked || len(questions) > 0
			answers := make([]string, len(questions))
			for i := range questions {
				if !echos[i] {
					answers[i] = l.Password
				}
			}
			return answers, nil
		})})
	if e := (*Error)(nil); errors.As(err, &e) && e.Why == Refused && !asked {
		e.Why = NoPassword
		if key, err := ownKey(); err == nil {
			e.Key = strings.TrimSpace(string(authorized(key)))
		}
	}
	if err != nil {
		return nil, err
	}
	return &Conn{c, false}, nil
}

func dial(ctx context.Context, l Login, auth []ssh.AuthMethod) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	addr := l.Addr()
	known, err := knownHosts()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		e := &Error{Why: Unreachable, Err: err}
		var name *net.DNSError
		switch {
		case errors.As(err, &name):
			e.Why = NoName
		case refusedPort(err):
			e.Why = Closed
		}
		return nil, e
	}
	var host *Error
	authing := false
	check := func(name string, remote net.Addr, key ssh.PublicKey) error {
		err := known(name, remote, key)
		var ke *knownhosts.KeyError
		switch {
		case err == nil:
		case errors.As(err, &ke) && len(ke.Want) == 0:
			print := ssh.FingerprintSHA256(key)
			if l.Trust != print {
				host = &Error{Why: NewHost, Fingerprint: print, Err: err}
				return err
			}
			if err := remember(name, key); err != nil {
				return err
			}
		default:
			print := ssh.FingerprintSHA256(key)
			if ke == nil || l.Trust != print { // a key that was withdrawn is never taken
				host = &Error{Why: ChangedHost, Fingerprint: print, Err: err}
				return err
			}
			// The person said that the server was set up anew: its old keys are forgotten.
			if err := errors.Join(forget(ke.Want), remember(name, key)); err != nil {
				return err
			}
		}
		authing = true
		return nil
	}
	cfg := &ssh.ClientConfig{User: l.user(), Auth: auth, HostKeyCallback: check,
		HostKeyAlgorithms: docker.SSHHostKeyAlgorithms(known, addr, raw.RemoteAddr())}
	if cfg.HostKeyAlgorithms == nil { // a new server: the key that ssh would ask about too
		algos := ssh.SupportedAlgorithms().HostKeys
		cfg.HostKeyAlgorithms = append([]string{ssh.KeyAlgoED25519}, slices.DeleteFunc(algos, func(a string) bool { return a == ssh.KeyAlgoED25519 })...)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if !stop() {
		if err == nil {
			_ = conn.Close()
		}
		err = ctx.Err()
	}
	switch {
	case err == nil:
		return ssh.NewClient(conn, chans, reqs), nil
	case host != nil:
		err = host
	case ctx.Err() != nil:
		err = &Error{Why: Unreachable, Err: ctx.Err()}
	case authing:
		err = &Error{Why: Refused, Err: err}
	default:
		err = &Error{Why: NotSSH, Err: err}
	}
	_ = raw.Close()
	return nil, err
}

func sshFolder() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".ssh")
	return dir, os.MkdirAll(dir, 0o700)
}

func knownHosts() (ssh.HostKeyCallback, error) {
	dir, err := sshFolder()
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "known_hosts")
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return knownhosts.New()
	}
	return knownhosts.New(file)
}

// forget takes lines out of known_hosts, which is kept beside as known_hosts.old, as ssh-keygen -R does.
func forget(lines []knownhosts.KnownKey) error {
	byFile := map[string]map[int]bool{}
	for _, k := range lines {
		if byFile[k.Filename] == nil {
			byFile[k.Filename] = map[int]bool{}
		}
		byFile[k.Filename][k.Line] = true
	}
	for file, drop := range byFile {
		old, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file+".old", old, 0o600); err != nil {
			return err
		}
		var kept strings.Builder
		n := 0
		for line := range strings.Lines(string(old)) {
			if n++; !drop[n] {
				kept.WriteString(line)
			}
		}
		if err := files.Replace(file, []byte(kept.String()), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// remember writes the server's key where the ssh command looks for it too.
func remember(name string, key ssh.PublicKey) error {
	dir, err := sshFolder()
	if err != nil {
		return err
	}
	return appendLine(filepath.Join(dir, "known_hosts"), knownhosts.Line([]string{knownhosts.Normalize(name)}, key))
}

// appendLine adds a line to a file, whose last line may lack its end.
func appendLine(file, line string) error {
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		line = "\n" + line
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	return errors.Join(err, f.Close())
}

// run gives a script to a plain shell there, whatever the person's own shell is, and returns what it
// writes.
func (c *Conn) run(ctx context.Context, script string) (string, error) {
	s, err := c.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer stop()
	var out, bad bytes.Buffer
	s.Stdin, s.Stdout, s.Stderr = strings.NewReader(script), &out, &bad
	if err := s.Run("sh -s"); err != nil {
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		return out.String(), fmt.Errorf("%w %s", err, strings.TrimSpace(bad.String()))
	}
	return out.String(), nil
}

// ErrPassphrase: the person's key can only be used with its passphrase.
var ErrPassphrase = errors.New("the SSH key of this computer has a passphrase")

// ownKey is this computer's usual SSH key, made when there is none: the ssh command of the docker CLI
// finds it by itself.
func ownKey() (ssh.PublicKey, error) {
	dir, err := sshFolder()
	if err != nil {
		return nil, err
	}
	var locked error
	for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		s, err := ssh.ParsePrivateKey(data)
		if err == nil {
			return s.PublicKey(), nil
		}
		locked = err
		var need *ssh.PassphraseMissingError
		if errors.As(err, &need) {
			locked = ErrPassphrase
		}
	}
	if locked != nil {
		return nil, locked
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(key, "rihtim")
	if err != nil {
		return nil, err
	}
	out, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	// O_EXCL: a key that is there is never written over.
	f, err := os.OpenFile(filepath.Join(dir, "id_ed25519"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(f, bytes.NewReader(pem.EncodeToMemory(block)))
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	return out, os.WriteFile(filepath.Join(dir, "id_ed25519.pub"), authorized(out), 0o644)
}

func authorized(k ssh.PublicKey) []byte {
	return []byte(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " rihtim\n")
}

// AllowKey logs in with the password once and lets this computer's key in from then on.
func AllowKey(ctx context.Context, l Login) error {
	c, err := Dial(ctx, l)
	if err != nil {
		return err
	}
	defer c.Close()
	if c.Key {
		return nil
	}
	key, err := ownKey()
	if err != nil {
		return err
	}
	// The key is base64: nothing in it means anything to the shell.
	line := strings.TrimSpace(string(authorized(key)))
	bare := strings.TrimSuffix(line, " rihtim")
	if _, err := c.run(ctx, `set -e
umask 077
mkdir -p "$HOME/.ssh"
f="$HOME/.ssh/authorized_keys"
touch "$f"
if ! grep -qF '`+bare+`' "$f"; then
  [ -z "$(tail -c1 "$f")" ] || echo >> "$f"
  echo '`+line+`' >> "$f"
fi
`); err != nil {
		return err
	}
	l.Password = ""
	again, err := Dial(ctx, l)
	if err != nil {
		return fmt.Errorf("the key was added, but the server does not take it: %w", err)
	}
	return again.Close()
}
