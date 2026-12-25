package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nkeys"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/natsstudio"
)

// A real NATS that takes only JWTs, with its .creds files in the project's folder: the one of its own
// account is found and used, the system account's and another server's are left to the developer.
func TestNATSCredsOfTheProject(t *testing.T) {
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil || exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	if out, _ := exec.Command("docker", "info", "--format", "{{.OSType}}").Output(); strings.TrimSpace(string(out)) != "linux" {
		t.Skip("the engine runs no Linux containers")
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v %s", args, err, out)
		}
		return string(out)
	}
	pair := func(create func() (nkeys.KeyPair, error)) (nkeys.KeyPair, string) {
		t.Helper()
		k, err := create()
		if err != nil {
			t.Fatal(err)
		}
		pub, err := k.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		return k, pub
	}
	sign := func(by nkeys.KeyPair, issuer, sub, name string, claims map[string]any) string {
		t.Helper()
		claims["version"] = 2
		body, _ := json.Marshal(map[string]any{"jti": name, "iat": time.Now().Unix(), "iss": issuer, "sub": sub, "name": name, "nats": claims})
		enc := base64.RawURLEncoding
		head := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ed25519-nkey"}`)) + "." + enc.EncodeToString(body)
		sig, err := by.Sign([]byte(head))
		if err != nil {
			t.Fatal(err)
		}
		return head + "." + enc.EncodeToString(sig)
	}
	dir := t.TempDir()
	op, opPub := pair(nkeys.CreateOperator)
	accountJWT := func(name string) (nkeys.KeyPair, string, string) {
		k, pub := pair(nkeys.CreateAccount)
		limits := map[string]any{"subs": -1, "data": -1, "payload": -1, "imports": -1, "exports": -1, "wildcards": true, "conn": -1, "leaf": -1}
		return k, pub, sign(op, opPub, pub, name, map[string]any{"type": "account", "limits": limits})
	}
	creds := func(file string, by nkeys.KeyPair, issuer string) {
		t.Helper()
		k, pub := pair(nkeys.CreateUser)
		seed, err := k.Seed()
		if err != nil {
			t.Fatal(err)
		}
		token := sign(by, issuer, pub, file, map[string]any{"type": "user", "pub": map[string]any{}, "sub": map[string]any{}, "subs": -1, "data": -1, "payload": -1})
		text := fmt.Sprintf("-----BEGIN NATS USER JWT-----\n%s\n------END NATS USER JWT------\n\n-----BEGIN USER NKEY SEED-----\n%s\n------END USER NKEY SEED------\n", token, seed)
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sys, sysPub, sysJWT := accountJWT("SYS")
	app, appPub, appJWT := accountJWT("APP")
	other, otherPub, _ := accountJWT("OTHER")
	creds("a-other.creds", other, otherPub)
	creds("b-sys.creds", sys, sysPub)
	conf := fmt.Sprintf("operator: %s\nsystem_account: %s\nresolver: MEMORY\nresolver_preload: {\n %s: %s\n %s: %s\n}\n",
		sign(op, opPub, opPub, "op", map[string]any{"type": "operator"}), sysPub, sysPub, sysJWT, appPub, appJWT)
	out, err := exec.Command("docker", "run", "-d", "-p", "127.0.0.1::4222", "-e", "CONF="+conf, "--entrypoint", "sh",
		"--label", "com.docker.compose.project=rihtim-creds-test", "--label", "com.docker.compose.project.working_dir="+dir,
		"nats:2.11-alpine", "-c", `echo "$CONF" > /n.conf; exec nats-server -c /n.conf`).Output()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() { exec.Command("docker", "rm", "-fv", id).Run() })

	a := &App{ctx: t.Context(), contexts: docker.DefaultManager()}
	t.Cleanup(func() { a.natsStudio.Close("") })
	open := func(found bool, p natsstudio.Profile) (natsstudio.Connection, error) {
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) { // the server starting
			c, err := a.NATSOpenIn(id, found, p)
			if err == nil || err.Error() != "connection" || time.Now().After(end) {
				return c, err
			}
		}
	}
	if _, err := open(true, natsstudio.Profile{}); err == nil || err.Error() != "auth" {
		t.Fatal("a file that is not known to be the application's was used", err)
	}
	if list := a.NATSCredsFiles(id); len(list) != 2 || list[0].Name != "a-other.creds" && !list[0].System || list[0].Known == list[1].Known {
		t.Fatalf("to choose from: %v", list)
	}
	if c, err := open(false, natsstudio.Profile{Creds: filepath.Join(dir, "b-sys.creds")}); err != nil || c.Account != sysPub {
		t.Fatal("the file chosen", c.Account, err)
	}

	// Not in the folder, but in another container of the project, which has no shell or runs no more.
	own, err := os.CreateTemp(t.TempDir(), "*.creds")
	if err != nil {
		t.Fatal(err)
	}
	own.Close()
	creds("c-app.creds", app, appPub)
	if err := os.Rename(filepath.Join(dir, "c-app.creds"), own.Name()); err != nil {
		t.Fatal(err)
	}
	// Refused logins of the tries before are not of this file.
	for _, at := range []string{"/srv/keys/app.creds", "/run/secrets/app.creds"} {
		peer := strings.TrimSpace(run("create", "--label", "com.docker.compose.project=rihtim-creds-test", "nats:2.11-alpine", "sleep", "60"))
		t.Cleanup(func() { exec.Command("docker", "rm", "-fv", peer).Run() })
		tree := t.TempDir()
		if err := os.MkdirAll(filepath.Join(tree, filepath.Dir(at)), 0o755); err != nil {
			t.Fatal(err)
		}
		text, err := os.ReadFile(own.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tree, at), text, 0o600); err != nil {
			t.Fatal(err)
		}
		run("cp", tree+"/.", peer+":/")
		if strings.HasPrefix(at, "/srv") {
			run("start", peer) // it is looked through; the stopped one only where such files usually are
		}
		if c, err := open(true, natsstudio.Profile{}); err != nil || c.Account != appPub {
			t.Fatal("inside a container", at, c.Account, err)
		}
		list := a.NATSCredsFiles(id)
		if len(list) != 3 || list[0].Container != peer || list[0].Path != at || !list[0].Known {
			t.Fatalf("inside a container: %v", list)
		}
		if c, err := open(false, natsstudio.Profile{Creds: at, CredsIn: peer}); err != nil || c.Account != appPub {
			t.Fatal("chosen inside a container", c.Account, err)
		}
		run("rm", "-fv", peer)
	}
	if _, err := open(false, natsstudio.Profile{Creds: "/n.conf", CredsIn: id}); err == nil || err.Error() != "missing" {
		t.Fatal("a file that is no .creds file was read", err)
	}
	creds("c-app.creds", app, appPub)
	if c, err := open(true, natsstudio.Profile{}); err != nil || c.Account != appPub {
		t.Fatal("the application's own", c.Account, err)
	}
	if list := a.NATSCredsFiles(id); len(list) != 3 || list[0].Name != "c-app.creds" || !list[0].Known {
		t.Fatalf("the server's own is not first: %v", list)
	}
}
