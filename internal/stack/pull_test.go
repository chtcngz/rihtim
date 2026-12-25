package stack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/pull"
)

func TestImagesOf(t *testing.T) {
	c := &config.Config{Project: "shop"}
	c.Gateway.Kind = "caddy"
	c.Gateway.Image = "caddy:2.10-alpine"
	c.Switch.Image = "docker:27-cli"
	svcs := []*config.Service{
		{Name: "db", Image: "postgres:16"},
		{Name: "api", Image: "shop/api:local", Build: &config.Build{}},
		{Name: "cache", Image: "redis:${REDIS_TAG}"},
		{Name: "db2", Image: "postgres:16"},
		nil,
	}
	if got := strings.Join(imagesOf(c, svcs, true), ","); got != "postgres:16,caddy:2.10-alpine,docker:27-cli" {
		t.Fatalf("with generated: %s", got)
	}
	if got := strings.Join(imagesOf(c, svcs, false), ","); got != "postgres:16" {
		t.Fatalf("services only: %s", got)
	}
	c.Gateway.Kind = config.NoGateway
	if got := strings.Join(imagesOf(c, svcs[:1], true), ","); got != "postgres:16,docker:27-cli" {
		t.Fatalf("no gateway: %s", got)
	}
}

// pullWorkspace is a compose workspace of one pulled service, and EnsureImage recording what it is
// asked (failing as fail says).
func pullWorkspace(t *testing.T, fail func(always bool) error) (*Stack, *[]string) {
	t.Helper()
	root := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose.yml", "services:\n  db:\n    image: alpine:3.20\n")
	write("rihtim.yaml", "project: rihtim-pull-test\ncompose:\n  files: [docker-compose.yml]\n")
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	old, oldAnswers := EnsureImage, engineAnswers
	t.Cleanup(func() { EnsureImage, engineAnswers = old, oldAnswers })
	engineAnswers = func(context.Context) error { return nil }
	EnsureImage = func(_ context.Context, image, reason string, always bool, out io.Writer) error {
		mode := "missing"
		if always {
			mode = "always"
		}
		asked = append(asked, image+" "+mode+" for "+reason)
		return fail(always)
	}
	return s, &asked
}

// Starting a workspace gets its images through EnsureImage first; one that cannot be had stops the
// start before compose (which would go to Docker Hub by itself).
func TestUpEnsuresImagesFirst(t *testing.T) {
	s, asked := pullWorkspace(t, func(bool) error { return errors.New("nexus.corp:8082: manifest unknown") })
	var out bytes.Buffer
	err := s.Up(context.Background(), &out)
	if err == nil || !strings.Contains(err.Error(), "could not pull alpine:3.20: nexus.corp:8082: manifest unknown") {
		t.Fatalf("err %v", err)
	}
	if len(*asked) != 1 || (*asked)[0] != "alpine:3.20 missing for workspace rihtim-pull-test" {
		t.Fatalf("asked %v", *asked)
	}
}

// Docker stopped: every image looks missing and none can be pulled. The error is about Docker, not
// about a download of an image that is there.
func TestUpWithoutDockerSaysSo(t *testing.T) {
	s, _ := pullWorkspace(t, func(bool) error { return errors.New("Docker Hub: open the pipe: no such file") })
	gone := errors.New("Docker does not answer")
	engineAnswers = func(context.Context) error { return gone }
	if err := s.Up(context.Background(), io.Discard); !errors.Is(err, gone) {
		t.Fatalf("err %v, want %v", err, gone)
	}
}

// Updating a pulled service pulls its image again through EnsureImage, not docker compose pull.
func TestUpdatePullsThroughEnsureImage(t *testing.T) {
	s, asked := pullWorkspace(t, func(always bool) error {
		if always {
			return errors.New("offline")
		}
		return nil
	})
	err := s.Update(context.Background(), io.Discard, "", "db")
	if err == nil || !strings.Contains(err.Error(), "could not pull alpine:3.20: offline") {
		t.Fatalf("err %v", err)
	}
	if len(*asked) != 1 || (*asked)[0] != "alpine:3.20 always for workspace rihtim-pull-test" {
		t.Fatalf("asked %v", *asked)
	}
}

// With a Docker engine: the start pulls the missing image through the pull service, then compose
// runs it.
func TestUpPullsThroughTheServiceE2E(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker daemon")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	const image = "busybox:1.36.1"
	_ = exec.Command("docker", "rmi", "-f", image).Run()
	root := t.TempDir()
	project := fmt.Sprintf("rihtim-pull-%d", time.Now().UnixNano())
	if err := os.WriteFile(filepath.Join(root, "docker-compose.yml"), []byte("services:\n  box:\n    image: "+image+"\n    command: [\"sleep\", \"60\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "rihtim.yaml"), []byte("project: "+project+"\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Down(context.Background(), io.Discard) })
	svc, err := pull.New("")
	if err != nil {
		t.Fatal(err)
	}
	svc.LoggedIn = func() []string { return nil } // Docker Hub, whatever this computer logged in to
	var phases []string
	old, oldAnswers := EnsureImage, engineAnswers
	t.Cleanup(func() { EnsureImage, engineAnswers = old, oldAnswers })
	engineAnswers = func(context.Context) error { return nil }
	EnsureImage = func(ctx context.Context, image, reason string, always bool, out io.Writer) error {
		return svc.Ensure(ctx, cl, image, reason, func(st pull.Status) {
			if st.Image == "busybox:1.36.1" && (len(phases) == 0 || phases[len(phases)-1] != st.Phase) {
				phases = append(phases, st.Phase)
			}
		})
	}
	var out bytes.Buffer
	if err := s.Up(context.Background(), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if strings.Join(phases, ",") != "pulling,done" {
		t.Fatalf("phases %v", phases)
	}
	if !cl.ImageExists(context.Background(), image) {
		t.Fatal("not pulled")
	}
}

// A workspace's images for an offline bundle: its services that are on (pulled or built here), and
// the switch's; a service off by its profile is left out.
func TestStackImages(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose.yml", "services:\n  db:\n    image: postgres:16\n  api:\n    build: .\n  kafka:\n    image: apache/kafka:3.9.0\n    profiles: [infra]\n")
	write("Dockerfile", "FROM alpine:3.20\n")
	write("rihtim.yaml", "project: shop\ncompose:\n  files: [docker-compose.yml]\n")
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	images, err := s.Images()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(images, ",")
	if !strings.Contains(got, "postgres:16") || strings.Contains(got, "kafka") {
		t.Fatalf("images %s", got)
	}
	var built bool
	for _, im := range images {
		if strings.Contains(im, "api") {
			built = true
		}
	}
	if !built {
		t.Fatalf("the built api is missing: %s", got)
	}
}
