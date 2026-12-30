package ownengine

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake is a computer of the tests: a WSL of its own, and no Docker.
type fake struct {
	t       *testing.T
	build   int
	arch    string
	free    int64
	version string // of WSL; "" when it is not installed
	restart bool   // WSL works only after the next start
	booted  time.Time
	refuse  error // the administrator's question
	distros map[string][]byte
	docker  string
	calls   []string
	state   Status
	facts   Facts
	blocked error       // what the helper's trial comes to
	engine  *engineFake // of the tests of an update
	disks               // of its disk
}

func (f *fake) Check() (int, string, int64, error) { return f.build, f.arch, f.free, nil }
func (f *fake) Facts() Facts                       { return f.facts }
func (f *fake) TryHelper(context.Context) error    { return f.blocked }
func (f *fake) Booted() (time.Time, error)         { return f.booted, nil }
func (f *fake) Read(_ context.Context, out io.Writer, args ...string) error {
	return f.engine.read(out, args[len(args)-1])
}
func (f *fake) Command() string          { return f.docker }
func (f *fake) AddPath(dir string) error { f.calls = append(f.calls, "path"); return nil }
func (f *fake) Launch(context.Context) error {
	f.calls = append(f.calls, "launch")
	if f.engine != nil {
		f.engine.start()
	}
	return nil
}
func (f *fake) Ask(_ context.Context, _, path string, into any) error {
	if path == "/stay" {
		return nil
	}
	if path == "/stop" {
		f.engine.stop()
		return nil
	}
	*into.(*Status) = f.state
	if f.engine != nil {
		*into.(*Status) = f.engine.status()
	}
	return nil
}

func (f *fake) Elevated(_ context.Context, args ...string) error {
	f.calls = append(f.calls, "admin "+strings.Join(args, " "))
	if f.refuse == nil {
		f.version = "3.0.5.0"
	}
	return f.refuse
}

func (f *fake) InstallWSL(_ context.Context, msi, sum string) (bool, error) {
	f.calls = append(f.calls, "admin msi")
	if got, err := sumOf(msi); err != nil || got != sum {
		f.t.Error("the installer is not the file it should be", got, err)
	}
	if f.refuse == nil {
		f.version = "3.0.5.0"
	}
	return f.restart, f.refuse
}

func (f *fake) Roots() ([]byte, error) { return []byte("the company's"), nil }

func (f *fake) ByWindows(_ context.Context, args ...string) error {
	f.calls = append(f.calls, "by windows")
	return nil
}

func (f *fake) WSL(_ context.Context, stdin io.Reader, args ...string) (string, error) {
	f.calls = append(f.calls, args[0])
	if f.version == "" {
		return "", errors.New(`exec: "wsl.exe": executable file not found in %PATH%`)
	}
	switch args[0] {
	case "-d":
		if f.engine != nil {
			return f.engine.sh(stdin, args[len(args)-1])
		}
	case "--version":
		return "WSL sürümü: " + f.version + "\r\nÇekirdek sürümü: 6.6.87.2-1\r\n", nil
	case "--status":
		if f.restart {
			return "", errors.New("exit status 1")
		}
	case "--list":
		out := "Ubuntu-24.04\r\n"
		for d := range f.distros {
			out += d + "\r\n"
		}
		return out, nil
	case "--manage":
		return f.manage(args[3])
	case "--import":
		data, err := os.ReadFile(args[3])
		if err != nil {
			f.t.Error(err)
		}
		f.distros[args[1]] = data
	}
	return "", nil
}

func gz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for name, text := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, text)
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

type bench struct {
	*Installer
	pc     *fake
	log    bytes.Buffer
	shown  []Setup
	served map[string][]byte
	asked  int
	heads  int
	shut   int // the answer to whether a file may be downloaded
}

// newBench is a setup whose files come from a server of the test.
func newBench(t *testing.T) *bench {
	b := &bench{served: map[string][]byte{}, shut: http.StatusOK}
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	f, _ := zw.Create("docker/docker.exe")
	io.WriteString(f, "cli")
	zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			b.heads++
			w.WriteHeader(b.shut)
			return
		}
		b.asked++
		data, ok := b.served[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	for file, data := range map[*File][]byte{
		&rootFile:    gz(t, map[string]string{"./etc/wsl.conf": "theirs", "./bin/busybox": "bb"}),
		&engineFile:  gz(t, map[string]string{"docker/dockerd": "dd"}),
		&cliFile:     z.Bytes(),
		&composeFile: []byte("compose"), &buildxFile: []byte("buildx"),
	} {
		was := *file
		t.Cleanup(func() { *file = was })
		sum := sha256.Sum256(data)
		file.URL, file.Size, file.Sum = srv.URL+"/"+file.Name, int64(len(data)), hex.EncodeToString(sum[:])
		b.served[file.Name] = data
	}
	program := AgentProgram
	AgentProgram = func() ([]byte, error) { return []byte("agent"), nil }
	t.Cleanup(func() { AgentProgram = program })
	b.pc = &fake{t: t, build: 22631, arch: "amd64", free: 100 << 30, version: "2.6.1.0", booted: time.Now().Add(-time.Hour), distros: map[string][]byte{}, state: Status{State: "running"},
		facts: Facts{Hypervisor: true, Root: true, WSL: "2.6.1.0", Admin: true}}
	dir := t.TempDir()
	b.Installer = &Installer{Dir: filepath.Join(dir, "engine"), Plugins: filepath.Join(dir, "plugins"), Computer: b.pc, Client: srv.Client(),
		Show: func(s Setup) { b.shown = append(b.shown, s) }, Log: &b.log}
	b.pc.where = b.disk()
	b.Docker = b.docker(t)
	return b
}

// docker is an engine whose container sees the folder and answers on its port.
func (b *bench) docker(t *testing.T) func(context.Context, io.Reader, ...string) (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	word := func() []byte { data, _ := os.ReadFile(filepath.Join(b.Dir, "try", "word")); return data }
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Write(word())
			c.Close()
		}
	}()
	return func(_ context.Context, in io.Reader, args ...string) (string, error) {
		b.pc.calls = append(b.pc.calls, "docker "+args[0])
		switch args[0] {
		case "import":
			if data, _ := io.ReadAll(in); len(data) == 0 {
				return "", errors.New("nothing to import")
			}
		case "logs":
			return string(word()), nil
		case "port":
			return l.Addr().String() + "\n", nil
		}
		return "", nil
	}
}

func (b *bench) states() string {
	out := ""
	for _, s := range b.shown[len(b.shown)-1].Steps {
		out += s.ID + ":" + s.State + " "
	}
	return strings.TrimSpace(out)
}

const allDone = "computer:done wsl:done download:done distro:done command:done engine:done try:done"

func TestSetup(t *testing.T) {
	b := newBench(t)
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err, b.log.String())
	}
	if got := b.states(); got != allDone {
		t.Error(got)
	}
	got := map[string]string{}
	r := tar.NewReader(bytes.NewReader(b.pc.distros[Distro]))
	for {
		h, err := r.Next()
		if err != nil {
			break
		}
		data, _ := io.ReadAll(r)
		got[filepath.ToSlash(filepath.Clean(h.Name))] = string(data)
	}
	if got["bin/busybox"] != "bb" || got["usr/local/bin/dockerd"] != "dd" || got[agentPath] != "agent" || !strings.Contains(got["etc/docker/daemon.json"], "max-size") || !strings.Contains(got["etc/wsl.conf"], "appendWindowsPath=false") {
		t.Error(got)
	}
	for path, want := range map[string]string{filepath.Join(b.bin(), "docker.exe"): "cli", filepath.Join(b.Plugins, "docker-compose.exe"): "compose", filepath.Join(b.Plugins, "docker-buildx.exe"): "buildx"} {
		if data, _ := os.ReadFile(path); string(data) != want {
			t.Errorf("%s: %q", path, data)
		}
	}
	if !installedIn(b.Dir) {
		t.Error("it does not know that it is installed")
	}
	if _, err := os.Stat(b.cache()); err == nil {
		t.Error("the downloads were left")
	}
	calls := strings.Join(b.pc.calls, ",")
	if strings.Contains(calls, "admin") || !strings.Contains(calls, "docker rmi") || strings.Contains(calls, "--shutdown") {
		t.Error(calls)
	}
}

// A docker command and plugins of the person's own stay.
func TestSetupKeepsWhatIsThere(t *testing.T) {
	b := newBench(t)
	b.pc.docker = `C:\tools\docker.exe`
	if err := os.MkdirAll(b.Plugins, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.Plugins, "docker-compose.exe"), []byte("mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(b.Plugins, "docker-compose.exe")); string(data) != "mine" || b.asked != 3 {
		t.Error(string(data), b.asked)
	}
	if strings.Contains(strings.Join(b.pc.calls, ","), "path") {
		t.Error("PATH was changed for nothing")
	}
}

func problem(t *testing.T, err error, code string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code {
		t.Fatalf("%v, want %s", err, code)
	}
}

func TestSetupInstallsWSLAndGoesOnAfterTheRestart(t *testing.T) {
	b := newBench(t)
	b.pc.version, b.pc.restart, b.pc.refuse = "", true, &Problem{Code: Declined, Text: "no"}
	problem(t, b.Run(t.Context()), Declined)
	b.pc.refuse = nil
	problem(t, b.Run(t.Context()), NeedsRestart)
	if got := b.states(); got != "computer:done wsl:failed download:todo distro:todo command:todo engine:todo try:todo" {
		t.Error(got)
	}
	// Tried again before the restart: nobody is asked for administrator rights again.
	problem(t, b.Run(t.Context()), NeedsRestart)
	admin := 0
	for _, c := range b.pc.calls {
		if c == "admin --install --no-distribution" {
			admin++
		}
	}
	if admin != 2 {
		t.Error(admin, b.pc.calls)
	}
	b.pc.booted, b.pc.restart = time.Now().Add(time.Second), false
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestSetupUpdatesAnOldWSL(t *testing.T) {
	b := newBench(t)
	b.pc.version = "2.0.9.0"
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(b.pc.calls, ","), "admin --update") {
		t.Error(b.pc.calls)
	}
}

func TestSetupLooksAtTheComputer(t *testing.T) {
	for code, do := range map[string]func(*fake){
		OtherArch:  func(f *fake) { f.arch = "arm64" },
		OldWindows: func(f *fake) { f.build = 17763 },
		DiskFull:   func(f *fake) { f.free = 1 << 30 },
	} {
		b := newBench(t)
		do(b.pc)
		problem(t, b.Run(t.Context()), code)
		if len(b.pc.calls) != 0 {
			t.Error(code, b.pc.calls)
		}
	}
}

func TestSetupDownload(t *testing.T) {
	b := newBench(t)
	whole := b.served[engineFile.Name]
	b.served[engineFile.Name] = append([]byte("x"), whole[1:]...)
	err := b.Run(t.Context())
	problem(t, err, NoNetwork)
	if !strings.Contains(err.Error(), "not the file it should be") || len(b.pc.distros) != 0 {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(b.cache(), engineFile.Name)); err == nil {
		t.Error("a file that is not the right one was kept")
	}
	// What came whole is not asked for again, nor is a file put there by hand.
	os.WriteFile(filepath.Join(b.cache(), engineFile.Name), whole, 0o644)
	b.asked = 0
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.asked != 3 {
		t.Error("asked for", b.asked)
	}
	var s Step
	for _, x := range b.shown {
		if x.Steps[2].State == "done" {
			s = x.Steps[2]
		}
	}
	if s.Total == 0 || s.Done != s.Total {
		t.Errorf("%+v", s)
	}
}

func TestDownloadThatStandsStill(t *testing.T) {
	was := stalled
	stalled = 50 * time.Millisecond
	defer func() { stalled = was }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("a"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	err := File{Name: "f", URL: srv.URL, Size: 2}.fetch(t.Context(), srv.Client(), t.TempDir(), func(int64) {})
	if err == nil || !strings.Contains(err.Error(), "nothing came for") {
		t.Error(err)
	}
}

func TestSetupTellsWhyTheEngineDoesNotStart(t *testing.T) {
	b := newBench(t)
	b.pc.state = Status{State: "failed", Problem: &Problem{Code: NoVirtualization, Text: "HCS_E_HYPERV_NOT_INSTALLED"}}
	problem(t, b.Run(t.Context()), NoVirtualization)
	if installedIn(b.Dir) {
		t.Error("it is taken for installed")
	}
	// The distribution is there: the next attempt does not make it again.
	b.pc.state = Status{State: "running"}
	b.pc.calls = nil
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(b.pc.calls, ","), "--import") {
		t.Error(b.pc.calls)
	}
}

func TestSetupTriesAFolder(t *testing.T) {
	b := newBench(t)
	good := b.Docker
	b.Docker = func(ctx context.Context, in io.Reader, args ...string) (string, error) {
		switch args[0] {
		case "logs":
			return "", nil
		case "inspect":
			return "false\n", nil
		}
		return good(ctx, in, args...)
	}
	problem(t, b.Run(t.Context()), Folder)
	if !strings.Contains(strings.Join(b.pc.calls, ","), "docker rmi") {
		t.Error("the trial's image was left")
	}
}

func TestVersions(t *testing.T) {
	if v := wslVersion("WSL version: 2.6.1.0\r\nKernel version: 6.6"); v != "2.6.1.0" {
		t.Error(v)
	}
	if v := wslVersion("Invalid command line option: --version\n"); v != "" {
		t.Error(v)
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.4.3.0", "2.4.4", true}, {"2.4.4.0", "2.4.4", false}, {"2.10.0", "2.4.4", false}, {"3.0.5.0", "2.4.4", false}} {
		if older(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

func TestPlace(t *testing.T) {
	to := filepath.Join(t.TempDir(), "a", "x.exe")
	for _, text := range []string{"one", "two"} {
		if err := place(strings.NewReader(text), to); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(to); string(b) != text {
			t.Error(string(b))
		}
	}
	if left, _ := os.ReadDir(filepath.Dir(to)); len(left) != 1 {
		t.Error(fmt.Sprint(left))
	}
}

// Beside Docker Desktop its command and plugins are used; once it is gone, Rıhtım brings them.
func TestSetupBesideDockerDesktop(t *testing.T) {
	b := newBench(t)
	b.pc.docker, b.Beside = `C:\Program Files\Docker\Docker\resources\bin\docker.exe`, true
	if b.LacksCommand() {
		t.Error("Docker Desktop's command is not seen")
	}
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err, b.log.String())
	}
	if list, _ := os.ReadDir(b.Plugins); len(list) > 0 || b.asked != 2 {
		t.Errorf("%d plugins would be taken before Docker Desktop's, %d downloads", len(list), b.asked)
	}
	b.pc.docker, b.Beside = "", false
	if !b.LacksCommand() {
		t.Fatal("the missing command is not noticed")
	}
	if err := b.BringCommand(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(b.bin(), "docker.exe"), filepath.Join(b.Plugins, "docker-compose.exe"), filepath.Join(b.Plugins, "docker-buildx.exe")} {
		if _, err := os.Stat(f); err != nil {
			t.Error(err)
		}
	}
	if b.LacksCommand() || !strings.Contains(strings.Join(b.pc.calls, ","), "path") {
		t.Error("it is not found afterwards")
	}
}
