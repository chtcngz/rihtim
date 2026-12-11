package stack

import "testing"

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
