// Package run starts the external programs rihtim drives (docker, git) the same way everywhere.
package run

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// Command is exec.CommandContext with no console window of its own on Windows: the desktop app has
// no console, and every docker call would flash one.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	return cmd
}

// Output runs a command and returns its standard output; the error carries its standard error.
func Output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := Command(ctx, name, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), Error(name, args, err, stderr.String())
	}
	return stdout.String(), nil
}

// Stream runs a command with its output going to out as it comes.
func Stream(ctx context.Context, dir string, out io.Writer, name string, args ...string) error {
	cmd := Command(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return Error(name, args, err, "")
	}
	return nil
}

func Error(name string, args []string, err error, stderr string) error {
	line := name + " " + strings.Join(args, " ")
	if len(line) > 120 {
		line = line[:117] + "..."
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%s: %w: %s", line, err, msg)
	}
	return fmt.Errorf("%s: %w", line, err)
}
