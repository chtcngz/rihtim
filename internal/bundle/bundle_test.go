package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/state"
)

func TestZipRoundTrip(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}
	write("rihtim.yaml", "project: p\nservices:\n  s:\n    image: x\n    env_files: [./envs/s.env]\n")
	write("envs/s.env", "A=1\n")
	write(".env", "DB_PASSWORD=hunter2\nPORT=80\n")
	write(".rihtim/state.json", `{"profiles": ["x"]}`)
	write(".rihtim/generated/compose.yaml", "x")
	write(".git/HEAD", "x")

	zipPath := filepath.Join(t.TempDir(), "p.zip")
	m, _, err := ExportZip(root, zipPath, "test", ZipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !IsZip(zipPath) || m.Project != "p" {
		t.Fatalf("manifest %+v", m)
	}
	target := filepath.Join(t.TempDir(), "w")
	if _, err := Extract(zipPath, target, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "envs", "s.env")); err != nil {
		t.Error("env file missing from the bundle")
	}
	for _, left := range []string{".env", ".rihtim/generated", ".git"} {
		if _, err := os.Stat(filepath.Join(target, left)); err == nil {
			t.Errorf("%s must be left out", left)
		}
	}
	// Only its mark, as asked for: its first start installs it afresh.
	if st, err := state.NewStore(target).Load(); err != nil || !st.Fresh || len(st.Profiles) > 0 {
		t.Errorf("the unpacked workspace's state: %+v %v", st, err)
	}
	kept := t.TempDir()
	if _, err := Extract(zipPath, kept, false); err != nil {
		t.Fatal(err)
	}
	if st, err := state.NewStore(kept).Load(); err != nil || st.Fresh {
		t.Fatalf("keeping volumes must survive reopening the bundle: %+v %v", st, err)
	}
	example, _ := os.ReadFile(filepath.Join(target, ".env.example"))
	if !strings.Contains(string(example), "DB_PASSWORD=FILL_IN_DB_PASSWORD\n") || strings.Contains(string(example), "hunter2") || !strings.Contains(string(example), "PORT=80") {
		t.Errorf(".env.example: %s", example)
	}
	if _, err := Extract(zipPath, target, false); err == nil {
		t.Error("extracting into a folder that is not empty must fail")
	}
}
