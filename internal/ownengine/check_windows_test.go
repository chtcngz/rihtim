package ownengine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The real computer: the helper's trial leaves nothing behind, and one that may not run is named.
func TestTryHelper(t *testing.T) {
	dir := t.TempDir()
	if err := tryHelper(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error(left)
	}
	if out, err := exec.Command("icacls", dir, "/deny", "*S-1-1-0:(OI)(IO)(X)").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	problem(t, tryHelper(t.Context(), dir), Blocked)
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error(left)
	}
}

func TestBlocked(t *testing.T) {
	for _, no := range []syscall.Errno{windows.ERROR_ACCESS_DENIED, windows.ERROR_VIRUS_INFECTED, windows.ERROR_ACCESS_DISABLED_BY_POLICY, 4551} {
		problem(t, blocked(&os.PathError{Op: "fork/exec", Path: "x", Err: no}), Blocked)
	}
	if err := blocked(windows.ERROR_DISK_FULL); errors.As(err, new(*Problem)) {
		t.Error(err)
	}
	if blocked(nil) != nil {
		t.Error("nothing is a problem")
	}
}

// On GitHub's machine only: it writes a company's rule into Windows.
func TestFactsOfThisComputer(t *testing.T) {
	f := computer{}.Facts()
	t.Logf("%+v", f)
	if os.Getenv("GITHUB_ACTIONS") == "" {
		t.Skip("what is right is known of GitHub's machine only")
	}
	if !f.Admin || f.WSLForbidden || !f.Root && !f.Firmware {
		t.Errorf("%+v", f)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("ProgramFiles"), "WSL", "wsl.exe")); (err == nil) != (f.WSL != "") {
		t.Errorf("WSL %q, its file: %v", f.WSL, err)
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, `Software\Policies\WSL`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	defer k.DeleteValue("AllowWSL")
	if err := k.SetDWordValue("AllowWSL", 0); err != nil {
		t.Fatal(err)
	}
	if !(computer{}).Facts().WSLForbidden {
		t.Error("the company's rule is not seen")
	}
	// It is the rule WSL itself goes by.
	if f.WSL != "" {
		out, err := runWSL(t.Context(), nil, "--list", "--verbose")
		t.Log(out, err)
		if err == nil || diagnose(err.Error()+out, nil).Code != WSLForbidden {
			t.Errorf("%q %v", out, err)
		}
	}
}
