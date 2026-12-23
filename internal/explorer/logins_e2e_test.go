package explorer_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// Real servers with a login: the workspace's is found and works on the Redis, and the NATS server's
// configuration is read from its container.
func TestE2ELoginsOfTheWorkspace(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	const project = "rihtim-logins-e2e"
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	clean := func() {
		for _, n := range []string{"redis", "locked", "nats", "app"} {
			exec.Command("docker", "rm", "-f", project+"-"+n).Run()
		}
	}
	clean()
	t.Cleanup(clean)
	dir := t.TempDir()
	conf, secret := filepath.Join(dir, "n.conf"), filepath.Join(dir, "pw")
	os.WriteFile(conf, []byte("authorization { users = [ {user: app, password: $NPW} ] }"), 0o644)
	os.WriteFile(secret, []byte("s3cret\n"), 0o644)
	start := func(name string, args ...string) {
		run(append([]string{"create", "--name", project + "-" + name, "--label", "com.docker.compose.project=" + project,
			"--label", "com.docker.compose.service=" + name}, args...)...)
	}
	start("redis", "redis:7-alpine", "sh", "-c", `exec redis-server --requirepass "$(cat /run/pw)"`)
	run("cp", secret, project+"-redis:/run/pw")
	start("locked", "redis:7-alpine", "redis-server", "--requirepass", "x")
	start("nats", "-e", "NPW=n4ts", "nats:2-alpine", "-c", "/etc/n.conf")
	run("cp", conf, project+"-nats:/etc/n.conf")
	start("app", "-e", "URL=redis://:wrong@redis:6379", "redis:7-alpine", "sleep", "300")
	run("start", project+"-redis", project+"-locked", project+"-nats", project+"-app")
	time.Sleep(time.Second)

	target := func(name string) explorer.Target {
		d, err := cl.ContainerDetailsAPI(t.Context(), run("inspect", "-f", "{{.Id}}", project+"-"+name))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	redis := target("redis")
	auth, err := explorer.FindRedisLogin(t.Context(), cl, redis)
	if err != nil || auth == nil || auth.Password != "s3cret" {
		t.Fatalf("redis: %v %v", auth != nil, err)
	}
	redis.Auth = auth
	if _, err := explorer.ReadRedis(t.Context(), cl, redis, explorer.RedisQuery{Cursor: "0", Pattern: "*"}); err != nil {
		t.Errorf("read: %v", err)
	}
	// The configuration no one wrote down: changed while it runs.
	run("exec", "-e", "REDISCLI_AUTH=x", project+"-locked", "redis-cli", "config", "set", "requirepass", "changed")
	locked := target("locked")
	if _, err := explorer.FindRedisLogin(t.Context(), cl, locked); err != explorer.ErrRedisLogin {
		t.Errorf("locked: %v", err)
	}
	if err := explorer.CheckRedisLogin(t.Context(), cl, locked, docker.ServiceLogin{Password: "changed"}); err != nil {
		t.Errorf("typed: %v", err)
	}
	if err := explorer.CheckRedisLogin(t.Context(), cl, locked, docker.ServiceLogin{Password: "no"}); err != explorer.ErrRedisLogin {
		t.Errorf("typed wrong: %v", err)
	}
	logins := explorer.LoadWorkspace(t.Context(), cl, target("nats")).NATSLogins()
	if len(logins) != 1 || logins[0].User != "app" || logins[0].Password != "n4ts" {
		t.Errorf("nats: %d logins", len(logins))
	}
}
