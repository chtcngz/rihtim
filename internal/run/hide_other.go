//go:build !windows

package run

import "os/exec"

func hideWindow(*exec.Cmd) {}
