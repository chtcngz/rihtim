package pull

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

type bundleEngine struct {
	loadEngine
	has   map[string]bool
	saved []string
	err   error
}

func (e *bundleEngine) ImageExists(_ context.Context, ref string) bool { return e.has[ref] }
func (e *bundleEngine) SaveImages(_ context.Context, refs []string, _ string, _ docker.Compression, _ func(int64)) error {
	e.saved = refs
	return e.err
}
func (e *bundleEngine) LoadImages(context.Context, string, func(int64)) ([]string, error) {
	return e.gave, e.err
}

// The images the engine has go into the archive; the others are said, not failed on.
func TestSaveBundle(t *testing.T) {
	ctx := context.Background()
	eng := &bundleEngine{has: map[string]bool{"postgres:16": true, "redis:7": true}}
	images := []string{"postgres:16", "shop/api:local", "redis:7"}
	saved, missing, err := SaveBundle(ctx, eng, images, "x.tar.gz", docker.Gzip, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"postgres:16", "redis:7"}; !reflect.DeepEqual(saved, want) || !reflect.DeepEqual(eng.saved, want) || strings.Join(missing, ",") != "shop/api:local" {
		t.Fatalf("saved %v (asked for %v) missing %v", saved, eng.saved, missing)
	}
	eng.saved = nil
	if _, _, err := SaveBundle(ctx, eng, []string{"nothing:1"}, "x.tar", docker.Gzip, nil); err == nil || eng.saved != nil {
		t.Fatalf("none to save: err %v, saved %v", err, eng.saved)
	}
	eng.err = errors.New("disk full")
	if saved, _, err := SaveBundle(ctx, eng, images, "x.tar", docker.Gzip, nil); err != eng.err || saved != nil {
		t.Fatalf("a failed save: %v %v", saved, err)
	}
	// A cancelled export is not an engine without the images.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, missing, err := SaveBundle(stopped, eng, images, "x.tar", docker.Gzip, nil); !errors.Is(err, context.Canceled) || missing != nil {
		t.Fatalf("cancelled: missing %v, err %v", missing, err)
	}
}

// Loading a bundle names what it held as the images asked for, and says what it lacked.
func TestLoadBundle(t *testing.T) {
	ctx := context.Background()
	eng := &bundleEngine{loadEngine: loadEngine{gave: []string{"postgres:15", "nexus.corp:8082/redis:7", "busybox:latest"}}}
	got, err := LoadBundle(ctx, eng, []string{"postgres:16", "redis:7", "busybox", "shop/api:local"}, "b.tar.gz", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Found["busybox"] != "busybox:latest" || got.Found["redis:7"] != "nexus.corp:8082/redis:7" || !reflect.DeepEqual(eng.tagged, map[string]string{"nexus.corp:8082/redis:7": "redis:7"}) {
		t.Fatalf("%+v tags %v", got, eng.tagged)
	}
	if strings.Join(got.Missing, ",") != "postgres:16,shop/api:local" || strings.Join(got.Other, ",") != "postgres:15" {
		t.Fatalf("%+v", got)
	}
	eng.err = errors.New("unexpected EOF")
	if _, err := LoadBundle(ctx, eng, nil, "b.tar.gz", nil); err != eng.err {
		t.Fatalf("a load that fails: %v", err)
	}
}

func TestInBundle(t *testing.T) {
	cases := []struct {
		image  string
		loaded []string
		want   string
	}{
		{"postgres:16", []string{"nexus.corp:8082/postgres:16", "postgres:16"}, "postgres:16"},
		{"postgres:16", []string{"nexus.corp:8082/dockerhub/postgres:16"}, "nexus.corp:8082/dockerhub/postgres:16"},
		{"postgres:16", []string{"postgres:15"}, ""},
		{"postgres:16", []string{"nexus.corp:8082/postgres:15"}, ""},
		{"redis:7", []string{"bitnami/redis:7"}, ""}, // another image of Docker Hub
		{"redis:7", []string{"myredis:7"}, ""},
		{"redis", []string{"redis:latest"}, "redis:latest"},
		{"docker.io/library/redis:7", []string{"redis:7"}, "redis:7"},
		{"nexus.corp:8082/team/api:1", []string{"nexus.corp:8082/team/api:1"}, "nexus.corp:8082/team/api:1"},
	}
	for _, c := range cases {
		if got := inBundle(c.image, c.loaded); got != c.want {
			t.Errorf("inBundle(%s, %v) = %q, want %q", c.image, c.loaded, got, c.want)
		}
	}
}

// With a Docker engine: an image saved into a bundle, removed, and loaded back.
func TestBundleRoundTripE2E(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker daemon")
	}
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Skip("no Docker engine")
	}
	const image = "busybox:1.36.1"
	ctx := context.Background()
	if !cl.ImageExists(ctx, image) {
		if out, err := exec.Command("docker", "pull", image).CombinedOutput(); err != nil {
			t.Skipf("cannot pull %s here: %s", image, out)
		}
	}
	for _, as := range []docker.Compression{docker.Gzip, docker.Zstd, docker.Plain} {
		path := filepath.Join(t.TempDir(), "images") // its name says nothing of what it is
		if _, _, err := SaveBundle(ctx, cl, []string{image}, path, as, nil); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("docker", "rmi", "-f", image).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		got, err := LoadBundle(ctx, cl, []string{image}, path, nil)
		if err != nil || got.Found[image] != image || !cl.ImageExists(ctx, image) {
			t.Fatalf("%q: %+v %v", as, got, err)
		}
		// Half of an archive is an error, not a bundle that lacks images.
		whole, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, whole[:len(whole)/2], 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadBundle(ctx, cl, []string{image}, path, nil); err == nil {
			t.Fatalf("%q: half an archive passed for a whole one: %+v", as, got)
		}
	}
}
