package lab

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// This test binary, copied as "docker", stands in for a client whose engine goes away after the
// volume is written: the write passes, the read-back does not.
func init() {
	mode := os.Getenv("RIHTIM_LAB_FAKE_DOCKER")
	if mode == "" {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "run" {
		if !slices.Contains(os.Args, "-i") {
			if mode == "other" {
				b, _ := os.ReadFile(os.Getenv("RIHTIM_LAB_FAKE_ARCHIVE"))
				_, _ = os.Stdout.Write(b)
				os.Exit(0)
			}
			os.Exit(7)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
	os.Exit(0)
}

// Contents that differ and contents that could not be read are told apart.
func TestVolumeReadBackErrors(t *testing.T) {
	bin := t.TempDir()
	name := "docker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, e := os.ReadFile(os.Args[0])
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(bin, name), self, 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin)
	dir, want := archiveFixture(t, "v", map[string][]byte{"a": []byte("wanted")})
	other, _ := archiveFixture(t, "v", map[string][]byte{"a": []byte("other")})
	install := func(mode string) string {
		d := engine{append(os.Environ(), "RIHTIM_LAB_FAKE_DOCKER="+mode, "RIHTIM_LAB_FAKE_ARCHIVE="+filepath.Join(other, "volumes", "v.tar.gz"))}
		e := d.installVolume(t.Context(), "image", "v", dir, want)
		if e == nil {
			t.Fatalf("%s: accepted", mode)
		}
		return e.Error()
	}
	if msg := install("gone"); strings.Contains(msg, "mismatch") || !strings.Contains(msg, "exit status 7") {
		t.Errorf("engine gone: %s", msg)
	}
	if msg := install("other"); !strings.Contains(msg, "mismatch") {
		t.Errorf("other contents: %s", msg)
	}
}
