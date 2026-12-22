package docker

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A builder whose making is cancelled leaves nothing under its name, and one that was there before
// under the same name is not touched. Its own buildx folder: the user's builders are not in it.
func TestE2ECancelledBuilderLeavesNothing(t *testing.T) {
	if DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	if exec.Command("docker", "buildx", "version").Run() != nil {
		t.Skip("no docker buildx")
	}
	t.Setenv("BUILDX_CONFIG", t.TempDir())
	name := fmt.Sprintf("rihtim-builder-%d", time.Now().UnixNano())
	t.Cleanup(func() { exec.Command("docker", "buildx", "rm", "--force", name).Run() })
	has := func() bool {
		list, err := Builders(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range list {
			if b.Name == name {
				return true
			}
		}
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- CreateBuilder(ctx, io.Discard, name, true) }()
	for end := time.Now().Add(30 * time.Second); !has(); {
		if time.Now().After(end) {
			t.Fatal("the builder does not appear")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Skip("it was made before it could be cancelled")
	}
	if has() {
		t.Error("the cancelled builder is still listed")
	}
	if out, _ := exec.Command("docker", "ps", "-aq", "--filter", "name="+name).Output(); strings.TrimSpace(string(out)) != "" {
		t.Error("its container is still there")
	}

	// As buildx leaves it when it is ended while it tries the image out: one from before, which is not
	// ours to remove, and one that comes while the builder is made.
	probe := func() string {
		out, err := exec.Command("docker", "create", "moby/buildkit:buildx-stable-1").Output()
		if err != nil {
			t.Fatal(err)
		}
		id := strings.TrimSpace(string(out))
		t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", id).Run() })
		return id
	}
	older := probe()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go func() { done <- CreateBuilder(ctx, io.Discard, name, false) }()
	for end := time.Now().Add(30 * time.Second); !has(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the builder does not appear")
		}
	}
	newer := probe()
	cancel()
	<-done
	if exec.Command("docker", "inspect", older).Run() != nil {
		t.Error("a container that was there before is gone")
	}
	if exec.Command("docker", "inspect", newer).Run() == nil {
		t.Error("the container buildx tried its image out in is left behind")
	}

	if out, err := exec.Command("docker", "buildx", "create", "--name", name, "--driver", "docker-container").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if CreateBuilder(context.Background(), io.Discard, name, false) == nil {
		t.Error("a second builder of the same name was made")
	}
	if !has() {
		t.Error("the builder that was there is gone")
	}
}
