//go:build e2e

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// within fails instead of hanging the whole run when a call ignores its timeout.
func within(t *testing.T, limit time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() { defer close(done); f() }()
	select {
	case <-done:
		t.Logf("%s: %v", what, time.Since(start).Round(time.Millisecond))
	case <-time.After(limit):
		t.Fatalf("%s still blocked after %v", what, limit)
	}
}

// A real sshd in front of a second, separate Docker engine. The local engine
// runs a Redis with the same name and key, which must never change.
func TestRedisSSHEngineE2E(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	// The app reads known_hosts from the home folder. Keep the CLI's own config.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DOCKER_CONFIG") == "" {
		t.Setenv("DOCKER_CONFIG", filepath.Join(home, ".docker"))
	}
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	known := filepath.Join(home, ".ssh", "known_hosts")
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	const image = "rihtim-test-ssh-engine"
	redisDocker(t, "build", "-q", "-t", image, "testdata/ssh-engine")
	name := "rihtim-ssh-e2e-" + strings.ToLower(rand.Text())
	for _, n := range []string{name, name + "-redis"} {
		t.Cleanup(func() { exec.Command("docker", "rm", "-fv", n).Run() })
	}
	t.Cleanup(func() { exec.Command("docker", "unpause", name).Run() })
	redisDocker(t, "run", "--pull=never", "-d", "--privileged", "--name", name, "-p", "127.0.0.1::22", "-e", "DOCKER_TLS_CERTDIR=", image)
	addr := redisDocker(t, "port", name, "22/tcp")

	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(home, "client_key")
	write(keyFile, string(pem.EncodeToMemory(block)))
	signer, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	redisDocker(t, "exec", name, "sh", "-c", `mkdir -p -m 700 /root/.ssh && echo "$0" >/root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys && /usr/sbin/sshd`, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer))))
	remote := func(args ...string) string {
		t.Helper()
		return redisDocker(t, append([]string{"exec", name, "docker"}, args...)...)
	}
	for try := 0; exec.Command("docker", "exec", name, "docker", "info").Run() != nil; try++ {
		if try == 60 {
			t.Fatal("remote engine did not start", redisDocker(t, "logs", "--tail", "5", name))
		}
		time.Sleep(500 * time.Millisecond)
	}
	archive := filepath.Join(t.TempDir(), "redis.tar")
	redisDocker(t, "save", "-o", archive, "redis:7-alpine")
	redisDocker(t, "cp", archive, name+":/redis.tar")
	remote("load", "-q", "-i", "/redis.tar")
	id := remote("run", "-d", "--name", name+"-redis", "redis:7-alpine")
	redisDocker(t, "run", "--pull=never", "-d", "--name", name+"-redis", "redis:7-alpine")
	time.Sleep(500 * time.Millisecond)
	far := func(args ...string) string {
		t.Helper()
		return remote(append([]string{"exec", id, "redis-cli"}, args...)...)
	}
	near := func(args ...string) string {
		t.Helper()
		return redisDocker(t, append([]string{"exec", name + "-redis", "redis-cli"}, args...)...)
	}
	far("SET", "sample", "remote")
	near("SET", "sample", "local")

	host, port, _ := strings.Cut(addr, ":")
	hostKey := func(kind string) string {
		t.Helper()
		f := strings.Fields(redisDocker(t, "exec", name, "cat", "/etc/ssh/ssh_host_"+kind+"_key.pub"))
		return "[" + host + "]:" + port + " " + f[0] + " " + f[1] + "\n"
	}
	m := docker.NewContextManager(filepath.Join(home, "contexts.json"))
	saved, err := m.Upsert(docker.DockerContext{Name: "remote", Type: docker.ContextSSH, Host: "ssh://root@" + addr, SSHKeyPath: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Switch(saved.ID); err != nil {
		t.Fatal(err)
	}
	a := &App{ctx: context.Background(), contexts: m}
	defer func() { a.mu.Lock(); a.resetRedisLocked(); a.mu.Unlock() }()

	// Nothing may be opened on a host whose key was not verified.
	stranger, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := ssh.NewPublicKey(stranger)
	if err != nil {
		t.Fatal(err)
	}
	for kind, data := range map[string]string{"unknown": "", "changed": "[" + host + "]:" + port + " " + string(ssh.MarshalAuthorizedKey(wrong))} {
		write(known, data)
		if _, err := a.OpenRedisContainer(saved.ID, id); err == nil {
			t.Fatal(kind, "host key accepted")
		}
	}
	// OpenSSH records one key per host at first use. Each kind alone must do.
	for _, kind := range []string{"rsa", "ecdsa", "ed25519"} {
		write(known, hostKey(kind))
		m.ActiveClient().Close()
		if _, err := a.OpenRedisContainer(saved.ID, id); err != nil {
			_, detail := m.ActiveClient().ContainerDetailsAPI(context.Background(), id)
			t.Errorf("only the %s host key is known: %v (%v)", kind, err, detail)
		}
	}
	if t.Failed() {
		write(known, hostKey("rsa")+hostKey("ecdsa")+hostKey("ed25519"))
	}

	key := base64.StdEncoding.EncodeToString([]byte("sample"))
	q := explorer.RedisQuery{Cursor: "0", Key: &key}
	var token string
	open := func(t *testing.T) string {
		t.Helper()
		s, err := a.OpenRedisContainer(saved.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		token = s.Token
		if _, err := a.RedisRead(token, explorer.RedisQuery{Cursor: "0", Pattern: "*"}); err != nil {
			t.Fatal(err)
		}
		p, err := a.RedisRead(token, q)
		if err != nil || p.Ticket == "" {
			t.Fatal("no edit grant", err)
		}
		return p.Ticket
	}
	update := func(v string) explorer.RedisChange {
		return explorer.RedisChange{Action: "update", Key: "sample", Value: v}
	}

	t.Run("edit", func(t *testing.T) {
		ticket := open(t)
		if ok, err := a.changeRedis(token, ticket, update("edited"), func(string) bool { return true }); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if v := far("GET", "sample"); v != "edited" {
			t.Fatal(v)
		}
	})

	t.Run("subscribe", func(t *testing.T) {
		cl := m.ActiveClient()
		target, err := cl.ContainerDetailsAPI(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		events := make(chan string, 4)
		ended := make(chan error, 1)
		go func() {
			ended <- explorer.RedisSubscribe(ctx, cl, target, nil, "news", func(kind, v string) { events <- kind + ":" + v })
		}()
		want := func(s string) {
			t.Helper()
			select {
			case got := <-events:
				if got != s {
					t.Fatalf("got %q, want %q", got, s)
				}
			case <-ctx.Done():
				t.Fatal("timeout waiting for", s)
			}
		}
		want("subscribe:")
		if n, err := explorer.RedisPublish(ctx, cl, target, nil, "news", "hello"); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		want("message:hello")
		cancel()
		within(t, 5*time.Second, "unsubscribe", func() { <-ended })
		for try := 0; ; try++ {
			if strings.HasSuffix(far("PUBSUB", "NUMSUB", "news"), "0") && !strings.Contains(remote("top", id), "SUBSCRIBE") {
				break
			}
			if try == 20 {
				t.Fatal("subscriber left on the remote server")
			}
			time.Sleep(200 * time.Millisecond)
		}
	})

	t.Run("context switch while confirming", func(t *testing.T) {
		ticket := open(t)
		before := far("GET", "sample")
		ok, err := a.changeRedis(token, ticket, update("stale"), func(string) bool {
			if _, err := m.Switch(docker.ContextLocal); err != nil {
				t.Error(err)
			}
			return true
		})
		if ok || !errors.Is(err, errRedisTarget) {
			t.Error(ok, err)
		}
		if _, err := m.Switch(saved.ID); err != nil {
			t.Fatal(err)
		}
		if v := far("GET", "sample"); v != before {
			t.Error("remote changed:", v)
		}
	})

	// A dropped tunnel is reconnected for a new request, but the result shown
	// must match what the server holds.
	t.Run("connection lost while confirming", func(t *testing.T) {
		ticket := open(t)
		before := far("GET", "sample")
		var ok bool
		var err error
		within(t, 20*time.Second, "write after a dropped tunnel", func() {
			ok, err = a.changeRedis(token, ticket, update("reconnected"), func(string) bool {
				if out, err := exec.Command("docker", "exec", name, "pkill", "sshd-session").CombinedOutput(); err != nil {
					t.Errorf("tunnel not dropped: %v %s", err, out)
				}
				return true
			})
		})
		t.Log("result:", ok, err)
		if v := far("GET", "sample"); ok && v != "reconnected" || !ok && !errors.Is(err, explorer.ErrRedisUnknown) && v != before {
			t.Errorf("reported %v %v, server holds %q", ok, err, v)
		}
	})

	// The host stops answering without closing the connection, like a laptop
	// losing its network. Every call has an 8 second limit of its own.
	t.Run("host freezes", func(t *testing.T) {
		ticket := open(t)
		var ok bool
		var err error
		within(t, 14*time.Second, "write to a frozen host", func() {
			ok, err = a.changeRedis(token, ticket, update("frozen"), func(string) bool {
				if out, err := exec.Command("docker", "pause", name).CombinedOutput(); err != nil {
					t.Errorf("pause: %v %s", err, out)
				}
				return true
			})
		})
		if ok || err == nil {
			t.Error("frozen host reported a saved write", ok, err)
		}
		within(t, 14*time.Second, "read from a frozen host", func() {
			if _, err := a.RedisRead(token, q); err == nil {
				t.Error("frozen host answered")
			}
		})
		within(t, 14*time.Second, "connect to a frozen host", func() {
			if _, err := a.OpenRedisContainer(saved.ID, id); err == nil {
				t.Error("frozen host opened")
			}
		})
		redisDocker(t, "unpause", name)
		open(t)
	})
	if v := near("GET", "sample"); v != "local" {
		t.Error("local engine's Redis changed:", v)
	}
}
