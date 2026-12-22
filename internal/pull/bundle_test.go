package pull

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

type saveEngine struct {
	has   map[string]bool
	saved []string
	err   error
}

func (s *saveEngine) ImageExists(_ context.Context, ref string) bool { return s.has[ref] }
func (s *saveEngine) ImageSave(_ context.Context, refs []string, w io.Writer) error {
	s.saved = refs
	if s.err != nil {
		return s.err
	}
	_, err := io.WriteString(w, "TAR:"+strings.Join(refs, ","))
	return err
}

// The images the engine has go into one gzip'd archive; the others are said, not failed on.
func TestSaveBundle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shop-images.tar.gz")
	eng := &saveEngine{has: map[string]bool{"postgres:16": true, "redis:7": true}}
	var last int64
	saved, missing, err := SaveBundle(context.Background(), eng, []string{"postgres:16", "shop/api:local", "redis:7"}, path, func(n int64) { last = n })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(saved, ",") != "postgres:16,redis:7" || strings.Join(missing, ",") != "shop/api:local" {
		t.Fatalf("saved %v missing %v", saved, missing)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(gz)
	if string(body) != "TAR:postgres:16,redis:7" || last == 0 {
		t.Fatalf("body %q, %d bytes told", body, last)
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Fatal("the part file is left")
	}

	// A plain .tar is not compressed; a failed save leaves no file.
	tar := filepath.Join(dir, "x.tar")
	if _, _, err := SaveBundle(context.Background(), eng, []string{"redis:7"}, tar, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(tar); string(b) != "TAR:redis:7" {
		t.Fatalf("tar %q", b)
	}
	eng.err = errors.New("disk full")
	failed := filepath.Join(dir, "failed.tar.gz")
	if _, _, err := SaveBundle(context.Background(), eng, []string{"redis:7"}, failed, nil); err == nil {
		t.Fatal("no error")
	}
	for _, p := range []string{failed, failed + ".part"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left", p)
		}
	}
	if _, _, err := SaveBundle(context.Background(), eng, []string{"nothing:1"}, filepath.Join(dir, "n.tar"), nil); err == nil {
		t.Fatal("none to save, no error")
	}
}

// Loading a bundle names what it held as the images asked for, and says what it lacked.
func TestLoadBundle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.tar.gz")
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	io.WriteString(w, "TAR")
	w.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := &loadEngine{gave: []string{"postgres:16", "nexus.corp:8082/redis:7", "busybox:1"}}
	got, err := LoadBundle(context.Background(), eng, []string{"postgres:16", "redis:7", "shop/api:local"}, path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Found["postgres:16"] != "postgres:16" || got.Found["redis:7"] != "nexus.corp:8082/redis:7" || eng.tagged["nexus.corp:8082/redis:7"] != "redis:7" {
		t.Fatalf("%+v tags %v", got, eng.tagged)
	}
	if strings.Join(got.Missing, ",") != "shop/api:local" || strings.Join(got.Other, ",") != "busybox:1" || eng.body != "TAR" {
		t.Fatalf("%+v body %q", got, eng.body)
	}
	if _, err := LoadBundle(context.Background(), eng, nil, filepath.Join(dir, "none.tar")); err == nil {
		t.Fatal("no file, no error")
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
	path := filepath.Join(t.TempDir(), "images.tar.gz")
	if _, _, err := SaveBundle(ctx, cl, []string{image}, path, nil); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", "rmi", "-f", image).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, err := LoadBundle(ctx, cl, []string{image}, path)
	if err != nil || got.Found[image] != image || !cl.ImageExists(ctx, image) {
		t.Fatalf("%+v %v", got, err)
	}
}
