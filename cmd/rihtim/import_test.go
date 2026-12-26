package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/bundle"
	"github.com/chtcngz/rihtim/internal/state"
)

// project is a compose project in a folder of its own; the workspaces made in the test, and the list
// of them, are in temporary folders too.
func project(t *testing.T) (source, target string) {
	t.Helper()
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME", "RIHTIM_WORKSPACES"} {
		t.Setenv(name, home)
	}
	source = filepath.Join(t.TempDir(), "shop")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	compose := "services:\n  db:\n    image: postgres:16\n    volumes: [data:/var/lib/postgresql/data]\nvolumes:\n  data:\n"
	if err := os.WriteFile(filepath.Join(source, "docker-compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	return source, filepath.Join(t.TempDir(), "w")
}

func deletesVolumes(t *testing.T, root string) bool {
	t.Helper()
	st, err := state.NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	return st.Fresh
}

// The first start deletes the data the project has in Docker only when that is asked for.
func TestImportKeepsData(t *testing.T) {
	cases := map[string]struct {
		flags   []string
		deletes bool
	}{
		"default":                 {nil, false},
		"the flag of old scripts": {[]string{"--keep-volumes"}, false},
		"asked for":               {[]string{"--fresh"}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			source, target := project(t)
			if err := importCmd(append([]string{source, "--to", target}, c.flags...)); err != nil {
				t.Fatal(err)
			}
			if got := deletesVolumes(t, target); got != c.deletes {
				t.Errorf("the first start deletes the volumes: %v, want %v", got, c.deletes)
			}
		})
		t.Run(name+", a bundle", func(t *testing.T) {
			source, target := project(t)
			made := filepath.Join(t.TempDir(), "made")
			if err := importCmd([]string{source, "--to", made}); err != nil {
				t.Fatal(err)
			}
			zip := filepath.Join(t.TempDir(), "shop.zip")
			if _, _, err := bundle.ExportZip(made, zip, "test", bundle.ZipOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := importCmd(append([]string{zip, "--to", target}, c.flags...)); err != nil {
				t.Fatal(err)
			}
			if got := deletesVolumes(t, target); got != c.deletes {
				t.Errorf("the first start deletes the volumes: %v, want %v", got, c.deletes)
			}
		})
	}
}

// --fresh where it cannot be done is refused, not passed over.
func TestImportFreshRefused(t *testing.T) {
	source, target := project(t)
	for _, other := range []string{"--keep-volumes", "--link"} {
		if err := importCmd([]string{source, "--to", target, "--fresh", other}); err == nil || !strings.Contains(err.Error(), "--fresh") {
			t.Errorf("--fresh with %s: %v", other, err)
		}
	}
	if err := importCmd([]string{source, "--in-place"}); err != nil {
		t.Fatal(err)
	}
	if err := importCmd([]string{source, "--in-place", "--force", "--fresh"}); err == nil || !strings.Contains(err.Error(), "reset") {
		t.Errorf("--fresh on a workspace in use: %v", err)
	}
	if deletesVolumes(t, source) {
		t.Error("a workspace in use keeps its data")
	}
}
