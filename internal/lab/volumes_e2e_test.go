package lab

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

func TestOfflineVolumeRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	d := engine{run.DockerEnv()}
	if _, err := d.query(ctx, "info", "--format", "{{.ID}}"); err != nil {
		t.Skip("Docker unavailable")
	}
	image := ""
	for _, tag := range []string{"alpine:3.22", "alpine:3.20"} {
		if _, err := d.query(ctx, "image", "inspect", tag); err == nil {
			image = tag
			break
		}
	}
	if image == "" {
		t.Skip("no cached archive helper")
	}
	project := fmt.Sprintf("rihtim-lab-%d", time.Now().UnixNano())
	root := t.TempDir()
	c := &config.Config{Root: root, Project: project, File: filepath.Join(root, "rihtim.yaml")}
	if err := os.WriteFile(c.File, []byte("project: "+project+"\nservices:\n  test:\n    image: demo\nvolumes:\n  data: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	label := "com.docker.compose.project=" + project
	vol := project + "_data"
	if _, e := d.query(ctx, "volume", "create", "--label", label, "--label", "com.docker.compose.volume=data", vol); e != nil {
		t.Fatal(e)
	}
	cleanup := func(args ...string) {
		clean, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if _, err := d.query(clean, args...); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { cleanup("volume", "rm", vol) })
	id, err := d.query(ctx, "create", "--network=none", "--label", label, "--label", "com.docker.compose.project.working_dir="+root, "-v", vol+":/data", image, "sh", "-c", "echo fixture > /data/message")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanup("rm", "-f", id) })
	if _, err = d.query(ctx, "start", "-a", id); err != nil {
		t.Fatal(err)
	}
	s := ArchiveStore{t.TempDir()}
	m, err := s.Capture(ctx, c, true, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Volumes) != 1 || m.Volumes[0] != vol {
		t.Fatal(m)
	}
	if _, e := s.InPlace(ctx, c, m.ID, "other", func() error { return nil }); e == nil {
		t.Fatal("restored without confirmation")
	}
	if _, e := d.query(ctx, "run", "--rm", "--network=none", "-v", vol+":/data", image, "sh", "-ec", "echo current >/data/message; echo dot >/data/.hidden"); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(c.File, []byte("project: "+project+"\nservices:\n  test:\n    image: changed\nvolumes:\n  data: {}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	assertOriginal := func(want string) {
		t.Helper()
		got, e := d.query(ctx, "run", "--rm", "--network=none", "-v", vol+":/data:ro", image, "cat", "/data/message")
		if e != nil || got != want {
			t.Fatal("wrong volume value", got, e)
		}
	}
	count := 0
	if _, e := s.InPlace(ctx, c, m.ID, project, func() error {
		count++
		if count == 3 {
			return fmt.Errorf("cancel after volume write")
		}
		return nil
	}); e == nil || count != 3 {
		t.Fatal("expected rollback", count, e)
	}
	assertOriginal("current")
	safety, e := s.InPlace(ctx, c, m.ID, project, func() error { return nil })
	if e != nil || safety == "" {
		t.Fatal("in-place restore", e)
	}
	assertOriginal("fixture")
	if got, e := config.Load(root); e != nil || got.Service("test").Image != "demo" {
		t.Fatal("config was not restored", e)
	}
	if _, e = d.query(ctx, "run", "--rm", "--network=none", "-v", vol+":/data:ro", image, "test", "!", "-e", "/data/.hidden"); e != nil {
		t.Fatal("stale volume files", e)
	}
	recovered, e := s.Fork(ctx, root, project, m.ID, func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(recovered)
	if e != nil || cfg.Project == project {
		t.Fatal("unsafe clone", e)
	}
	clone := cfg.Project + "_data"
	t.Cleanup(func() { cleanup("volume", "rm", clone) })
	if got, e := d.query(ctx, "run", "--rm", "--network=none", "-v", clone+":/data:ro", image, "cat", "/data/message"); e != nil || got != "fixture" {
		t.Fatal(got, e)
	}
	if _, e = s.Fork(ctx, root, project, m.ID, func() error { return fmt.Errorf("simulated cancellation") }); e == nil {
		t.Fatal("did not roll back")
	}
	path, err := s.Restore(root, project, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(path, "volumes", vol+".tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, e := tr.Next()
		if e != nil {
			t.Fatal("missing fixture", e)
		}
		if h.Name == "./message" || h.Name == "message" {
			data, e := io.ReadAll(tr)
			if e != nil || string(data) != "fixture\n" {
				t.Fatal("wrong fixture", e)
			}
			break
		}
	}
}
