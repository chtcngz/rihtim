package spring

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// An app whose port is not published, on 127.0.0.1 of its container alone.
const fakeApp = `handle() {
  read -r method path rest
  while read -r line && [ ${#line} -gt 1 ]; do :; done # what is left unread resets the connection, and the answer with it
  body='{"loggers":{"ROOT":{"configuredLevel":"INFO","effectiveLevel":"INFO"}}}'
  case "$path" in */loggers/ROOT) body='{"configuredLevel":"INFO","effectiveLevel":"INFO"}';; esac
  printf 'HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s' "${#body}" "$body"
}
[ "$1" = one ] && { handle; exit; }
exec nc -lk -s 127.0.0.1 -p 18900 -e sh /app.sh one`

func TestE2EContainer(t *testing.T) {
	const image, name = "alpine:3.22", "rihtim-spring-e2e"
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	if exec.Command("docker", "image", "inspect", image).Run() != nil {
		if out, err := exec.Command("docker", "pull", image).CombinedOutput(); err != nil {
			t.Skipf("cannot pull %s: %s", image, out)
		}
	}
	sh := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	dir := t.TempDir()
	build := exec.Command("go", "run", "./tools/relayimage", dir)
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	_, relay, _ := strings.Cut(sh("docker", "load", "-i", filepath.Join(dir, "relay.tar.gz")), "Loaded image: ")
	_ = exec.Command("docker", "rm", "-f", name).Run()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	id := sh("docker", "run", "-d", "--init", "--name", name, "-e", "APP="+fakeApp, image, "sh", "-c", `echo "$APP" > /app.sh; exec sh /app.sh`)

	var m Manager
	t.Cleanup(m.Close)
	way := func() Way {
		return &Container{ID: id, Image: func(context.Context) (string, error) { return relay, nil }}
	}
	var v View
	for range 20 {
		var err error
		if v, err = m.Look(t.Context(), Target{Key: "k", ID: id}, way); err != nil {
			t.Fatal(err)
		}
		if v.State != Starting {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if v.State != Ready || v.Port != 18900 || len(v.Loggers) != 1 {
		t.Fatalf("%+v", v)
	}
	m.Close()
	left := "?"
	for range 25 { // the transport closes a connection after its answer is read
		if left = sh("docker", "ps", "-aq", "--filter", "label=rihtim.helper=spring", "--filter", "ancestor="+relay); left == "" {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("a helper is left:", left)
}
