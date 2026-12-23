package run

import (
	"os/exec"
	"strconv"
	"time"
)

// EndTree makes a command's cancelled context end what it started too, not itself alone: docker
// compose is a program docker starts, and goes on when only docker is killed.
func EndTree(cmd *exec.Cmd) {
	cmd.WaitDelay = 10 * time.Second
	cmd.Cancel = func() error {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		hideWindow(kill)
		if kill.Run() == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}
