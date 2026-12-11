package files

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCopyable(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.yml")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{file: true, dir: false}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link.yml")
		dirLink := filepath.Join(dir, "dirlink")
		broken := filepath.Join(dir, "broken")
		sock := filepath.Join(dir, "s.sock")
		_ = os.Symlink(file, link)
		_ = os.Symlink(dir, dirLink)
		_ = os.Symlink(filepath.Join(dir, "none"), broken)
		if l, err := net.Listen("unix", sock); err == nil {
			defer l.Close()
			cases[sock] = false
		}
		cases[link], cases[dirLink], cases[broken] = true, false, false
	}
	for path, want := range cases {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := Copyable(path, fi.Mode()); got != want {
			t.Errorf("%s: Copyable = %v, want %v", filepath.Base(path), got, want)
		}
	}
}
