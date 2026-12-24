package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/chtcngz/rihtim/internal/run"
)

// Signing in to registries and out of them, through the docker CLI: the login is kept where the CLI
// keeps it (its credential store), and every docker command on the computer has it.

// HubHost is Docker Hub as Rıhtım names it.
const HubHost = "docker.io"

// Registry is one docker is signed in to.
type Registry struct {
	Host string `json:"host"`
	User string `json:"user"` // "" where it is not known (a token)
	Hub  bool   `json:"hub"`
}

// Registries are the ones signed in to, Docker Hub first.
func Registries() []Registry {
	c := readCLIConfig()
	users := map[string]string{}
	add := func(server, user string) {
		h := registryHost(server)
		// The CLI keeps Hub's refresh and access tokens as entries of their own.
		if h == "" {
			return
		}
		if IsDockerHub(h) {
			if strings.Contains(server, "/access-token") || strings.Contains(server, "/refresh-token") {
				return
			}
			h = HubHost
		}
		if user == "<token>" {
			user = ""
		}
		if user != "" || users[h] == "" {
			users[h] = user
		}
	}
	for s, a := range c.Auths {
		// An empty entry's login is in the credential store, listed below, or gone.
		if raw, err := base64.StdEncoding.DecodeString(a.Auth); err == nil && len(raw) > 0 {
			user, _, _ := strings.Cut(string(raw), ":")
			add(s, user)
		} else if a.IdentityToken != "" {
			add(s, "")
		}
	}
	for s := range c.CredHelpers {
		if l, ok := LoginFor(s); ok {
			add(s, l.Username)
		}
	}
	if c.CredsStore != "" {
		if out, err := credHelper(c.CredsStore, "list", ""); err == nil {
			var list map[string]string
			if json.Unmarshal(out, &list) == nil {
				for s, u := range list {
					add(s, u)
				}
			}
		}
	}
	out := make([]Registry, 0, len(users))
	for h, u := range users {
		out = append(out, Registry{Host: h, User: u, Hub: h == HubHost})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Hub != out[j].Hub {
			return out[i].Hub
		}
		return out[i].Host < out[j].Host
	})
	return out
}

var hostPattern = regexp.MustCompile(`^(\[[0-9a-f:]+\]|[a-z0-9]([a-z0-9.\-]*[a-z0-9])?)(:[0-9]{1,5})?$`)

// CleanRegistry is a registry's address as it is typed (https://nexus.example.com:8082/) as docker
// names it (nexus.example.com:8082).
func CleanRegistry(server string) (string, error) {
	h := registryHost(server)
	if IsDockerHub(h) {
		return HubHost, nil
	}
	if !hostPattern.MatchString(h) {
		return "", fmt.Errorf("%q is not a registry's address, such as nexus.example.com:8082", server)
	}
	return h, nil
}

// dockerWithInput runs docker with input on its standard input. Replaced in tests.
var dockerWithInput = func(ctx context.Context, input string, args ...string) error {
	cmd := run.Command(ctx, "docker", args...)
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(out.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// SignIn signs in to a registry; docker asks the registry whether the login is right. The password
// goes over standard input: never in the arguments, which other programs can read.
func SignIn(ctx context.Context, server, user, password string) error {
	host, err := CleanRegistry(server)
	if err != nil {
		return err
	}
	if user = strings.TrimSpace(user); user == "" || password == "" {
		return errors.New("a user name and a password (or a token) are needed")
	}
	args := []string{"login", "--username=" + user, "--password-stdin"}
	if host != HubHost {
		args = append(args, host)
	}
	return dockerWithInput(ctx, password, args...)
}

// SignOut forgets a registry's login.
func SignOut(ctx context.Context, server string) error {
	host, err := CleanRegistry(server)
	if err != nil {
		return err
	}
	args := []string{"logout"}
	if host != HubHost {
		args = append(args, host)
	}
	if err := dockerWithInput(ctx, "", args...); err != nil {
		return err
	}
	// docker logout warns and ends well when its credential store did not let go of the login.
	for _, r := range Registries() {
		if r.Host == host {
			return fmt.Errorf("docker still has the login for %s: its credential store did not remove it", host)
		}
	}
	return nil
}
