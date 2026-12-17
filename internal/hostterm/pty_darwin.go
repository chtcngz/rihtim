//go:build darwin

package hostterm

import (
	"bytes"
	"fmt"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openSlaveName(mfd int) (string, error) {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(mfd), unix.TIOCPTYGRANT, 0); errno != 0 {
		return "", fmt.Errorf("grant pty: %w", errno)
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(mfd), unix.TIOCPTYUNLK, 0); errno != 0 {
		return "", fmt.Errorf("unlock pty: %w", errno)
	}
	var buf [128]byte
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(mfd), unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", fmt.Errorf("get pty name: %w", errno)
	}
	if i := bytes.IndexByte(buf[:], 0); i >= 0 {
		return string(buf[:i]), nil
	}
	return string(buf[:]), nil
}

func openExternalOS(dir string, _ *Shell) error {
	return exec.Command("open", "-a", "Terminal", dir).Start()
}
