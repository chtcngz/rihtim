package docker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// A real OpenSSH server in front of the real engine. It has the usual three host keys, and known_hosts
// only one of them, as OpenSSH writes it on the first visit.
func TestE2ESSHContext(t *testing.T) {
	engine := NewClient(DockerContext{ID: ContextLocal, Type: ContextLocal})
	defer engine.Close()
	sock, isUnix := strings.CutPrefix(engine.EffectiveHost(), "unix://")
	var local struct{ ID string }
	if !isUnix || engine.DoJSON(context.Background(), http.MethodGet, "/info", nil, &local) != nil {
		t.Skip("no Docker engine on a socket")
	}
	sshd := "/usr/sbin/sshd" // it insists on an absolute path
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("no OpenSSH server")
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if me.Uid == "0" {
		if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
			t.Fatal(err)
		}
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, freeze := freezable(t, l.Addr().String())

	dir := t.TempDir()
	cfg := fmt.Sprintf("PidFile none\nStrictModes no\nUsePAM no\nPermitRootLogin prohibit-password\nPasswordAuthentication no\nAuthorizedKeysFile %s\n",
		filepath.Join(dir, "authorized_keys"))
	hostKeys := map[string]ssh.PublicKey{}
	for _, kind := range []string{"rsa", "ecdsa", "ed25519"} {
		file := filepath.Join(dir, "host_"+kind)
		if out, err := exec.Command("ssh-keygen", "-q", "-t", kind, "-N", "", "-f", file).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, out)
		}
		data, err := os.ReadFile(file + ".pub")
		if err != nil {
			t.Fatal(err)
		}
		if hostKeys[kind], _, _, _, err = ssh.ParseAuthorizedKey(data); err != nil {
			t.Fatal(err)
		}
		cfg += "HostKey " + file + "\n"
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "client_key")
	for file, data := range map[string][]byte{
		filepath.Join(dir, "sshd_config"):     []byte(cfg),
		filepath.Join(dir, "authorized_keys"): ssh.MarshalAuthorizedKey(allowed),
		keyFile:                               pem.EncodeToMemory(block),
	} {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(dir, "sshd.log")
	// One sshd for each connection, on a port the test never lets go of: a port given back for sshd to
	// listen on may be another test's by then.
	life, end := context.WithCancel(context.Background())
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			serving.Go(func() {
				defer c.Close()
				f, err := c.(*net.TCPConn).File()
				if err != nil {
					t.Error(err)
					return
				}
				defer f.Close()
				cmd := exec.CommandContext(life, sshd, "-i", "-E", log, "-f", filepath.Join(dir, "sshd_config"))
				cmd.Stdin, cmd.Stdout = f, f
				_ = cmd.Run() // it fails where the client leaves, as with a key mismatch
			})
		}
	})
	t.Cleanup(func() {
		l.Close()
		end()
		serving.Wait()
		if t.Failed() {
			data, _ := os.ReadFile(log)
			t.Logf("sshd: %s", data)
		}
	})

	remote := func(t *testing.T, known ...ssh.PublicKey) *Client {
		c := sshHome(t, addr, known...)
		c.cfg.SSHUser, c.cfg.SSHKeyPath, c.cfg.RemoteSocket = me.Username, keyFile, sock
		return c
	}
	engineID := func(c *Client, limit time.Duration) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		var info struct{ ID string }
		err := c.DoJSON(ctx, http.MethodGet, "/info", nil, &info)
		return info.ID, err
	}
	for kind, k := range hostKeys {
		t.Run("only the "+kind+" key is known", func(t *testing.T) {
			if id, err := engineID(remote(t, k), 10*time.Second); err != nil || id != local.ID {
				t.Fatalf("engine %q, %v; want %q", id, err, local.ID)
			}
		})
	}
	t.Run("the docker command and ports of the server", func(t *testing.T) {
		c := remote(t, hostKeys["ed25519"])
		cmd := func(in string, args ...string) string {
			t.Helper()
			run := exec.Command("docker", args...)
			run.Env = append(os.Environ(), c.CLIEnv()...)
			run.Stdin = strings.NewReader(in)
			out, err := run.CombinedOutput()
			if err != nil {
				t.Fatalf("docker %v: %v %s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		if id := cmd("", "info", "-f", "{{.ID}}"); id != local.ID {
			t.Fatalf("engine %q, want %q", id, local.ID)
		}
		// Bigger than what one packet holds, and its end has to arrive too.
		big := strings.Repeat("0123456789abcdef\n", 1<<16)
		if out := cmd("FROM scratch\n"+strings.Repeat("# a comment\n", 1<<14)+"LABEL rihtim.test=1\n", "build", "-q", "-"); !strings.HasPrefix(out, "sha256:") {
			t.Fatalf("build said %q", out)
		}
		there, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer there.Close()
		go func() {
			for {
				in, err := there.Accept()
				if err != nil {
					return
				}
				go func() { _, _ = io.Copy(in, in); in.Close() }()
			}
		}()
		port, err := c.Forward(0, there.Addr().String())
		if err != nil || !c.Forwards(port) {
			t.Fatal(port, err)
		}
		if again, err := c.Forward(port, there.Addr().String()); err != nil || again != port {
			t.Fatal(again, err)
		}
		at := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		out, err := net.Dial("tcp", at)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		go func() { _, _ = io.WriteString(out, big); _ = out.(*net.TCPConn).CloseWrite() }()
		if back, err := io.ReadAll(out); err != nil || string(back) != big {
			t.Fatalf("%d of %d came back, %v", len(back), len(big), err)
		}
		c.Unforward(port)
		if conn, err := net.Dial("tcp", at); err == nil {
			conn.Close()
			t.Fatal("the port still answers")
		}
	})
	t.Run("another host's key", func(t *testing.T) {
		if _, err := engineID(remote(t, allowed), 10*time.Second); err == nil || !strings.Contains(err.Error(), "key mismatch") {
			t.Fatalf("err = %v, want a key mismatch", err)
		}
	})
	t.Run("the network goes silent and comes back", func(t *testing.T) {
		c := remote(t, hostKeys["ed25519"])
		if _, err := engineID(c, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		freeze()
		start := time.Now()
		if _, err := engineID(c, time.Second); err == nil {
			t.Fatal("answered through a silent network")
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("waited %v, the limit was 1s", d)
		}
		for start := time.Now(); ; {
			id, err := engineID(c, time.Second)
			if err == nil && id == local.ID {
				break
			}
			if time.Since(start) > 15*time.Second {
				t.Fatal("not reconnected: ", err)
			}
		}
	})
}
