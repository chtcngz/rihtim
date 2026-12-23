package lab

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

// volumeFixture is an empty temporary volume (created with opts) held by an idle container.
func volumeFixture(t *testing.T, opts ...string) (d engine, image, volume, holder string) {
	t.Helper()
	d = engine{run.DockerEnv()}
	if _, e := d.query(t.Context(), "info", "--format", "{{.ID}}"); e != nil {
		t.Skip("no Docker engine")
	}
	image, e := d.helper(t.Context())
	if e != nil {
		t.Skip("no cached archive helper")
	}
	volume = "rihtim-lab-" + strings.ToLower(rand.Text())
	remove := func(args ...string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, e := d.query(ctx, args...); e != nil {
			t.Error(e)
		}
	}
	if _, e = d.query(t.Context(), append(append([]string{"volume", "create"}, opts...), volume)...); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { remove("volume", "rm", volume) })
	holder, e = d.query(t.Context(), "run", "-d", "--network=none", "-v", volume+":/data", image, "sleep", "600")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { remove("rm", "-f", holder) })
	return d, image, volume, holder
}

// archiveFixture writes volumes/<volume>.tar.gz with the files given and returns its folder and identity.
func archiveFixture(t *testing.T, volume string, files map[string][]byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "volumes"), 0700); e != nil {
		t.Fatal(e)
	}
	f, e := os.Create(filepath.Join(dir, "volumes", volume+".tar.gz"))
	if e != nil {
		t.Fatal(e)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if e = tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0755}); e != nil {
		t.Fatal(e)
	}
	for n, b := range files {
		if e = tw.WriteHeader(&tar.Header{Name: "./" + n, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(b))}); e != nil {
			t.Fatal(e)
		}
		if _, e = tw.Write(b); e != nil {
			t.Fatal(e)
		}
	}
	for _, c := range []interface{ Close() error }{tw, gz, f} {
		if e = c.Close(); e != nil {
			t.Fatal(e)
		}
	}
	id, e := archiveTree(dir, volume)
	if e != nil {
		t.Fatal(e)
	}
	return dir, id
}

// A volume with no room for the staged copy keeps its data, and nothing of the attempt: what is
// left would fill the disk and fail the rollback too.
func TestE2EVolumeActivationDiskFull(t *testing.T) {
	t.Parallel()
	d, image, volume, holder := volumeFixture(t, "-d", "local", "-o", "type=tmpfs", "-o", "device=tmpfs", "-o", "o=size=4m")
	random := func(n int) []byte { b := make([]byte, n); _, _ = rand.Read(b); return b }
	oldDir, old := archiveFixture(t, volume, map[string][]byte{"live": random(1500 << 10)})
	if e := d.installVolume(t.Context(), image, volume, oldDir, old); e != nil {
		t.Fatal(e)
	}
	newDir, next := archiveFixture(t, volume, map[string][]byte{"new": random(3500 << 10)})
	if e := d.installVolume(t.Context(), image, volume, newDir, next); e == nil {
		t.Fatal("restored without room for it")
	}
	if names, e := d.query(t.Context(), "exec", holder, "ls", "-A", "/data"); e != nil || names != "live" {
		t.Errorf("left in the volume: %q, %v", names, e)
	}
	if e := d.revertVolume(t.Context(), image, volume, oldDir, old); e != nil {
		t.Error("rollback", e)
	}
}

// Cancelling kills the docker client only. The helper must be gone before the rollback writes.
func TestE2EVolumeActivationCancelled(t *testing.T) {
	t.Parallel()
	d, image, volume, holder := volumeFixture(t)
	files := map[string][]byte{}
	for i := range 6000 {
		files[fmt.Sprintf("f%d", i)] = []byte("old")
	}
	oldDir, old := archiveFixture(t, volume, files)
	if e := d.installVolume(t.Context(), image, volume, oldDir, old); e != nil {
		t.Fatal(e)
	}
	for n := range files {
		files[n] = []byte("new")
	}
	newDir, next := archiveFixture(t, volume, files)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.installVolume(ctx, image, volume, newDir, next) }()
	// Live entries are being moved.
	if _, e := d.query(t.Context(), "exec", holder, "timeout", "60", "sh", "-c", "until ls /data/.rihtim-stage-*/old 2>/dev/null | grep -q f; do sleep 0.05; done"); e != nil {
		t.Fatal("activation not reached", e)
	}
	cancel()
	if e := <-done; e == nil {
		t.Fatal("finished before the cancellation")
	}
	users, e := d.query(t.Context(), "ps", "-aq", "--no-trunc", "--filter", "volume="+volume)
	if e != nil || users != holder {
		t.Errorf("a helper still writes to the volume: %q, %v", users, e)
	}
	if e = d.revertVolume(t.Context(), image, volume, oldDir, old); e != nil {
		t.Fatal("rollback", e)
	}
	if got, e := d.volumeTree(t.Context(), image, volume); e != nil || got != old {
		t.Fatal("old data not back", e)
	}
}

// A crash between the first write and the end leaves the journal, which names the safety snapshot.
func TestE2EInPlaceCrashKeepsJournal(t *testing.T) {
	t.Parallel()
	d := engine{run.DockerEnv()}
	if _, e := d.query(t.Context(), "info", "--format", "{{.ID}}"); e != nil {
		t.Skip("no Docker engine")
	}
	root := t.TempDir()
	project := "rihtim-lab-" + strings.ToLower(rand.Text())
	c := &config.Config{Root: root, Project: project, File: filepath.Join(root, "rihtim.yaml")}
	if e := os.WriteFile(c.File, []byte("project: "+project+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	s := ArchiveStore{t.TempDir()}
	m, e := s.Capture(t.Context(), c, false, func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	func() {
		defer func() {
			if recover() == nil {
				t.Error("did not reach the write stage")
			}
		}()
		_, _ = s.InPlace(t.Context(), c, m.ID, project, func() error {
			if calls++; calls == 3 {
				panic("crash")
			}
			return nil
		})
	}()
	b, e := os.ReadFile(filepath.Join(s.Base, ".in-place"))
	if e != nil || !strings.Contains(string(b), "safety=") {
		t.Fatalf("journal lost: %q, %v", b, e)
	}
	if _, e = s.InPlace(t.Context(), c, m.ID, project, func() error { return nil }); e == nil {
		t.Fatal("restored over an interrupted restore")
	}
}

// Two volumes written, then a cancellation: both get their data back, and a later restore takes both.
func TestE2EInPlaceTwoVolumes(t *testing.T) {
	t.Parallel()
	d := engine{run.DockerEnv()}
	if _, e := d.query(t.Context(), "info", "--format", "{{.ID}}"); e != nil {
		t.Skip("no Docker engine")
	}
	image, e := d.helper(t.Context())
	if e != nil {
		t.Skip("no cached archive helper")
	}
	docker := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		out, e := d.query(ctx, args...)
		if e != nil {
			t.Error(e)
		}
		return out
	}
	root := t.TempDir()
	project := "rihtim-lab-" + strings.ToLower(rand.Text())
	c := &config.Config{Root: root, Project: project, File: filepath.Join(root, "rihtim.yaml")}
	if e := os.WriteFile(c.File, []byte("project: "+project+"\nservices:\n  test:\n    image: demo\nvolumes:\n  a: {}\n  b: {}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	label := "com.docker.compose.project=" + project
	for _, key := range []string{"a", "b"} {
		docker("volume", "create", "--label", label, "--label", "com.docker.compose.volume="+key, project+"_"+key)
		t.Cleanup(func() { docker("volume", "rm", project+"_"+key) })
	}
	mounts := []string{"-v", project + "_a:/a", "-v", project + "_b:/b", image}
	id := docker(append(append([]string{"create", "--network=none", "--label", label, "--label", "com.docker.compose.project.working_dir=" + root}, mounts...), "true")...)
	t.Cleanup(func() { docker("rm", "-f", id) })
	sh := func(script string) string {
		t.Helper()
		return docker(append(append([]string{"run", "--rm", "--network=none"}, mounts...), "sh", "-ec", script)...)
	}
	sh("echo saved-a >/a/v; echo saved-b >/b/v")
	s := ArchiveStore{t.TempDir()}
	m, e := s.Capture(t.Context(), c, true, func() error { return nil })
	if e != nil || len(m.Volumes) != 2 {
		t.Fatal(m.Volumes, e)
	}
	sh("echo now-a >/a/v; echo now-b >/b/v")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	_, e = s.InPlace(ctx, c, m.ID, project, func() error {
		if calls++; calls == 3 {
			if got := sh("cat /a/v /b/v"); got != "saved-a\nsaved-b" {
				t.Errorf("not written yet: %q", got)
			}
			cancel()
		}
		return ctx.Err()
	})
	if e == nil || calls != 3 {
		t.Fatal("expected a rollback", calls, e)
	}
	if got := sh("cat /a/v /b/v"); got != "now-a\nnow-b" {
		t.Fatalf("after the rollback: %q (%v)", got, e)
	}
	if _, e = s.InPlace(t.Context(), c, m.ID, project, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	if got := sh("cat /a/v /b/v"); got != "saved-a\nsaved-b" {
		t.Fatalf("after the restore: %q", got)
	}
}

// What cannot be restored is said when it is captured; a damaged archive is still an error.
func TestCaptureNamesManualVolumes(t *testing.T) {
	write := func(cut int, headers ...tar.Header) string {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		for _, h := range headers {
			if e := tw.WriteHeader(&h); e != nil {
				t.Fatal(e)
			}
		}
		_, _ = tw.Close(), gz.Close()
		p := filepath.Join(t.TempDir(), "v.tar.gz")
		if e := os.WriteFile(p, b.Bytes()[:b.Len()-cut], 0600); e != nil {
			t.Fatal(e)
		}
		return p
	}
	dir := tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0755}
	link := tar.Header{Name: "./pg_tblspc/1", Typeflag: tar.TypeSymlink, Linkname: "/x"}
	cases := map[string]struct {
		path, manual string
		fails        bool
	}{
		"plain":            {path: write(0, dir)},
		"symbolic link":    {path: write(0, dir, link), manual: "pg_tblspc/1"},
		"fifo":             {path: write(0, dir, tar.Header{Name: "./p", Typeflag: tar.TypeFifo}), manual: "p"},
		"colon in name":    {path: write(0, dir, tar.Header{Name: "./a:b", Typeflag: tar.TypeReg}), manual: "a:b"},
		"damaged":          {path: write(9, dir), fails: true},
		"link and damaged": {path: write(9, dir, link), fails: true},
		"escapes":          {path: write(0, tar.Header{Name: "../x", Typeflag: tar.TypeReg}), fails: true},
	}
	for name, c := range cases {
		var m Snapshot
		_, e := m.checkVolume(c.path, "v")
		if (e != nil) != c.fails || m.Manual["v"] != c.manual {
			t.Errorf("%s: %v, manual %q", name, e, m.Manual["v"])
		}
	}
}

// A volume with a symbolic link is captured and flagged; only the raw copy can be recovered.
func TestE2EManualVolume(t *testing.T) {
	t.Parallel()
	project := "rihtim-lab-" + strings.ToLower(rand.Text())
	label := "com.docker.compose.project=" + project
	d := engine{run.DockerEnv()}
	if _, e := d.query(t.Context(), "info", "--format", "{{.ID}}"); e != nil {
		t.Skip("no Docker engine")
	}
	image, e := d.helper(t.Context())
	if e != nil {
		t.Skip("no cached archive helper")
	}
	docker := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		out, e := d.query(ctx, args...)
		if e != nil {
			t.Error(e)
		}
		return out
	}
	root, volume := t.TempDir(), project+"_a"
	c := &config.Config{Root: root, Project: project, File: filepath.Join(root, "rihtim.yaml")}
	if e := os.WriteFile(c.File, []byte("project: "+project+"\nservices:\n  test:\n    image: demo\nvolumes:\n  a: {}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	docker("volume", "create", "--label", label, "--label", "com.docker.compose.volume=a", volume)
	t.Cleanup(func() { docker("volume", "rm", volume) })
	id := docker("create", "--network=none", "--label", label, "--label", "com.docker.compose.project.working_dir="+root, "-v", volume+":/a", image, "ln", "-s", "/x", "/a/link")
	t.Cleanup(func() { docker("rm", "-f", id) })
	docker("start", "-a", id)
	s, ok := ArchiveStore{t.TempDir()}, func() error { return nil }
	m, e := s.Capture(t.Context(), c, true, ok)
	if e != nil || m.Manual[volume] != "link" {
		t.Fatal("not flagged at capture", m.Manual, e)
	}
	if list, e := s.List(root, project); e != nil || len(list) != 1 || list[0].Manual[volume] != "link" {
		t.Fatal("not flagged in the list", list, e)
	}
	if _, e = s.Fork(t.Context(), root, project, m.ID, ok); e == nil || !strings.Contains(e.Error(), "link") {
		t.Error("fork", e)
	}
	if _, e = s.InPlace(t.Context(), c, m.ID, project, ok); e == nil || !strings.Contains(e.Error(), "link") {
		t.Error("in place", e)
	}
	if list, _ := s.List(root, project); len(list) != 1 {
		t.Error("safety snapshot taken for a restore that cannot go on")
	}
	if _, e = s.Restore(root, project, m.ID); e != nil {
		t.Error("raw copy", e)
	}
}
