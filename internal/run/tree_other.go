//go:build !windows

package run

import (
	"os/exec"
	"syscall"
	"time"
)

// EndTree makes a command's cancelled context end what it started too, not itself alone: docker
// compose is a program docker starts, and goes on when only docker is killed. They are asked as
// Ctrl+C asks them, and killed when they have not ended in a while.
func EndTree(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.WaitDelay = 10 * time.Second
	cmd.Cancel = func() error {
		group := -cmd.Process.Pid
		// A group that has ended by then is no longer there to be killed.
		time.AfterFunc(8*time.Second, func() { _ = syscall.Kill(group, syscall.SIGKILL) })
		return syscall.Kill(group, syscall.SIGINT)
	}
}
