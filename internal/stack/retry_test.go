package stack

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestConnectionLost(t *testing.T) {
	yes := []string{
		`Container traefik-keycloak-1  error during connect: Post "http://%2F%2F.%2Fpipe%2Fdockerdesktoplinuxengine/v1.51/containers/create?name=traefik-keycloak-1": EOF`,
		`Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?`,
		`open //./pipe/dockerDesktopLinuxEngine: The system cannot find the file specified.`,
	}
	for _, o := range yes {
		if !ConnectionLost(o) {
			t.Errorf("ConnectionLost(%q) = false", o)
		}
	}
	no := []string{
		`env file C:\x\.env.app not found: open C:\x\.env.app: The system cannot find the file specified.`,
		`Error response from daemon: driver failed programming external connectivity: port is already allocated`,
	}
	for _, o := range no {
		if ConnectionLost(o) {
			t.Errorf("ConnectionLost(%q) = true", o)
		}
	}
}

func TestMountDenied(t *testing.T) {
	if !MountDenied("Error response from daemon: Mounts denied: \nThe path /Users/x/proj is not shared from the host and is not known to Docker.") {
		t.Error("mounts denied not recognised")
	}
	if MountDenied("Error response from daemon: port is already allocated") {
		t.Error("a port clash taken for a mount")
	}
}

const spokePlainly = "failed to dial gRPC: Client sent an HTTP request to an HTTPS server."

// A build whose first try spoke without TLS to an engine that asks for it is run once more; what stays
// is said not to be the project's fault.
func TestBuildThatSpokePlainly(t *testing.T) {
	for _, c := range []struct {
		say   []string // the output of each try; "" passes
		tries int
		hint  string
	}{
		{[]string{spokePlainly, ""}, 2, ""},
		{[]string{spokePlainly, spokePlainly}, 2, "not the project's fault"},
		{[]string{"ERROR: process \"/bin/sh -c npm ci\" did not complete: connection reset by peer"}, 1, "-"},
		{[]string{"compose build requires buildx 0.17 or later"}, 1, "to update docker buildx"},
	} {
		tries := 0
		var out bytes.Buffer
		err := building(context.Background(), &out, func(w io.Writer) error {
			say := c.say[tries]
			tries++
			if say == "" {
				return nil
			}
			io.WriteString(w, say+"\n")
			return errors.New("docker compose build web: exit status 1")
		})
		if tries != c.tries || (err == nil) != (c.hint == "") {
			t.Errorf("%q: %d tries, %v", c.say, tries, err)
		}
		if err == nil {
			continue
		}
		if hinted := strings.Contains(err.Error(), "\n"); hinted != (c.hint != "-") || hinted && !strings.Contains(err.Error(), c.hint) {
			t.Errorf("%q: %v", c.say, err)
		}
		if !strings.Contains(out.String(), c.say[0]) {
			t.Errorf("the output is lost: %q", out.String())
		}
	}
}

// Start all builds too: there the same words are told after one more try.
func TestStartWhoseBuildSpokePlainly(t *testing.T) {
	tries := 0
	err := (&Stack{}).composeRetrying(context.Background(), nil, io.Discard, func(w io.Writer, _ []string) error {
		tries++
		io.WriteString(w, spokePlainly+"\n")
		return errors.New("docker compose up: exit status 1")
	})
	if tries != 2 || err == nil || !strings.Contains(err.Error(), "not the project's fault") {
		t.Errorf("%d tries, %v", tries, err)
	}
}
