package hostterm

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAvailableShellsAndResolve(t *testing.T) {
	shells := AvailableShells()
	if len(shells) == 0 {
		t.Fatal("expected at least one installed shell")
	}
	sh, err := ResolveShell("auto")
	if err != nil {
		t.Fatalf("ResolveShell(auto): %v", err)
	}
	if sh.Path == "" {
		t.Fatalf("resolved shell has empty path: %+v", sh)
	}
}

func TestStartResizeAndExitInWorkspaceDir(t *testing.T) {
	dir := t.TempDir()
	shellID := "auto"
	if runtime.GOOS == "windows" {
		// Use cmd for fast deterministic CI/unit timing; also verify PowerShell is detected when installed.
		shellID = "cmd"
	}
	sess, err := Start(Options{Dir: dir, Shell: shellID, Cols: 90, Rows: 24})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sess.Close()

	if err := sess.Resize(110, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}

	var out bytes.Buffer
	doneRead := make(chan struct{})
	go func() {
		defer close(doneRead)
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				out.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	cmdText := "pwd && echo RIHTIM_PTY_OK && exit 0\n"
	if runtime.GOOS == "windows" {
		cmdText = "cd & echo RIHTIM_PTY_OK & exit 0\r\n"
	}
	if _, err := sess.Write([]byte(cmdText)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	select {
	case <-doneRead:
	case <-time.After(10 * time.Second):
		sess.Close()
		t.Fatalf("timed out waiting for PTY output; captured so far:\n%s", out.String())
	}

	got := out.String()
	if !strings.Contains(got, "RIHTIM_PTY_OK") {
		t.Fatalf("expected RIHTIM_PTY_OK in PTY output, got: %q", got)
	}
	// Verify the shell actually started inside our temp workspace directory.
	if !strings.Contains(strings.ToLower(got), strings.ToLower(dir)) {
		t.Fatalf("expected working directory %q in PTY output, got: %q", dir, got)
	}
	if code := sess.ExitCode(); code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
}

func TestPowerShellInWorkspaceDir(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only PowerShell ConPTY check")
	}
	sh, err := ResolveShell("powershell")
	if err != nil {
		t.Skipf("powershell not installed: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "compose-sample")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	// Wide enough that the PS_OK line with the long temp path is not wrapped.
	sess, err := Start(Options{Dir: dir, Shell: sh.ID, Cols: 400, Rows: 28})
	if err != nil {
		t.Fatalf("Start powershell: %v", err)
	}
	defer sess.Close()

	var out bytes.Buffer
	doneRead := make(chan struct{})
	go func() {
		defer close(doneRead)
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				out.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	if _, err := sess.Write([]byte("Write-Output \"PS_OK:$((Get-Location).Path)\"; exit 0\r\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	select {
	case <-doneRead:
	case <-time.After(15 * time.Second):
		sess.Close()
		t.Fatalf("timed out waiting for PowerShell PTY output; captured: %q", out.String())
	}

	got := out.String()
	if !strings.Contains(got, "PS_OK:") {
		t.Fatalf("expected PS_OK: in PowerShell PTY output, got: %q", got)
	}
	// PowerShell prints the long form of the temp path (C:\Users\runneradmin\...) where Go may give
	// its 8.3 short form (C:\Users\RUNNER~1\...): compare the part below the temp folder.
	tail := strings.ToLower(strings.TrimPrefix(dir, filepath.Dir(filepath.Dir(filepath.Dir(dir)))))
	if !strings.Contains(strings.ToLower(got), tail) {
		t.Fatalf("expected working directory %q in PowerShell PTY output, got: %q", dir, got)
	}
	if strings.Contains(got, "PS "+dir) {
		t.Fatalf("expected compact prompt instead of verbose 'PS <fullpath>', got: %q", got)
	}
	if !strings.Contains(got, "compose-sample") {
		t.Fatalf("expected workspace folder name in compact prompt, got: %q", got)
	}
	if code := sess.ExitCode(); code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
}
