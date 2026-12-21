//go:build windows

package hostterm

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The desktop app is a GUI program: started from Explorer it has no console and no standard
// handles. A shell started under ConPTY from such a process must still write to the pseudo
// console, never open a console window of its own. The test binary, started again with
// DETACHED_PROCESS and with its standard handles cleared, stands in for it.
func TestShellFromProcessWithoutConsole(t *testing.T) {
	if os.Getenv("RIHTIM_HT_DETACHED_CHILD") != "" {
		t.Skip("child run")
	}
	for _, shell := range []string{"cmd", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := ResolveShell(shell); err != nil {
				t.Skip(err)
			}
			out := filepath.Join(t.TempDir(), "out.txt")
			cmd := exec.Command(os.Args[0], "-test.run=^TestDetachedChild$")
			cmd.Env = append(os.Environ(), "RIHTIM_HT_DETACHED_CHILD="+out, "RIHTIM_HT_SHELL="+shell)
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
			log, _ := cmd.CombinedOutput()
			got, _ := os.ReadFile(out)
			if !strings.Contains(string(got), "MARK_OK") {
				t.Fatalf("the shell's output did not reach the pseudo console\nchild: %s\noutput: %q", log, got)
			}
		})
	}
}

func TestDetachedChild(t *testing.T) {
	out := os.Getenv("RIHTIM_HT_DETACHED_CHILD")
	if out == "" {
		t.Skip("run by TestShellFromProcessWithoutConsole")
	}
	windows.SetStdHandle(windows.STD_INPUT_HANDLE, 0)
	windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, 0)
	windows.SetStdHandle(windows.STD_ERROR_HANDLE, 0)

	shell := os.Getenv("RIHTIM_HT_SHELL")
	sess, err := Start(Options{Dir: t.TempDir(), Shell: shell, Cols: 100, Rows: 30})
	if err != nil {
		os.WriteFile(out, []byte("start: "+err.Error()), 0o644)
		return
	}
	defer sess.Close()
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 4096)
		for {
			n, err := sess.Read(b)
			buf.Write(b[:n])
			if err != nil {
				return
			}
		}
	}()
	// Typed as MARK_^OK (cmd) or MARK_"OK" (PowerShell), so only the shell's own output reads MARK_OK.
	line := "echo MARK_\"OK\"; exit\r\n"
	if shell == "cmd" {
		line = "echo MARK_^OK & exit\r\n"
	}
	time.Sleep(time.Second)
	sess.Write([]byte(line))
	select {
	case <-done:
	case <-time.After(15 * time.Second):
	}
	os.WriteFile(out, buf.Bytes(), 0o644)
}
