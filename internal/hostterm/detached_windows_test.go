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
)

// The desktop app is a GUI program: it has no console of its own. A shell started under ConPTY
// from such a process must still write to the pseudo console, not open a console window of its
// own. A test binary started with DETACHED_PROCESS has no console either, so it stands in for it.
func TestShellFromProcessWithoutConsole(t *testing.T) {
	if os.Getenv("RIHTIM_HT_DETACHED_CHILD") != "" {
		t.Skip("child run")
	}
	for _, shell := range []string{"cmd", "powershell"} {
		for _, nostd := range []string{"", "1"} {
			name := shell + "/nostd=" + nostd
			t.Run(name, func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "out.txt")
				cmd := exec.Command(os.Args[0], "-test.run=^TestDetachedChild$", "-test.v")
				cmd.Env = append(os.Environ(), "RIHTIM_HT_DETACHED_CHILD="+out, "RIHTIM_HT_SHELL="+shell, "RIHTIM_HT_EXP_NOSTD="+nostd)
				cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008} // DETACHED_PROCESS
				log, _ := cmd.CombinedOutput()
				got, _ := os.ReadFile(out)
				t.Logf("child log:\n%s\nresult: %q", log, got)
				if !strings.Contains(string(got), "MARK_OK") {
					t.Errorf("shell output did not reach the pseudo console")
				}
			})
		}
	}
}

func TestDetachedChild(t *testing.T) {
	out := os.Getenv("RIHTIM_HT_DETACHED_CHILD")
	if out == "" {
		t.Skip("only run by TestShellFromProcessWithoutConsole")
	}
	sess, err := Start(Options{Dir: t.TempDir(), Shell: os.Getenv("RIHTIM_HT_SHELL"), Cols: 100, Rows: 30})
	if err != nil {
		os.WriteFile(out, []byte("start error: "+err.Error()), 0o644)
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
	time.Sleep(3 * time.Second)
	line := "echo MARK_\"OK\"\r\n"
	if os.Getenv("RIHTIM_HT_SHELL") == "cmd" {
		line = "echo MARK_^OK\r\n"
	}
	sess.Write([]byte(line))
	time.Sleep(3 * time.Second)
	sess.Write([]byte("exit\r\n"))
	select {
	case <-done:
	case <-time.After(8 * time.Second):
	}
	os.WriteFile(out, buf.Bytes(), 0o644)
}
