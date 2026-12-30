package ownengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

// Distro is the engine's WSL distribution.
const Distro = "rihtim-engine"

// Step is one part of the setup, as the window shows it.
type Step struct {
	ID    string `json:"id"`
	State string `json:"state"` // todo | doing | done | failed
	// Of a download.
	Done  int64 `json:"done,omitempty"`
	Total int64 `json:"total,omitempty"`
}

// Setup is how far it is.
type Setup struct {
	// "" for the first one; KindUpdate and KindBack for a change of the version, to To; KindBackup and
	// KindRestore, whose file To is; KindCompact, and KindMove to the drive To.
	Kind  string `json:"kind,omitempty"`
	To    string `json:"to,omitempty"`
	Steps []Step `json:"steps"`
	// What did not go well though the whole did.
	Notes []string `json:"notes,omitempty"`
	// How much Windows got back from the engine's disk, in bytes.
	Freed   int64    `json:"freed,omitempty"`
	Problem *Problem `json:"problem,omitempty"`
}

// The steps, in their order. Each looks first whether its work is done already, so a setup that was
// cut short goes on from where it was.
const (
	StepComputer = "computer" // is anything in the way (check.go)
	StepWSL      = "wsl"      // the only one that asks for administrator rights
	StepDownload = "download"
	StepDistro   = "distro"
	StepCommand  = "command" // the docker command, with Compose and Buildx
	StepEngine   = "engine"  // starts, and from now on with Windows
	StepTry      = "try"     // a container, a folder of Windows and a port
)

// Computer is what the setup needs of Windows; the tests have one of their own.
type Computer interface {
	// Check tells Windows' build, the processor's kind and what is free on the disk, in bytes.
	Check() (build int, arch string, free int64, err error)
	// Facts are read without changing anything.
	Facts() Facts
	// TryHelper puts a copy of this program where the helper will be and runs it once: a *Problem where
	// a security program or a rule does not let it.
	TryHelper(ctx context.Context) error
	// WSL runs wsl.exe.
	WSL(ctx context.Context, stdin io.Reader, args ...string) (string, error)
	// Read runs wsl.exe and writes what it says to out, byte by byte.
	Read(ctx context.Context, out io.Writer, args ...string) error
	// ByWindows runs a command in the distribution; its web requests go by way of this program, through
	// whatever proxy Windows has.
	ByWindows(ctx context.Context, args ...string) error
	// Roots are the certificates this computer trusts beside the world's usual ones (PEM).
	Roots() ([]byte, error)
	// Elevated runs wsl.exe as administrator, which Windows asks the person about.
	Elevated(ctx context.Context, args ...string) error
	// InstallWSL runs WSL's installer as administrator and turns on what of Windows it needs; restart
	// tells whether that works only after Windows is started again.
	InstallWSL(ctx context.Context, msi, sum string) (restart bool, err error)
	// Booted is when the computer was started.
	Booted() (time.Time, error)
	// Command tells where the docker command is; "" when there is none but Rıhtım's.
	Command() string
	// AddPath puts a folder on the user's PATH, for new programs and for this one.
	AddPath(dir string) error
	// Launch puts the helper in its place, has it start with Windows, and starts it.
	Launch(ctx context.Context) error
	// Disk is the folder the distribution's disk is in, or would be.
	Disk() string
	// User is the name of whoever is signed in, as a folder can be called.
	User() string
	// Others is a Problem where other distributions run, which would be closed with WSL.
	Others(ctx context.Context) error
	// CloseWSL ends the engine's distribution and WSL, so that Windows can have the disk; it refuses as
	// Others does.
	CloseWSL(ctx context.Context) error
	// Compact takes the empty parts out of the disk's file.
	Compact(ctx context.Context, file string, tell func(done, total int64)) error
	// Private makes a folder only this user can look into, where there is none.
	Private(dir string) error
	// Ask speaks to the helper.
	Ask(ctx context.Context, method, path string, into any) error
}

// Installer sets the engine up, in Dir.
type Installer struct {
	Dir      string // %LOCALAPPDATA%\Rihtim\engine
	Plugins  string // ~\.docker\cli-plugins
	Computer Computer
	// Docker Desktop is on this computer: it has the docker command's plugins, and those in the user's
	// folder would be taken before its own.
	Beside bool
	Client *http.Client
	// Package is a file that has everything in it (package.go): nothing is downloaded. "" without one.
	Package string
	// Docker runs the docker command against the new engine.
	Docker func(ctx context.Context, stdin io.Reader, args ...string) (string, error)
	// Show is told of every change; Log of what is being done, in words.
	Show func(Setup)
	Log  io.Writer
	// Anyway goes on past what may be in the way (Found.Anyway).
	Anyway bool

	setup Setup
	// The distribution is there.
	imported bool
	data     int64 // Docker's, in bytes, as an update found it
}

// marker is what is kept between attempts.
type marker struct {
	// When Rıhtım had WSL installed: it works after the next start of Windows.
	WSL time.Time `json:"wsl,omitzero"`
	// When it was finished.
	Done time.Time `json:"done,omitzero"`

	// Docker's version; "" is firstDocker.
	Docker string `json:"docker,omitempty"`
	// The one before it, whose files are still there.
	Before string `json:"before,omitempty"`
	// A change of the version under way.
	Change  *Change  `json:"change,omitempty"`
	Refused *Refusal `json:"refused,omitempty"`
	// Other work under way that has the engine stopped.
	Job *Job `json:"job,omitempty"`
}

func (i *Installer) marker() string { return filepath.Join(i.Dir, "setup.json") }

func readMarker(path string) (m marker) {
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

// mark writes down how far it is. What cannot be undone waits for it: on a full disk it fails, and
// nobody would know how to go on after the computer went off.
func (i *Installer) mark(do func(*marker)) error {
	m := readMarker(i.marker())
	do(&m)
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return replaceFile(i.marker(), data, 0o600)
}

var replaceFile = files.Replace

// disk is where the engine's disk is made; Computer.Disk tells where it is.
func (i *Installer) disk() string  { return filepath.Join(i.Dir, "disk") }
func (i *Installer) cache() string { return filepath.Join(i.Dir, "download") }
func (i *Installer) bin() string   { return filepath.Join(i.Dir, "bin") }

func (i *Installer) say(format string, args ...any) { fmt.Fprintf(i.Log, format+"\n", args...) }

func (i *Installer) show() {
	s := i.setup
	s.Steps = append([]Step(nil), s.Steps...)
	i.Show(s)
}

// Run does what is left of the setup.
func (i *Installer) Run(ctx context.Context) error {
	i.setup = Setup{}
	if err := os.MkdirAll(i.Dir, 0o755); err != nil {
		return err
	}
	list := []step{{StepComputer, i.computer}, {StepWSL, i.wsl}, {StepDownload, i.download}}
	if i.Package != "" { // WSL's installer may be needed from it
		list = []step{{StepComputer, i.computer}, i.fromPackage(i.needed), {StepWSL, i.wsl}}
	}
	if err := i.steps(ctx, append(list, []step{
		{StepDistro, i.distro}, {StepCommand, i.command}, {StepEngine, i.engine}, {StepTry, i.try},
	}...)); err != nil {
		return i.failed(err)
	}
	if err := i.mark(func(m *marker) { m.Done, m.WSL = time.Now(), time.Time{} }); err != nil {
		return i.failed(err)
	}
	_ = os.RemoveAll(i.cache())
	return nil
}

const (
	oldestWindows = 19044 // Windows 10 21H2, the oldest WSL from the Store runs on
	needsFree     = 6 << 30
	// Before it WSL ended a distribution whose only life is a service now and then, and had no way to
	// keep one out of the Start menu.
	oldestWSL = "2.4.4"
)

// Codes of what is in the way before anything is installed.
const (
	OldWindows = "windows"
	OtherArch  = "arch"
	Declined   = "declined" // the administrator's question was answered with No
	PortFault  = "port"
	Folder     = "folder"
)

func (i *Installer) missing() bool {
	_, err := os.Stat(filepath.Join(i.Computer.Disk(), diskFile))
	return err != nil
}

var versionNumber = regexp.MustCompile(`\d+(?:\.\d+){2,3}`)

// wslVersion reads the first line of wsl --version, whose words are in Windows' language. "": a WSL
// that came with Windows has no such option.
func wslVersion(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return versionNumber.FindString(line)
}

func older(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for n := 0; n < len(x) && n < len(y); n++ {
		p, _ := strconv.Atoi(x[n])
		q, _ := strconv.Atoi(y[n])
		if p != q {
			return p < q
		}
	}
	return false
}

func (i *Installer) wsl(ctx context.Context, _ *Step) error {
	m := readMarker(i.marker())
	if !m.WSL.IsZero() {
		if booted, err := i.Computer.Booted(); err == nil && booted.Before(m.WSL) && !i.works(ctx) {
			return &Problem{Code: NeedsRestart, Text: "WSL is installed, and works after Windows is started again"}
		}
	}
	if i.goodWSL(ctx) {
		return nil
	}
	// Brought by a package, now or before the restart.
	if msi := filepath.Join(i.cache(), wslFile.Name); wslFile.whole(msi) {
		i.say("msiexec /i %s, dism /enable-feature VirtualMachinePlatform (as administrator)", wslFile.Name)
		restart, err := i.Computer.InstallWSL(ctx, msi, wslFile.Sum)
		if err != nil {
			return err
		}
		_ = i.mark(func(m *marker) { m.WSL = time.Now() })
		if restart || !i.works(ctx) {
			return &Problem{Code: NeedsRestart, Text: "WSL is installed, and works after Windows is started again"}
		}
		return nil
	}
	out, err := i.Computer.WSL(ctx, nil, "--version")
	v := wslVersion(out)
	args := []string{"--install", "--no-distribution"}
	if err == nil && v != "" && i.works(ctx) {
		// Other distributions go on: Windows ends WSL for a moment only once it takes the new one.
		args = []string{"--update"}
	}
	i.say("wsl %s (as administrator)", strings.Join(args, " "))
	if err := i.Computer.Elevated(ctx, args...); err != nil {
		return err
	}
	_ = i.mark(func(m *marker) { m.WSL = time.Now() })
	if !i.works(ctx) {
		return &Problem{Code: NeedsRestart, Text: "WSL is installed, and works after Windows is started again"}
	}
	return nil
}

func (i *Installer) goodWSL(ctx context.Context) bool {
	out, err := i.Computer.WSL(ctx, nil, "--version")
	v := wslVersion(out)
	if err != nil || v == "" || older(v, oldestWSL) || !i.works(ctx) {
		return false
	}
	i.say("WSL %s", v)
	return true
}

// works tells whether WSL can run a distribution: its status says what is missing in Windows.
func (i *Installer) works(ctx context.Context) bool {
	_, err := i.Computer.WSL(ctx, nil, "--status")
	return err == nil
}

func (i *Installer) wanted() []File {
	var out []File
	if !i.imported {
		out = append(out, rootFile, engineFile)
	} else {
		out = append(out, rootFile) // the last step makes its container of it
	}
	return append(out, i.commands(false)...)
}

// commands are the files of the docker command and its plugins that are missing here. A setup brings
// Rıhtım's own command again; with lacking it is one of what is there.
func (i *Installer) commands(lacking bool) []File {
	var out []File
	if i.Computer.Command() == "" {
		if _, err := os.Stat(filepath.Join(i.bin(), "docker.exe")); err != nil || !lacking {
			out = append(out, cliFile)
		}
	}
	for _, f := range i.plugged() {
		if _, err := os.Stat(filepath.Join(i.Plugins, f.Name)); err != nil {
			out = append(out, f)
		}
	}
	return out
}

func (i *Installer) plugged() []File {
	if i.Beside {
		return nil
	}
	return []File{composeFile, buildxFile}
}

// LacksCommand tells whether the docker command or a plugin of it is missing: Docker Desktop brought
// them, and took them along when it was removed.
func (i *Installer) LacksCommand() bool { return len(i.commands(true)) > 0 }

// BringCommand downloads them and puts them in their place.
func (i *Installer) BringCommand(ctx context.Context) error {
	i.setup = Setup{}
	defer os.RemoveAll(i.cache())
	if err := i.bring(ctx, &Step{}, i.commands(true)); err != nil {
		return err
	}
	return i.command(ctx, nil)
}

func (i *Installer) download(ctx context.Context, s *Step) error {
	i.imported = i.there(ctx)
	return i.bring(ctx, s, i.wanted())
}

// bring downloads the files that are not there yet.
func (i *Installer) bring(ctx context.Context, s *Step, list []File) error {
	if err := os.MkdirAll(i.cache(), 0o755); err != nil {
		return err
	}
	for _, f := range list {
		s.Total += f.Size
	}
	client := i.Client
	if client == nil {
		client = webClient()
	}
	for _, f := range list {
		i.say("%s (%d MB)", f.URL, f.Size>>20)
		had := s.Done
		var err error
		for try := 0; try < 3; try++ {
			s.Done = had
			if err = f.fetch(ctx, client, i.cache(), i.adding(s)); err == nil || ctx.Err() != nil {
				break
			}
			i.say("%v", err)
		}
		if err != nil {
			p := diagnose(err.Error(), nil)
			if p.Code == Crashed {
				p.Code = NoNetwork
			}
			return p
		}
	}
	return nil
}

// adding shows now and then how much of a step came.
func (i *Installer) adding(s *Step) func(int64) {
	shown := time.Time{}
	return func(n int64) {
		s.Done += n
		if time.Since(shown) > 200*time.Millisecond {
			shown = time.Now()
			i.show()
		}
	}
}

// there tells whether WSL has the engine's distribution.
func (i *Installer) there(ctx context.Context) bool {
	out, err := i.Computer.WSL(ctx, nil, "--list", "--quiet")
	if err != nil {
		return false
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == Distro {
			return true
		}
	}
	return false
}

func (i *Installer) distro(ctx context.Context, _ *Step) error {
	i.imported = i.there(ctx) // with a package it was not known before WSL was there
	if !i.imported {
		if err := i.importDistro(ctx); err != nil {
			return err
		}
	}
	// What Docker needs of Alpine beside its own files; iptables is how ports and networks are made.
	if roots, err := i.Computer.Roots(); err != nil {
		i.say("Windows' certificates: %v", err)
	} else if _, err := i.Computer.WSL(ctx, bytes.NewReader(roots), "-d", Distro, "-u", "root", "-e", "/"+agentPath, "roots"); err != nil {
		i.say("Windows' certificates: %v", err)
	}
	return i.add(ctx, "command -v iptables >/dev/null && command -v ip6tables >/dev/null")
}

func (i *Installer) importDistro(ctx context.Context) error {
	root, err := os.Open(filepath.Join(i.cache(), rootFile.Name))
	if err != nil {
		return err
	}
	defer root.Close()
	engine, err := os.Open(filepath.Join(i.cache(), engineFile.Name))
	if err != nil {
		return err
	}
	defer engine.Close()
	image := filepath.Join(i.cache(), "distro.tar")
	out, err := os.Create(image)
	if err != nil {
		return err
	}
	defer os.Remove(image)
	program, err := AgentProgram()
	if err == nil {
		err = buildDistro(out, root, engine, program, time.Now())
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	i.say("wsl --import %s", Distro)
	if _, err := i.Computer.WSL(ctx, nil, "--import", Distro, i.disk(), image, "--version", "2"); err != nil {
		p := diagnose(err.Error(), nil)
		// Right after WSL was installed nearly every failure is Windows waiting for its restart.
		if booted, e := i.Computer.Booted(); e == nil && booted.Before(readMarker(i.marker()).WSL) && p.Code != DiskFull {
			p.Code = NeedsRestart
		}
		return p
	}
	i.imported = true
	return i.mark(func(m *marker) { m.Docker, m.Before, m.Change, m.Refused = DockerVersion, "", nil, nil })
}

func (i *Installer) command(_ context.Context, _ *Step) error {
	if i.Computer.Command() == "" {
		if zip := filepath.Join(i.cache(), cliFile.Name); cliFile.whole(zip) {
			if err := unzip(zip, "docker.exe", filepath.Join(i.bin(), "docker.exe")); err != nil {
				return err
			}
		}
		if err := i.Computer.AddPath(i.bin()); err != nil {
			return err
		}
	}
	for _, f := range i.plugged() {
		to := filepath.Join(i.Plugins, f.Name)
		if _, err := os.Stat(to); err == nil {
			continue
		}
		if err := copyFile(filepath.Join(i.cache(), f.Name), to); err != nil {
			return err
		}
	}
	return nil
}

func (i *Installer) engine(ctx context.Context, _ *Step) error {
	if err := i.Computer.Launch(ctx); err != nil {
		return err
	}
	return WaitRunning(ctx, i.Computer.Ask)
}

// wentWell tells whether a command run by the agent said so itself.
func wentWell(said string) bool { return strings.HasSuffix(strings.TrimSpace(said), channel.Ended) }

// WaitRunning waits for the engine; one that gave up is not waited for.
func WaitRunning(ctx context.Context, ask func(ctx context.Context, method, path string, into any) error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	last := errors.New("Rıhtım's engine helper does not answer")
	for {
		var st Status
		err := ask(ctx, http.MethodGet, "/status", &st)
		switch {
		case err != nil:
			last = err
		case st.State == agent.Running:
			return nil
		case st.State == Asleep:
			last = ask(ctx, http.MethodPost, "/start", nil)
		case st.State == agent.Failed && st.Problem != nil:
			return st.Problem
		default:
			last = errors.New("Rıhtım's Docker engine is still starting")
			if st.Problem != nil {
				last = st.Problem
			}
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(300 * time.Millisecond):
		}
	}
}

const tryImage, tryName = "rihtim.local/engine-try", "rihtim-engine-try"

// try has the engine do what a project needs of it. Its image is made of a file that is here already:
// a Docker Hub that cannot be reached is no fault of the engine.
func (i *Installer) try(ctx context.Context, _ *Step) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	root := filepath.Join(i.cache(), rootFile.Name)
	in, err := os.Open(root)
	if err != nil {
		return err
	}
	defer in.Close()
	i.say("docker import, run, a folder of Windows and a port")
	if _, err := i.Docker(ctx, in, "import", "-", tryImage); err != nil {
		return err
	}
	defer func() {
		// Also after a cancel.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = i.Docker(ctx, nil, "rm", "-f", tryName)
		_, _ = i.Docker(ctx, nil, "rmi", tryImage)
	}()
	dir := filepath.Join(i.Dir, "try")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	word := strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := os.WriteFile(filepath.Join(dir, "word"), []byte(word+"\n"), 0o644); err != nil {
		return err
	}
	_, _ = i.Docker(ctx, nil, "rm", "-f", tryName)
	if _, err := i.Docker(ctx, nil, "run", "-d", "--name", tryName, "-v", dir+":/try:ro", "-p", "127.0.0.1::8000", tryImage,
		"sh", "-c", "cat /try/word || exit 3; while :; do nc -l -p 8000 </try/word; done"); err != nil {
		return err
	}
	var logs string
	for ctx.Err() == nil {
		if logs, err = i.Docker(ctx, nil, "logs", tryName); err != nil {
			return err
		}
		if strings.Contains(logs, word) {
			break
		}
		if st, _ := i.Docker(ctx, nil, "inspect", "-f", "{{.State.Running}}", tryName); strings.TrimSpace(st) == "false" {
			return &Problem{Code: Folder, Text: "a container does not see the folder " + dir}
		}
		time.Sleep(200 * time.Millisecond)
	}
	port, err := i.Docker(ctx, nil, "port", tryName, "8000/tcp")
	if err != nil {
		return err
	}
	address, _, _ := strings.Cut(strings.TrimSpace(port), "\n")
	last := errors.New("nothing was read")
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(300 * time.Millisecond) {
		var got []byte
		if got, last = readPort(address); last == nil && bytes.Contains(got, []byte(word)) {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return &Problem{Code: PortFault, Text: fmt.Sprintf("a container's port does not answer at %s on Windows: %v", address, last)}
}

func readPort(address string) ([]byte, error) {
	c, err := net.DialTimeout("tcp", address, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	b := make([]byte, 64)
	n, err := io.ReadAtLeast(c, b, 1)
	return b[:n], err
}
