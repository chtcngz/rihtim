package ownengine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"github.com/shirou/gopsutil/v4/host"
	psnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/chtcngz/rihtim/internal/run"
)

// HelperFlag is what the app is run with to be the helper.
const HelperFlag = "--engine-helper"

// TryFlag is what the app is run with to see whether it may run: it ends at once.
const TryFlag = "--engine-try"

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "RihtimEngine"
	envKey   = "Environment"
)

func dialPipe(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, path)
}

// listen opens a pipe that only this user (and Windows itself) can open: whoever speaks to Docker can
// do anything on the computer. Message mode carries the end of one direction.
func listen(path string) (net.Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;SY)",
		MessageMode:        true, InputBufferSize: 64 << 10, OutputBufferSize: 64 << 10,
	})
}

func helperExe() string { return filepath.Join(Dir(), "rihtim-engine.exe") }

// Launch has the helper of this app run: put in its place (a copy, so that an update of the app does
// not find its file in use), started with Windows from now on, and started now. One of another version
// is replaced; the engine goes on meanwhile.
func Launch(ctx context.Context, app string) error {
	st := Status{}
	short, cancel := context.WithTimeout(ctx, 3*time.Second)
	runs := Ask(short, http.MethodGet, "/status", &st) == nil
	cancel()
	if runs && st.App == app {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if runs {
		_ = Ask(ctx, http.MethodPost, "/quit", nil)
		for end := time.Now().Add(10 * time.Second); Helping(ctx) && time.Now().Before(end); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !strings.EqualFold(self, helperExe()) {
		if err := copyFile(self, helperExe()); err != nil {
			return err
		}
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue(runValue, `"`+helperExe()+`" `+HelperFlag); err != nil {
		return err
	}
	cmd := exec.Command(helperExe(), HelperFlag)
	cmd.Dir = Dir()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := cmd.Start(); err != nil { // a job that lets none out
		cmd = exec.Command(helperExe(), HelperFlag)
		cmd.Dir = Dir()
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
		if err := cmd.Start(); err != nil {
			return blocked(err)
		}
	}
	gone := make(chan error, 1)
	go func() { gone <- cmd.Wait() }()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		if Helping(ctx) {
			return nil
		}
		select {
		case err := <-gone:
			return fmt.Errorf("Rıhtım's engine helper ended at once: %w", err)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return errors.New("Rıhtım's engine helper does not answer")
}

// RunHelper is the helper's program. desktop tells whether Docker Desktop is installed: its address is
// then left to it.
func RunHelper(app string, desktop func() bool) error {
	control, err := listen(controlPipe)
	if err != nil {
		return err // another one runs
	}
	defer control.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &Helper{App: app, Events: &Events{Path: filepath.Join(Dir(), "events.jsonl")},
		Connect: func(ctx context.Context) (Channel, error) { return connect(ctx) },
		End: func(ctx context.Context) error {
			_, err := runWSL(ctx, nil, "--terminate", Distro)
			return err
		},
		Owner: owner, Busy: busy,
		Pauses: []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second},
		Tick:   500 * time.Millisecond, Net: windowsNet(), Dir: Dir(),
		Room: diskRoom, RoomEvery: 2 * time.Second, Anew: endWSL}
	h.setUp()
	own, err := listen(Pipe)
	if err != nil {
		return err
	}
	defer own.Close()
	go http.Serve(own, h.proxy)
	go h.usual(ctx, desktop)
	go http.Serve(control, h.Control(cancel))
	h.Run(ctx)
	return nil
}

// diskRoom looks at the drive the engine's disk is on.
func diskRoom() (free, file int64, err error) {
	dir := diskFolder()
	f, err := os.Open(filepath.Join(dir, diskFile))
	if err == nil { // by its handle: a folder's list has the size of when it was opened
		st, e := f.Stat()
		f.Close()
		if err = e; err == nil {
			file = st.Size()
		}
	} else if st, e := os.Stat(filepath.Join(dir, diskFile)); e == nil {
		file, err = st.Size(), nil
	}
	if err != nil {
		return 0, 0, err
	}
	free, err = driveFree(dir)
	return free, file, err
}

func driveFree(dir string) (int64, error) {
	var n uint64
	p, err := windows.UTF16PtrFromString(filepath.VolumeName(dir) + `\\`)
	if err == nil {
		err = windows.GetDiskFreeSpaceEx(p, &n, nil, nil)
	}
	return int64(n), err
}

// endWSL ends WSL as a whole, where nobody else uses it.
func endWSL(ctx context.Context) error {
	if others := othersRun(ctx); len(others) > 0 {
		return fmt.Errorf("WSL has to be ended once to give the engine its disk back, and it is in use: %s", strings.Join(others, ", "))
	}
	_, err := runWSL(ctx, nil, "--shutdown")
	return err
}

// othersRun are the distributions that run beside the engine's.
func othersRun(ctx context.Context) []string {
	out, err := runWSL(ctx, nil, "--list", "--running", "--quiet")
	if err != nil { // it is an error for it that none runs
		return nil
	}
	return running(out)
}

// usual holds Docker's usual address while it is nobody else's.
func (h *Helper) usual(ctx context.Context, desktop func() bool) {
	var l *held
	set := func(on bool) { h.update(func(s *Status) { s.Usual = on }) }
	for {
		if there := desktop(); there && l != nil {
			l.letGo()
			l = nil
			set(false)
		} else if !there && l == nil {
			if got, err := listen(UsualPipe); err == nil {
				l = hold(got)
				go http.Serve(l, h.proxy)
				set(true)
			}
		}
		select {
		case <-ctx.Done():
			if l != nil {
				l.letGo()
			}
			return
		case <-time.After(10 * time.Second):
		}
	}
}

// connect starts the agent in the distribution. One of an older app is replaced first; where
// that runs already, it goes on until the engine is started again.
func connect(ctx context.Context) (Channel, error) {
	out, err := runWSL(ctx, nil, "-d", Distro, "-u", "root", "-e", "sha256sum", "/"+agentPath)
	if err != nil {
		return Channel{}, err
	}
	// One that cannot be replaced goes on with what it has.
	if program, err := AgentProgram(); err == nil && !strings.HasPrefix(out, fmt.Sprintf("%x", sha256.Sum256(program))) {
		_, _ = runWSL(ctx, bytes.NewReader(program), "-d", Distro, "-u", "root", "-e", "sh", "-c",
			"cat >/"+agentPath+".new && chmod 755 /"+agentPath+".new && mv /"+agentPath+".new /"+agentPath)
	}
	cmd := run.Command(context.Background(), "wsl.exe", "-d", Distro, "-u", "root", "-e", "/"+agentPath, "connect")
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		return Channel{}, err
	}
	from, to, err := os.Pipe()
	if err != nil {
		return Channel{}, err
	}
	said := &lastWords{}
	cmd.Stdout, cmd.Stderr = to, said
	err = cmd.Start()
	to.Close()
	if err != nil {
		from.Close()
		return Channel{}, err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	return Channel{&wslConn{in: in, out: from, cmd: cmd, done: done}, func() string {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		return said.String()
	}}, nil
}

type wslConn struct {
	in   io.WriteCloser
	out  *os.File
	cmd  *exec.Cmd
	done chan struct{}
	once sync.Once
}

func (c *wslConn) Read(p []byte) (int, error)  { return c.out.Read(p) }
func (c *wslConn) Write(p []byte) (int, error) { return c.in.Write(p) }
func (c *wslConn) Close() error {
	c.once.Do(func() {
		go func() { // first: closing its input may wait for a write under way, which one that stands still never takes
			select {
			case <-c.done:
			case <-time.After(3 * time.Second):
				_ = c.cmd.Process.Kill()
			}
			c.out.Close()
		}()
		c.in.Close()
	})
	return nil
}

// lastWords keeps the end of what a program says.
type lastWords struct {
	mu sync.Mutex
	b  []byte
}

func (l *lastWords) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b = append(l.b, p...)
	if n := len(l.b); n > 4<<10 {
		l.b = append([]byte(nil), l.b[n-4<<10:]...)
	}
	return len(p), nil
}

func (l *lastWords) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(strings.ReplaceAll(string(l.b), "\x00", ""))
}

func runWSL(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	cmd := run.Command(ctx, "wsl.exe", args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	// One that came with Windows writes UTF-16 whatever is asked.
	out := strings.ReplaceAll(stdout.String(), "\x00", "")
	if err != nil {
		said := strings.ReplaceAll(stderr.String(), "\x00", "")
		if strings.TrimSpace(said) == "" {
			said = out // wsl.exe's own errors
		}
		return out, run.Error("wsl", args, err, said)
	}
	return out, nil
}

// listening gives the process that listens on a port of this computer's own addresses; 0: none.
func listening(port int) int32 {
	list, err := psnet.Connections("tcp")
	if err != nil {
		return 0
	}
	for _, c := range list {
		if c.Status != "LISTEN" || int(c.Laddr.Port) != port {
			continue
		}
		switch c.Laddr.IP {
		case "0.0.0.0", "127.0.0.1", "::", "::1", "*", "":
			return max(c.Pid, 1)
		}
	}
	return 0
}

func busy(port int) bool { return listening(port) != 0 }

func owner(port int) string {
	pid := listening(port)
	if pid == 0 || int(pid) == os.Getpid() {
		return ""
	}
	name := ""
	if p, err := process.NewProcess(pid); err == nil {
		name, _ = p.Name()
	}
	switch strings.ToLower(name) {
	case "wslrelay.exe", "wslhost.exe": // a container's that is just ending, or another distribution's: the engine tells of that itself
		return ""
	case "":
		return fmt.Sprintf("process %d", pid)
	}
	return fmt.Sprintf("%s (process %d)", name, pid)
}

// --- the setup -------------------------------------------------------------------------------------

type computer struct{ app string }

// NewComputer is this one; app is the version whose helper it starts.
func NewComputer(app string) Computer { return computer{app} }

func (computer) Check() (build int, arch string, free int64, err error) {
	v := windows.RtlGetVersion()
	free, err = driveFree(diskFolder())
	arch = goruntime.GOARCH
	// An x64 program also runs on ARM.
	var its, machine uint16
	if windows.IsWow64Process2(windows.CurrentProcess(), &its, &machine) == nil && machine == 0xAA64 {
		arch = "arm64"
	}
	return int(v.BuildNumber), arch, free, err
}

func (computer) Facts() (f Facts) {
	_, _, c, _ := cpuid(1)
	if f.Hypervisor = c&(1<<31) != 0; f.Hypervisor {
		// Hyper-V's own Windows may make virtual machines (CreatePartitions), its guests may not.
		if most, b, c, d := cpuid(0x40000000); most >= 0x40000003 && b == 0x7263694d && c == 0x666f736f && d == 0x76482074 { // "Microsoft Hv"
			_, b, _, _ := cpuid(0x40000003)
			f.Root = b&1 != 0
		}
	}
	const virtFirmwareEnabled = 21
	f.Firmware = windows.IsProcessorFeaturePresent(virtFirmwareEnabled)

	if v, ok := machineNumber(`Software\Policies\WSL`, "AllowWSL"); ok {
		f.WSLForbidden = v == 0
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\Lxss\MSI`, registry.QUERY_VALUE); err == nil {
		f.WSL, _, _ = k.GetStringValue("Version")
		k.Close()
	}
	f.Admin = administrator()
	if v, ok := machineNumber(`Software\Microsoft\Windows\CurrentVersion\Policies\System`, "ConsentPromptBehaviorUser"); ok {
		f.Denied = v == 0
	}
	return f
}

func machineNumber(key, name string) (uint64, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	return v, err == nil
}

// administrator tells whether the user is one, also while this program runs without the rights.
func administrator() bool {
	const limited = 3 // TokenElevationTypeLimited: an administrator's token with the rights taken out
	var kind, n uint32
	if windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevationType, (*byte)(unsafe.Pointer(&kind)), 4, &n) == nil && kind == limited {
		return true
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return true // not known: nothing is said
	}
	is, err := windows.Token(0).IsMember(admins)
	return is || err != nil
}

func (computer) TryHelper(ctx context.Context) error { return tryHelper(ctx, Dir()) }

func tryHelper(ctx context.Context, dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	to := filepath.Join(dir, "rihtim-engine-try.exe")
	defer func() {
		for range 20 { // it is let go of a moment after it ended
			if err := os.Remove(to); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	if err := copyFile(self, to); err != nil {
		return blocked(err)
	}
	short, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = run.Command(short, to, TryFlag).Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if short.Err() != nil {
		note.Warn("the helper could not be tried in time") // looked at closely, and not refused
		return nil
	}
	var ended *exec.ExitError
	if errors.As(err, &ended) { // it does nothing that could fail
		return &Problem{Code: Blocked, Text: fmt.Sprintf("%s was ended from outside: %v", to, err)}
	}
	return blocked(err)
}

// blocked names err where Windows did not let a program run.
func blocked(err error) error {
	var no syscall.Errno
	if !errors.As(err, &no) {
		return err
	}
	switch no {
	case windows.ERROR_ACCESS_DENIED, windows.ERROR_FILE_NOT_FOUND, // taken away as soon as it was written
		windows.ERROR_VIRUS_INFECTED, windows.ERROR_VIRUS_DELETED, windows.ERROR_ACCESS_DISABLED_BY_POLICY, 4551: // ERROR_SYSTEM_INTEGRITY_POLICY_VIOLATION
		return &Problem{Code: Blocked, Text: err.Error()}
	}
	return err
}

func (computer) WSL(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	return runWSL(ctx, stdin, args...)
}

func (computer) Read(ctx context.Context, out io.Writer, args ...string) error {
	cmd := run.Command(ctx, "wsl.exe", args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	said := &lastWords{}
	cmd.Stdout, cmd.Stderr = out, said
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return run.Error("wsl", args, err, said.String())
	}
	return nil
}

func (computer) Elevated(ctx context.Context, args ...string) error {
	code, err := elevated(ctx, "wsl.exe", strings.Join(args, " "))
	if err != nil {
		return err
	}
	if code != 0 && code != rebootRequired {
		return &Problem{Code: NoWSL, Text: fmt.Sprintf("wsl %s ended with code %d", strings.Join(args, " "), int32(code))}
	}
	return nil
}

func (computer) InstallWSL(ctx context.Context, msi, sum string) (bool, error) {
	code, err := elevated(ctx, `WindowsPowerShell\v1.0\powershell.exe`, `-NoProfile -NonInteractive -Command "`+installWSL(msi, sum)+`"`)
	if err != nil {
		return false, err
	}
	if code != 0 && code != rebootRequired {
		return false, &Problem{Code: NoWSL, Text: fmt.Sprintf("WSL's installer ended with code %d", int32(code))}
	}
	return code == rebootRequired, nil
}

// elevated runs a program of Windows' system folder as administrator: Windows asks the person. It waits
// for its end and gives its code.
func elevated(ctx context.Context, program, args string) (uint32, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(filepath.Join(system, program))
	if err != nil {
		return 0, err
	}
	line, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return 0, err
	}
	const waits, noConsole, noDialog = 0x40, 0x8000, 0x400 // SEE_MASK_NOCLOSEPROCESS, _NO_CONSOLE, _FLAG_NO_UI
	info := struct {
		size       uint32
		mask       uint32
		hwnd       uintptr
		verb       *uint16
		file       *uint16
		parameters *uint16
		directory  *uint16
		show       int32
		instance   uintptr
		idList     uintptr
		class      *uint16
		classKey   uintptr
		hotKey     uint32
		icon       uintptr
		process    windows.Handle
	}{mask: waits | noConsole | noDialog, verb: verb, file: file, parameters: line}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, &Problem{Code: Declined, Text: "Windows' administrator question was answered with No, or closed"}
		}
		return 0, err
	}
	defer windows.CloseHandle(info.process)
	for {
		if s, err := windows.WaitForSingleObject(info.process, 300); err != nil {
			return 0, err
		} else if s == windows.WAIT_OBJECT_0 {
			break
		}
		if ctx.Err() != nil {
			return 0, ctx.Err() // it goes on by itself: a program of the administrator's is not ended from here
		}
	}
	var code uint32
	err = windows.GetExitCodeProcess(info.process, &code)
	return code, err
}

var shellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

func (computer) Booted() (time.Time, error) {
	s, err := host.BootTime()
	return time.Unix(int64(s), 0), err
}

func (computer) Command() string {
	p, err := exec.LookPath("docker")
	if err != nil || strings.EqualFold(filepath.Dir(p), binDir()) {
		return ""
	}
	return p
}

func binDir() string { return filepath.Join(Dir(), "bin") }

func (computer) AddPath(dir string) error {
	if err := editPath(func(list []string) []string { return append(list, dir) }, dir); err != nil {
		return err
	}
	UsePath()
	return nil
}

// editPath changes the user's PATH: dir is taken out, and do has the rest.
func editPath(do func([]string) []string, dir string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, envKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	was, kind, err := k.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err // there and not text: left alone
	}
	var list []string
	for _, p := range strings.Split(was, ";") {
		if p != "" && !strings.EqualFold(strings.TrimRight(p, `\`), dir) {
			list = append(list, p)
		}
	}
	now := strings.Join(do(list), ";")
	if now == was {
		return nil
	}
	if kind == registry.SZ {
		err = k.SetStringValue("Path", now)
	} else {
		err = k.SetExpandStringValue("Path", now)
	}
	if err == nil { // Explorer gives it to the programs it starts from now on
		name, _ := windows.UTF16PtrFromString(envKey)
		sendMessage.Call(0xffff, 0x1a, 0, uintptr(unsafe.Pointer(name)), 2, 3000, 0)
	}
	return err
}

var sendMessage = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

// UsePath has this program find the docker command that was set up with the engine.
func UsePath() {
	if _, err := os.Stat(filepath.Join(binDir(), "docker.exe")); err != nil {
		return
	}
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if strings.EqualFold(p, binDir()) {
			return
		}
	}
	os.Setenv("PATH", os.Getenv("PATH")+";"+binDir())
}

func (c computer) Launch(ctx context.Context) error {
	if err := Launch(ctx, c.app); err != nil {
		return err
	}
	return Ask(ctx, http.MethodPost, "/start", nil)
}

func (computer) Ask(ctx context.Context, method, path string, into any) error {
	return Ask(ctx, method, path, into)
}

// Remove takes the engine off the computer, with every image, container and volume in it. WSL and its
// other distributions stay.
func Remove(ctx context.Context) error {
	if Helping(ctx) {
		_ = Ask(ctx, http.MethodPost, "/stop", nil)
		_ = Ask(ctx, http.MethodPost, "/quit", nil)
		for end := time.Now().Add(10 * time.Second); Helping(ctx) && time.Now().Before(end); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(runValue)
		k.Close()
	}
	disk := diskFolder()
	if _, err := runWSL(ctx, nil, "--unregister", Distro); err != nil && diagnose(err.Error(), nil).Code != NoDistro {
		return err
	}
	if !sameDrive(disk, Dir()) { // it was moved: nothing of it is left there either
		_ = os.RemoveAll(filepath.Join(filepath.Dir(disk), "before"))
		(&Installer{Dir: Dir()}).emptied(disk)
	}
	if err := editPath(func(l []string) []string { return l }, binDir()); err != nil {
		return err
	}
	var err error
	for range 20 { // the helper's file is let go of a moment after it ended
		if err = os.RemoveAll(Dir()); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}
