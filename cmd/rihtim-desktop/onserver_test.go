package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/server"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

func TestServerTrouble(t *testing.T) {
	for said, want := range map[string]string{
		"ssh handshake dana@lab:22: ssh: handshake failed: knownhosts: key mismatch":                "Another server answers at lab's address than before. If it was set up anew, add it again with \"Add a server\" and the same address: the workspace then goes on there, and its files are sent anew.",
		"ssh handshake dana@lab:22: ssh: handshake failed: ssh: unable to authenticate, no methods": "This computer and lab do not know each other any more. Add it again with \"Add a server\" and the same address, with your password.",
		"SSH known_hosts not found at /home/dana/.ssh/known_hosts (add the host key)":               "This computer and lab do not know each other any more. Add it again with \"Add a server\" and the same address, with your password.",
		"ssh dial lab:22: connect: connection refused":                                              "lab does not answer. Rıhtım goes on trying, and carries on by itself once it is back.",
		"Get \"http://docker/containers/json\": ssh: rejected: connect failed (\"open failed\")":    "lab does not answer. Rıhtım goes on trying, and carries on by itself once it is back.",
		"no space left on device": i18n.Error("no space left on device"),
	} {
		if got := serverTrouble("lab", errors.New(said)); got != want {
			t.Errorf("%s: %s", said, got)
		}
	}
}

// Opening a workspace of a server connects to that server, the next one of this computer goes back to
// the Docker used before, and a workspace is deleted only where it runs.
func TestEngineFor(t *testing.T) {
	m := docker.NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	was := docker.DefaultManager()
	docker.SetDefaultManager(m)
	t.Cleanup(func() { docker.SetDefaultManager(was); m.Close() })
	for _, c := range []docker.DockerContext{
		{ID: "lab", Name: "Lab", Type: docker.ContextSSH, Host: "ssh://lab.test:22", SSHUser: "dana"},
		{ID: "mine", Name: "Mine", Type: docker.ContextTCP, Host: "tcp://127.0.0.1:1"},
	} {
		if _, err := m.Upsert(c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Switch("mine"); err != nil {
		t.Fatal(err)
	}
	a := &App{contexts: m}
	if got := a.WorkspaceServers(); len(got) != 1 || got[0].ID != "lab" || got[0].Host != "lab.test:22" {
		t.Errorf("servers: %+v", got)
	}
	workspace := func(engine string) *stack.Stack {
		root := t.TempDir()
		for name, text := range map[string]string{
			"docker-compose.yml": "services: {web: {image: nginx}}\n",
			"rihtim.yaml":        "project: shop\ncompose: {files: [docker-compose.yml]}\n",
		} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := makeOn(root, engine); err != nil {
			t.Fatal(err)
		}
		return &stack.Stack{Root: root, Store: state.NewStore(root)}
	}
	here, there, gone := workspace(""), workspace("lab"), workspace("sold")
	for _, step := range []struct {
		open *stack.Stack
		want string
	}{{here, "mine"}, {there, "lab"}, {there, "lab"}, {here, "mine"}, {nil, "mine"}} {
		if err := a.engineFor(step.open); err != nil {
			t.Fatal(err)
		}
		if got := m.ActiveID(); got != step.want {
			t.Errorf("connected to %s, want %s", got, step.want)
		}
	}
	if err := a.engineFor(gone); err == nil || !strings.Contains(err.Error(), "add it again") {
		t.Errorf("a server that is not known any more: %v", err)
	}

	if s, err := a.deletedOn(&workspaces.Deletion{Root: here.Root}); s != nil || err != nil {
		t.Errorf("one of this computer: %v %v", s, err)
	}
	if _, err := a.deletedOn(&workspaces.Deletion{Root: there.Root}); err == nil || !strings.Contains(err.Error(), "runs on Lab") {
		t.Errorf("from another Docker: %v", err)
	}
	d := workspaces.Deletion{Root: gone.Root, Project: "shop"}
	if s, err := a.deletedOn(&d); s != nil || err != nil || d.Project != "" {
		t.Errorf("on a forgotten server: %v %v %+v", s, err, d)
	}
	if err := a.engineFor(there); err != nil {
		t.Fatal(err)
	}
	if s, err := a.deletedOn(&workspaces.Deletion{Root: there.Root}); s == nil || err != nil {
		t.Errorf("on its own server: %v %v", s, err)
	}
}

func TestCheckServerSaysWhatIsWrong(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a := &App{ctx: t.Context()}
	if _, err := a.CheckServer(server.Login{Host: " ", User: "dana"}); err == nil {
		t.Error("no address was taken")
	}
	if _, err := net.LookupHost("no-such-server.invalid"); err == nil {
		t.Skip("this network answers for names nobody has")
	}
	for _, ask := range []func(server.Login) (ServerAnswer, error){a.CheckServer, a.AllowServerKey} {
		if got, err := ask(server.Login{Host: "no-such-server.invalid", User: "dana", Password: "x"}); err != nil || got.Why != server.NoName {
			t.Errorf("%+v %v", got, err)
		}
	}
	if _, err := a.SaveServer(server.Login{Host: "no-such-server.invalid", User: "dana"}); err == nil {
		t.Error("a server that was not reached is kept")
	}
}
