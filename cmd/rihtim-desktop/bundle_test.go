package main

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Without Docker the bundle tasks say so rather than writing an empty archive.
func TestBundleWithoutDocker(t *testing.T) {
	a := &App{}
	if err := a.exportImages(context.Background(), []string{"x:1"}, filepath.Join(t.TempDir(), "a.tar.gz"), docker.Gzip, &bytes.Buffer{}); err == nil {
		t.Fatal("export: no error")
	}
	if err := a.importImages(context.Background(), []string{"x:1"}, "a.tar.gz", &bytes.Buffer{}); err == nil {
		t.Fatal("import: no error")
	}
}

// With a Docker engine: the workspace's images go out to an archive (the one the engine lacks is
// said), and come back named as the workspace asks, the one the archive lacks failing the task.
func TestBundleTasksE2E(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker daemon")
	}
	m := docker.DefaultManager()
	if m.ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	const image = "busybox:1.36.1"
	if out, err := exec.Command("docker", "pull", image).CombinedOutput(); err != nil {
		t.Skipf("cannot pull %s here: %s", image, out)
	}
	a := &App{contexts: m}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "shop-images.tar.zst")
	var out bytes.Buffer
	if err := a.exportImages(ctx, []string{image, "rihtim-none:1"}, path, docker.Zstd, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Saved "+image) || !strings.Contains(out.String(), "Left out (not on this engine: start or pull the workspace first): rihtim-none:1") {
		t.Fatalf("export said:\n%s", out.String())
	}
	if b, err := exec.Command("docker", "rmi", "-f", image).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	out.Reset()
	err := a.importImages(ctx, []string{image, "rihtim-none:1"}, path, &out)
	if err == nil || !strings.Contains(err.Error(), "the archive does not hold rihtim-none:1") {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(out.String(), "Loaded "+image) || m.ActiveClient().ImageExists(ctx, image) == false {
		t.Fatalf("import said:\n%s", out.String())
	}
}

// Only the two offered are taken; the window is not asked for a file otherwise.
func TestExportUnknownCompression(t *testing.T) {
	if _, err := (&App{}).ExportWorkspaceImages("rar"); err == nil || !strings.Contains(err.Error(), "rar") {
		t.Fatalf("err = %v", err)
	}
}
