//go:build linux

package hostterm

import (
	"fmt"
	"os/exec"

	"golang.org/x/sys/unix"
)

func openSlaveName(mfd int) (string, error) {
	if err := unix.IoctlSetPointerInt(mfd, unix.TIOCSPTLCK, 0); err != nil {
		return "", fmt.Errorf("unlock pty: %w", err)
	}
	n, err := unix.IoctlGetInt(mfd, unix.TIOCGPTN)
	if err != nil {
		return "", fmt.Errorf("get pty number: %w", err)
	}
	return fmt.Sprintf("/dev/pts/%d", n), nil
}

func openExternalOS(dir string, _ *Shell) error {
	cands := [][]string{
		{"x-terminal-emulator"},
		{"gnome-terminal", "--working-directory=" + dir},
		{"konsole", "--workdir", dir},
		{"xfce4-terminal", "--working-directory=" + dir},
		{"alacritty", "--working-directory", dir},
		{"kitty", "--directory", dir},
		{"wezterm", "start", "--cwd", dir},
		{"xterm"},
	}
	for _, c := range cands {
		p, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(p, c[1:]...)
		cmd.Dir = dir
		return cmd.Start()
	}
	return fmt.Errorf("no terminal emulator found in PATH")
}
