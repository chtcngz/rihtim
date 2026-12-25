package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/hostterm"
	"github.com/chtcngz/rihtim/internal/i18n"
)

// Host terminals: local OS shells (PowerShell, cmd, Git Bash, WSL, zsh, bash…) running in the
// workspace directory over a real PTY/ConPTY. Output arrives as hostterm:data events ({id, data}:
// base64) and exit arrives as hostterm:exit ({id, code, error}).

var hostTerms = struct {
	sync.Mutex
	next int
	m    map[string]*hostterm.Session
}{m: map[string]*hostterm.Session{}}

// HostTerminalInfo describes a newly started local shell session.
type HostTerminalInfo struct {
	ID        string `json:"id"`
	ShellID   string `json:"shellId"`
	ShellName string `json:"shellName"`
	Dir       string `json:"dir"`
}

func (a *App) defaultHostDir(dir string) string {
	if d := strings.TrimSpace(dir); d != "" {
		return d
	}
	if s, err := a.current(); err == nil && s.Root != "" {
		return config.ProjectDir(s.Root)
	}
	return ""
}

// HostShells returns the shells detected on this computer in preference order.
func (a *App) HostShells() []hostterm.Shell {
	return hostterm.AvailableShells()
}

// HostTerminalOpen starts a local host shell in the workspace directory (or o.Dir) and streams its
// output over hostterm:data / hostterm:exit events.
func (a *App) HostTerminalOpen(o hostterm.Options) (HostTerminalInfo, error) {
	o.Dir = a.defaultHostDir(o.Dir)
	s, err := hostterm.Start(o)
	if err != nil {
		return HostTerminalInfo{}, err
	}

	hostTerms.Lock()
	hostTerms.next++
	id := fmt.Sprintf("hterm%d", hostTerms.next)
	hostTerms.m[id] = s
	hostTerms.Unlock()

	go func() {
		buf := make([]byte, 32<<10)
		var readErr error
		for {
			n, err := s.Read(buf)
			if n > 0 {
				emit(a.ctx, "hostterm:data", map[string]string{
					"id":   id,
					"data": base64.StdEncoding.EncodeToString(buf[:n]),
				})
			}
			if err != nil {
				readErr = err
				break
			}
		}
		hostTerms.Lock()
		_, open := hostTerms.m[id]
		delete(hostTerms.m, id)
		hostTerms.Unlock()

		_ = s.Close()
		code := s.ExitCode()
		msg := ""
		if open && code < 0 && readErr != nil && !errors.Is(readErr, io.EOF) {
			msg = i18n.Error(readErr.Error())
		}
		emit(a.ctx, "hostterm:exit", map[string]any{
			"id":    id,
			"code":  code,
			"error": msg,
		})
	}()

	sh := s.Shell()
	return HostTerminalInfo{
		ID:        id,
		ShellID:   sh.ID,
		ShellName: sh.Name,
		Dir:       s.Dir(),
	}, nil
}

func hostSession(id string) *hostterm.Session {
	hostTerms.Lock()
	defer hostTerms.Unlock()
	return hostTerms.m[id]
}

// HostTerminalInput forwards keystrokes or pasted text to a local shell session.
func (a *App) HostTerminalInput(id, data string) error {
	s := hostSession(id)
	if s == nil {
		return fmt.Errorf("the terminal has ended")
	}
	_, err := s.Write([]byte(data))
	return err
}

// HostTerminalResize updates the PTY/ConPTY viewport dimensions.
func (a *App) HostTerminalResize(id string, cols, rows int) error {
	if s := hostSession(id); s != nil {
		return s.Resize(cols, rows)
	}
	return nil
}

// HostTerminalClose ends a local shell session and its child process tree.
func (a *App) HostTerminalClose(id string) {
	hostTerms.Lock()
	s := hostTerms.m[id]
	delete(hostTerms.m, id)
	hostTerms.Unlock()
	if s != nil {
		_ = s.Close()
	}
}

// OpenExternalTerminal launches the user's system terminal application in the workspace directory.
func (a *App) OpenExternalTerminal(dir, shell string) error {
	return hostterm.OpenExternal(a.defaultHostDir(dir), shell)
}

func closeAllHostTerminals() {
	hostTerms.Lock()
	sessions := make([]*hostterm.Session, 0, len(hostTerms.m))
	for id, s := range hostTerms.m {
		sessions = append(sessions, s)
		delete(hostTerms.m, id)
	}
	hostTerms.Unlock()
	for _, s := range sessions {
		_ = s.Close()
	}
}
