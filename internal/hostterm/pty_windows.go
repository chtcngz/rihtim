//go:build windows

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
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	procUpdateProcThreadAttribute = modKernel32.NewProc("UpdateProcThreadAttribute")
)

// psPromptInit replaces PowerShell's verbose default prompt ("PS C:\Users\...\very\long\path>")
// with a compact, Warp-colored prompt showing the active workspace folder (or parent\leaf), git
// branch when inside a repo, and green/red status chevron — while preserving any custom prompt
// already installed in the user's PowerShell profile (e.g. Starship or Oh My Posh).
const psPromptInit = `try { $u = New-Object System.Text.UTF8Encoding $false; [Console]::OutputEncoding = $u; [Console]::InputEncoding = $u } catch {}; ` +
	`$def = (Get-Command prompt -ErrorAction SilentlyContinue).Definition; ` +
	`if (-not $def -or $def -like '*CurrentLocation*') { ` +
	`function global:prompt { ` +
	`$ok = $?; $e = [char]27; $p = $PWD.Path; $r = $env:RIHTIM_WORKSPACE_DIR; ` +
	`if ($r -and $p.Equals($r, [StringComparison]::OrdinalIgnoreCase)) { $d = Split-Path -Leaf $p } ` +
	`elseif ($r -and $p.StartsWith($r + '\', [StringComparison]::OrdinalIgnoreCase)) { $d = (Split-Path -Leaf $r) + '\' + $p.Substring($r.Length + 1) } ` +
	`elseif ($HOME -and $p.Equals($HOME, [StringComparison]::OrdinalIgnoreCase)) { $d = '~' } ` +
	`else { $l = Split-Path -Leaf $p; $pr = Split-Path -Parent $p; $pl = if ($pr) { Split-Path -Leaf $pr } else { '' }; $d = if ($pl -and $pl -ne $p) { "$pl\$l" } elseif ($l) { $l } else { $p } }; ` +
	`if (-not $d) { $d = $p }; ` +
	`$b = ''; $cur = $p; ` +
	`for ($i = 0; $i -lt 6 -and $cur; $i++) { ` +
	`$hf = Join-Path $cur '.git\HEAD'; ` +
	`if (Test-Path -LiteralPath $hf -PathType Leaf) { ` +
	`$ln = Get-Content -LiteralPath $hf -TotalCount 1 -ErrorAction SilentlyContinue; ` +
	`if ($ln -match '^ref:\s*refs/heads/(.+)$') { $b = " $e[35m($($Matches[1]))$e[0m" } ` +
	`elseif ($ln -and $ln.Length -ge 7) { $b = " $e[35m($($ln.Substring(0,7)))$e[0m" }; ` +
	`break }; ` +
	`$nxt = Split-Path -Parent $cur; if ($nxt -eq $cur) { break }; $cur = $nxt }; ` +
	`$ac = if ($ok) { '1;32' } else { '1;31' }; ` +
	`"$e[1;36m$d$e[0m$b $e[${ac}m>$e[0m " } }`

// Session is an active Windows ConPTY shell session.
type Session struct {
	shell  Shell
	dir    string
	hpc    windows.Handle
	inW    *os.File
	outR   *os.File
	proc   windows.Handle
	thread windows.Handle
	job    windows.Handle

	mu       sync.Mutex
	closed   bool
	exitCode int
	done     chan struct{}
}

func (s *Session) Shell() Shell { return s.shell }
func (s *Session) Dir() string  { return s.dir }

func (s *Session) Read(p []byte) (int, error) {
	n, err := s.outR.Read(p)
	if err != nil {
		return n, err
	}
	return n, nil
}

func (s *Session) Write(p []byte) (int, error) {
	return s.inW.Write(p)
}

func (s *Session) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.hpc == 0 {
		return nil
	}
	cols, rows = clampSize(cols, rows)
	coord := windows.Coord{X: int16(cols), Y: int16(rows)}
	return windows.ResizePseudoConsole(s.hpc, coord)
}

// ExitCode returns the child process's exit code once it has finished, or -1 if unavailable.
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
	hpc := s.hpc
	s.hpc = 0
	job := s.job
	s.job = 0
	s.mu.Unlock()

	if s.inW != nil {
		_ = s.inW.Close()
	}
	// ClosePseudoConsole flushes and closes the output side, unblocking pending reads.
	if hpc != 0 {
		windows.ClosePseudoConsole(hpc)
	}
	// Closing the Job Object with KILL_ON_JOB_CLOSE terminates the shell and any child tree cleanly.
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
	if s.outR != nil {
		_ = s.outR.Close()
	}
	return nil
}

func startPTY(sh Shell, dir string, cols, rows int) (*Session, error) {
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("create input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		_ = windows.CloseHandle(inR)
		_ = windows.CloseHandle(inW)
		return nil, fmt.Errorf("create output pipe: %w", err)
	}

	var hpc windows.Handle
	coord := windows.Coord{X: int16(cols), Y: int16(rows)}
	if err := windows.CreatePseudoConsole(coord, inR, outW, 0, &hpc); err != nil {
		_ = windows.CloseHandle(inR)
		_ = windows.CloseHandle(inW)
		_ = windows.CloseHandle(outR)
		_ = windows.CloseHandle(outW)
		return nil, fmt.Errorf("create pseudo console (requires Windows 10 1809+): %w", err)
	}

	// Prepare startup info attaching the child process to our ConPTY handle.
	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		closeHandles(inR, inW, outR, outW)
		return nil, fmt.Errorf("allocate attribute list: %w", err)
	}
	defer attrList.Delete()

	// Per Microsoft ConPTY specification, lpValue for PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE is the HPCON handle value itself.
	r1, _, callErr := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(attrList.List())),
		0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if r1 == 0 {
		windows.ClosePseudoConsole(hpc)
		closeHandles(inR, inW, outR, outW)
		return nil, fmt.Errorf("attach pseudo console attribute: %w", callErr)
	}

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	// Setting STARTF_USESTDHANDLES with zero handles prevents CreateProcess from inheriting
	// non-console redirected pipes from the parent process, forcing the child to bind to ConPTY.
	if os.Getenv("RIHTIM_HT_EXP_NOSTD") == "" {
		si.Flags = windows.STARTF_USESTDHANDLES
	}
	si.ProcThreadAttributeList = attrList.List()

	args := append([]string{sh.Path}, sh.Args...)
	extraEnv := []string{
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"RIHTIM_WORKSPACE_DIR=" + dir,
		"PROMPT_DIRTRIM=2",
	}
	switch sh.ID {
	case "pwsh", "powershell":
		args = []string{
			sh.Path, "-NoLogo", "-NoExit", "-Command",
			"Invoke-Expression $env:RIHTIM_PS_INIT; Remove-Item Env:RIHTIM_PS_INIT -ErrorAction SilentlyContinue",
		}
		extraEnv = append(extraEnv, "RIHTIM_PS_INIT="+psPromptInit)
	case "cmd":
		extraEnv = append(extraEnv, "PROMPT=$E[1;36m$P$E[0m$_$E[1;32m$G$E[0m ")
	case "wsl":
		args = []string{sh.Path, "--cd", dir}
	}
	cmdLineStr := buildWindowsCmdLine(args)
	cmdLine, err := windows.UTF16PtrFromString(cmdLineStr)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		closeHandles(inR, inW, outR, outW)
		return nil, err
	}
	workDir, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		closeHandles(inR, inW, outR, outW)
		return nil, err
	}

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	envBlock := buildWindowsEnvBlock(append(os.Environ(), extraEnv...))
	err = windows.CreateProcess(
		nil,
		cmdLine,
		nil,
		nil,
		false,
		flags,
		envBlock,
		workDir,
		&si.StartupInfo,
		&pi,
	)
	// ConPTY holds its own references to inR and outW; close our copies so EOF propagates when ConPTY closes.
	_ = windows.CloseHandle(inR)
	_ = windows.CloseHandle(outW)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		closeHandles(inW, outR)
		return nil, fmt.Errorf("start %s: %w", sh.Name, err)
	}

	job := attachKillOnCloseJob(pi.Process)

	sess := &Session{
		shell:    sh,
		dir:      dir,
		hpc:      hpc,
		inW:      os.NewFile(uintptr(inW), "conpty-in"),
		outR:     os.NewFile(uintptr(outR), "conpty-out"),
		proc:     pi.Process,
		thread:   pi.Thread,
		job:      job,
		exitCode: -1,
		done:     make(chan struct{}),
	}

	// Watch the child process: once it exits on its own (e.g. user types "exit"), record its exit code
	// and close ConPTY so outR returns io.EOF cleanly.
	go func() {
		defer close(sess.done)
		_, _ = windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		var code uint32
		if err := windows.GetExitCodeProcess(pi.Process, &code); err == nil {
			sess.mu.Lock()
			sess.exitCode = int(code)
			sess.mu.Unlock()
		}
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)

		// Give conhost.exe a brief moment to flush the process's final screen buffer writes
		// into the VT output pipe before closing the pseudo console.
		time.Sleep(80 * time.Millisecond)

		sess.mu.Lock()
		hpcToClose := sess.hpc
		sess.hpc = 0
		jobToClose := sess.job
		sess.job = 0
		sess.mu.Unlock()
		if hpcToClose != 0 {
			windows.ClosePseudoConsole(hpcToClose)
		}
		if jobToClose != 0 {
			_ = windows.CloseHandle(jobToClose)
		}
	}()

	return sess, nil
}

func attachKillOnCloseJob(proc windows.Handle) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil || job == 0 {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

func closeHandles(hs ...windows.Handle) {
	for _, h := range hs {
		if h != 0 && h != windows.InvalidHandle {
			_ = windows.CloseHandle(h)
		}
	}
}

func buildWindowsCmdLine(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = syscall.EscapeArg(a)
	}
	return strings.Join(parts, " ")
}

func buildWindowsEnvBlock(env []string) *uint16 {
	// Deduplicate keys case-insensitively (last wins so our TERM/COLORTERM take effect).
	seen := make(map[string]int, len(env))
	out := make([]string, 0, len(env))
	for _, kv := range env {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			continue
		}
		k := strings.ToUpper(kv[:i])
		if idx, ok := seen[k]; ok {
			out[idx] = kv
		} else {
			seen[k] = len(out)
			out = append(out, kv)
		}
	}
	var block []uint16
	for _, kv := range out {
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			continue
		}
		block = append(block, u...)
	}
	block = append(block, 0)
	return &block[0]
}

func detectShells() []Shell {
	var out []Shell
	add := func(id, name, p string, args ...string) {
		if p == "" {
			return
		}
		if _, err := os.Stat(p); err != nil {
			return
		}
		out = append(out, Shell{ID: id, Name: name, Path: p, Args: args})
	}

	// PowerShell 7 (pwsh)
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		add("pwsh", "PowerShell 7", p, "-NoLogo")
	} else {
		for _, cand := range []string{
			filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "pwsh.exe"),
		} {
			if _, err := os.Stat(cand); err == nil {
				add("pwsh", "PowerShell 7", cand, "-NoLogo")
				break
			}
		}
	}

	// Windows PowerShell 5.1
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		add("powershell", "Windows PowerShell", p, "-NoLogo")
	}

	// Command Prompt
	cmdPath := os.Getenv("COMSPEC")
	if cmdPath == "" {
		cmdPath, _ = exec.LookPath("cmd.exe")
	}
	add("cmd", "Command Prompt", cmdPath)

	// Git Bash (common install paths + PATH fallback)
	gitBashCands := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Git", "bin", "bash.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"),
	}
	if gitExe, err := exec.LookPath("git.exe"); err == nil {
		// git.exe is usually in <Git>\cmd\git.exe or <Git>\bin\git.exe
		gitRoot := filepath.Dir(filepath.Dir(gitExe))
		gitBashCands = append([]string{filepath.Join(gitRoot, "bin", "bash.exe")}, gitBashCands...)
	}
	for _, cand := range gitBashCands {
		if cand != "" {
			if _, err := os.Stat(cand); err == nil {
				add("gitbash", "Git Bash", cand, "--login", "-i")
				break
			}
		}
	}

	// WSL
	if p, err := exec.LookPath("wsl.exe"); err == nil {
		add("wsl", "WSL", p)
	}

	return out
}

func openExternalOS(dir string, chosen *Shell) error {
	// Prefer Windows Terminal when installed.
	if wt, err := exec.LookPath("wt.exe"); err == nil {
		args := []string{"-d", dir}
		if chosen != nil {
			if chosen.ID == "wsl" {
				args = append(args, chosen.Path, "--cd", dir)
			} else {
				args = append(args, chosen.Path)
				args = append(args, chosen.Args...)
			}
		}
		cmd := exec.Command(wt, args...)
		return cmd.Start()
	}

	// Fallback: open the chosen (or default) shell in a standalone console window.
	sh := Shell{}
	if chosen != nil {
		sh = *chosen
	} else {
		var err error
		sh, err = ResolveShell("auto")
		if err != nil {
			return err
		}
	}
	var args []string
	switch sh.ID {
	case "pwsh", "powershell":
		args = []string{"/c", "start", "", "/D", dir, sh.Path, "-NoLogo", "-NoExit"}
	case "wsl":
		args = []string{"/c", "start", "", "/D", dir, sh.Path, "--cd", dir}
	default:
		args = append([]string{"/c", "start", "", "/D", dir, sh.Path}, sh.Args...)
	}
	cmd := exec.Command("cmd.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

var _ io.ReadWriteCloser = (*Session)(nil)
