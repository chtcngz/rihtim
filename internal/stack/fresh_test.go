package stack

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/state"
)

// The first start of a workspace marked fresh deletes the volumes its compose project has from before; then never
// again.
func TestInstallFresh(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("no Docker daemon")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	root := t.TempDir()
	project := fmt.Sprintf("rihtim-fresh-%d", time.Now().UnixNano())
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose.yml", "services:\n  db:\n    image: alpine:3.20\n    volumes: [data:/data]\nvolumes:\n  data:\n")
	write("rihtim.yaml", "project: "+project+"\ncompose:\n  files: [docker-compose.yml]\n")
	// Left from an earlier run: one the compose file declares, one it no longer does.
	for _, v := range []string{project + "_data", project + "_old"} {
		if out, err := exec.Command("docker", "volume", "create", "--label", "com.docker.compose.project="+project, v).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	t.Cleanup(func() { exec.Command("docker", "volume", "rm", "-f", project+"_data", project+"_old").Run() })

	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var out bytes.Buffer
	// Not new: nothing is deleted.
	if err := s.installFresh(ctx, c, st, &out); err != nil {
		t.Fatal(err)
	}
	if vols, _ := docker.ProjectVolumes(ctx, project); len(vols) != 2 {
		t.Fatalf("a workspace in use keeps its volumes: %v", vols)
	}
	s.KeepVolumesOnStart = true
	if err := state.MarkFresh(root); err != nil {
		t.Fatal(err)
	}
	if err := s.installFresh(ctx, c, st, &out); err != nil {
		t.Fatal(err)
	}
	if vols, err := docker.ProjectVolumes(ctx, project); err != nil || len(vols) != 2 {
		t.Fatalf("desktop first start: %v %v", vols, err)
	}
	if saved, err := s.Store.Load(); err != nil || saved.Fresh {
		t.Fatalf("fresh flag after desktop start: %v %v", saved.Fresh, err)
	}
	s.KeepVolumesOnStart = false
	if err := state.MarkFresh(root); err != nil {
		t.Fatal(err)
	}
	if err := s.installFresh(ctx, c, st, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if vols, _ := docker.ProjectVolumes(ctx, project); len(vols) != 0 {
		t.Errorf("the volumes from before are deleted: %v\n%s", vols, out.String())
	}
	if !strings.Contains(out.String(), project+"_data") {
		t.Errorf("it says what it deletes: %s", out.String())
	}
	if st, _ := s.Store.Load(); st.Fresh {
		t.Error("only the first start")
	}
}
