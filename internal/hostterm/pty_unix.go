//go:build !windows

package hostterm

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// Session is an active Unix PTY shell session.
type Session struct {
	shell  Shell
	dir    string
	master *os.File
	cmd    *exec.Cmd

	mu       sync.Mutex
	closed   bool
	exitCode int
	done     chan struct{}
}

func (s *Session) Shell() Shell { return s.shell }
func (s *Session) Dir() string  { return s.dir }

func (s *Session) Read(p []byte) (int, error) {
	return s.master.Read(p)
}

func (s *Session) Write(p []byte) (int, error) {
	return s.master.Write(p)
}

func (s *Session) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.master == nil {
		return nil
	}
	cols, rows = clampSize(cols, rows)
	ws := &unix.Winsize{Row: uint16(rows), Col: uint16(cols)}
	return unix.IoctlSetWinsize(int(s.master.Fd()), unix.TIOCSWINSZ, ws)
}

func (s *Session) ExitCode() int {
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	pid := 0
	if s.cmd != nil && s.cmd.Process != nil {
		pid = s.cmd.Process.Pid
	}
	s.mu.Unlock()

	if pid > 0 {
		// Kill the entire foreground process group cleanly.
		_ = unix.Kill(-pid, unix.SIGHUP)
		_ = unix.Kill(-pid, unix.SIGKILL)
	}
	if s.master != nil {
		_ = s.master.Close()
	}
	return nil
}

func startPTY(sh Shell, dir string, cols, rows int) (*Session, error) {
	mfd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	sname, err := openSlaveName(mfd)
	if err != nil {
		_ = unix.Close(mfd)
		return nil, err
	}
	sfd, err := unix.Open(sname, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Close(mfd)
		return nil, fmt.Errorf("open slave pty %s: %w", sname, err)
	}

	ws := &unix.Winsize{Row: uint16(rows), Col: uint16(cols)}
	_ = unix.IoctlSetWinsize(mfd, unix.TIOCSWINSZ, ws)

	master := os.NewFile(uintptr(mfd), "pty-master")
	slave := os.NewFile(uintptr(sfd), sname)

	cmd := exec.Command(sh.Path, sh.Args...)
	cmd.Dir = dir
	cmd.Env = append(
		os.Environ(),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"RIHTIM_WORKSPACE_DIR="+dir,
		"PROMPT_DIRTRIM=2",
	)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, fmt.Errorf("start %s: %w", sh.Name, err)
	}
	// Close the parent's slave fd so master reads EOF once the child exits.
	_ = slave.Close()

	sess := &Session{
		shell:    sh,
		dir:      dir,
		master:   master,
		cmd:      cmd,
		exitCode: -1,
		done:     make(chan struct{}),
	}

	go func() {
		defer close(sess.done)
		err := cmd.Wait()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = -1
			}
		}
		sess.mu.Lock()
		sess.exitCode = code
		sess.mu.Unlock()
	}()

	return sess, nil
}

func detectShells() []Shell {
	var out []Shell
	seen := map[string]bool{}
	add := func(id, name, p string, args ...string) {
		if p == "" {
			return
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = p
		}
		if seen[real] {
			return
		}
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			return
		}
		seen[real] = true
		out = append(out, Shell{ID: id, Name: name, Path: p, Args: args})
	}

	// User's login shell first ($SHELL).
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" {
		base := filepath.Base(envShell)
		add(base, fmt.Sprintf("Default (%s)", base), envShell, "-l")
	}
	for _, cand := range [][2]string{
		{"zsh", "Zsh"},
		{"bash", "Bash"},
		{"fish", "Fish"},
		{"sh", "POSIX sh"},
	} {
		if p, err := exec.LookPath(cand[0]); err == nil {
			var args []string
			if cand[0] != "sh" {
				args = []string{"-l"}
			}
			add(cand[0], cand[1], p, args...)
		}
	}
	return out
}

var _ io.ReadWriteCloser = (*Session)(nil)
