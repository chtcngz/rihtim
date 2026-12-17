// Package hostterm runs interactive local system shells (PowerShell, cmd, Git Bash, WSL, zsh, bash)
// inside a native pseudo-terminal (Windows ConPTY or Unix PTY) with no external console window,
// and can also open an external OS terminal in a workspace folder when the user prefers.
package hostterm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Shell describes an installed shell available on this machine.
type Shell struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Path string   `json:"path"`
	Args []string `json:"-"`
}

// Options configures a new local terminal session.
type Options struct {
	Dir   string `json:"dir"`
	Shell string `json:"shell"` // "auto" or a Shell.ID
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

// AvailableShells returns the interactive shells installed on this machine, best default first.
func AvailableShells() []Shell {
	return detectShells()
}

// ResolveShell resolves "auto" (or "") to the preferred installed shell, or matches a specific Shell.ID.
func ResolveShell(id string) (Shell, error) {
	shells := detectShells()
	if len(shells) == 0 {
		return Shell{}, fmt.Errorf("no interactive shell found on this computer")
	}
	id = strings.TrimSpace(strings.ToLower(id))
	if id == "" || id == "auto" {
		return shells[0], nil
	}
	for _, s := range shells {
		if strings.ToLower(s.ID) == id {
			return s, nil
		}
	}
	return shells[0], nil
}

// resolveDir picks a valid existing directory, falling back to the user's home directory.
func resolveDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		if info, err := os.Stat(dir); err == nil {
			if !info.IsDir() {
				dir = filepath.Dir(dir)
			}
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

func clampSize(cols, rows int) (int, int) {
	if cols < 20 {
		cols = 100
	}
	if cols > 500 {
		cols = 500
	}
	if rows < 5 {
		rows = 28
	}
	if rows > 200 {
		rows = 200
	}
	return cols, rows
}

// Start opens a new interactive local shell inside a pseudo-terminal in o.Dir.
func Start(o Options) (*Session, error) {
	sh, err := ResolveShell(o.Shell)
	if err != nil {
		return nil, err
	}
	dir := resolveDir(o.Dir)
	cols, rows := clampSize(o.Cols, o.Rows)
	return startPTY(sh, dir, cols, rows)
}

// OpenExternal launches the operating system's native terminal in dir (non-blocking).
func OpenExternal(dir, shellID string) error {
	dir = resolveDir(dir)
	shellID = strings.TrimSpace(strings.ToLower(shellID))
	var chosen *Shell
	if shellID != "" && shellID != "auto" {
		if sh, err := ResolveShell(shellID); err == nil {
			chosen = &sh
		}
	}
	return openExternalOS(dir, chosen)
}
