//go:build e2e

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/natsstudio"
	"golang.org/x/crypto/bcrypt"
)

// A real NATS is connected to with nothing typed: its port published or not, on another port, with TLS
// and with a login only a client knows. The helper of an unpublished one goes with the connection.
func TestE2ENATSOpenIn(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	const project = "rihtim-nats-e2e"
	sh := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	sh("network", "create", project)
	a := &App{ctx: t.Context(), contexts: docker.DefaultManager()}
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return cl, nil })
	if err != nil {
		t.Fatal(err)
	}
	a.explorers = m
	t.Cleanup(func() {
		a.natsStudio.Close("")
		m.Shutdown()
		exec.Command("docker", "network", "rm", project).Run()
	})
	run := func(name string, args ...string) string {
		full := project + "-" + name
		t.Cleanup(func() { exec.Command("docker", "rm", "-fv", full).Run() })
		return sh(append([]string{"run", "-d", "--name", full, "--network", project, "--network-alias", name,
			"--label", "com.docker.compose.project=" + project, "--label", "com.docker.compose.service=" + name}, args...)...)
	}
	const image = "nats:2.12-alpine"
	hash, err := bcrypt.GenerateFromPassword([]byte("test"), 4)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"bus"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pair := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
	ids := map[string]string{
		"published":   run("published", "-p", "127.0.0.1::4222", image),
		"unpublished": run("unpublished", image),
		"other port":  run("other", image, "-p", "4555"),
		"login":       run("login", image, "--user", "app", "--pass", string(hash)),
		"tls":         run("tls", "-e", "PAIR="+pair, "--entrypoint", "sh", image, "-c", `echo "$PAIR" > /s.pem; exec nats-server --tls --tlscert=/s.pem --tlskey=/s.pem`),
	}
	helpers := func(id string) string { return sh("ps", "-aq", "--filter", "label=com.rihtim.explorer.target="+id) }
	for name, id := range ids {
		if name == "login" {
			continue
		}
		start := time.Now()
		c, err := a.NATSOpenIn(id, true, natsstudio.Profile{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		t.Logf("%s: %s in %s", name, c.Address, time.Since(start))
		if r, err := a.natsStudio.Run(c.ID, natsstudio.Command{Op: "VARZ"}); err != nil && err.Error() != "unavailable" && err.Error() != "denied" && err.Error() != "timeout" {
			t.Errorf("%s: %v %v", name, r, err)
		}
		if got := helpers(id); (got != "") != (name != "published") {
			t.Errorf("%s: helper %q", name, got)
		}
		a.NATSClose(c.ID)
		for end := time.Now().Add(15 * time.Second); helpers(id) != ""; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: its helper was left", name)
			}
		}
	}

	// Only a hash in its settings: asked for, then let in with what is typed, and with a client's.
	id := ids["login"]
	if _, err := a.NATSOpenIn(id, true, natsstudio.Profile{}); err == nil || err.Error() != "auth" {
		t.Fatal("no login known", err)
	}
	if c, err := a.NATSOpenIn(id, false, natsstudio.Profile{User: "app", Password: "test"}); err != nil {
		t.Error("typed", err)
	} else {
		a.NATSClose(c.ID)
	}
	run("client", "-e", "NATS_URL=nats://app:test@login:4222", "--entrypoint", "sleep", image, "600")
	if _, err := a.NATSOpenIn(id, true, natsstudio.Profile{}); err != nil {
		t.Error("a client's", err)
	}
}
