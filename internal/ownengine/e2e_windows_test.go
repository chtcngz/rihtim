package ownengine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/mem"
	"golang.org/x/sys/windows/registry"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
	"github.com/chtcngz/rihtim/internal/run"
)

// The helper of these tests is this program, as the app's is the app.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == HelperFlag {
		app, _ := os.ReadFile(filepath.Join(Dir(), "test-version"))
		if err := RunHelper(string(app), func() bool { _, err := os.Stat(filepath.Join(Dir(), "test-desktop")); return err == nil }); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == TryFlag {
		return
	}
	if len(os.Args) == 3 && os.Args[1] == updateFlag {
		if err := updateChild(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func cli(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "docker", args...)
	c.Stdin = strings.NewReader(stdin)
	c.Env = append(os.Environ(), "COMPOSE_PROGRESS=plain", "BUILDKIT_PROGRESS=plain")
	var b bytes.Buffer
	c.Stdout, c.Stderr = &b, &b
	c.WaitDelay = 5 * time.Second
	err := c.Run()
	return strings.TrimSpace(b.String()), err
}

func appVersion(t *testing.T, v string) {
	t.Helper()
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(), "test-version"), []byte(v), 0o644); err != nil {
		t.Fatal(err)
	}
}

func installer(t *testing.T) *Installer {
	home, _ := os.UserHomeDir()
	begun := time.Now()
	return &Installer{Dir: Dir(), Plugins: filepath.Join(home, ".docker", "cli-plugins"), Computer: NewComputer("t1"), Log: t.Output(), Show: func(s Setup) {
		for _, x := range s.Steps {
			if x.State == "doing" && (x.Done == 0 || x.Done == x.Total) {
				t.Logf("%6.1f s  %s", time.Since(begun).Seconds(), x.ID)
			}
		}
	}, Docker: func(ctx context.Context, in io.Reader, args ...string) (string, error) {
		c := exec.CommandContext(ctx, "docker", append([]string{"-H", Host}, args...)...)
		c.Stdin = in
		var b bytes.Buffer
		c.Stdout, c.Stderr = &b, &b
		if err := c.Run(); err != nil {
			return b.String(), fmt.Errorf("docker %v: %w: %s", args, err, b.String())
		}
		return b.String(), nil
	}}
}

// The whole of it on a Windows without Docker: set up, used, broken, replaced and removed. It installs
// and changes WSL, so only where it is asked for: GitHub's machine.
func TestE2EOwnEngine(t *testing.T) {
	if os.Getenv("RIHTIM_TEST_OWN_ENGINE") == "" {
		t.Skip("sets up a WSL distribution on this computer: RIHTIM_TEST_OWN_ENGINE=1")
	}
	if _, err := AgentProgram(); err != nil {
		t.Fatal(err)
	}
	version := func(v string) { appVersion(t, v) }
	ctx := t.Context()
	begun := time.Now()
	took := func(what string) { t.Logf("%6.1f s  %s", time.Since(begun).Seconds(), what); begun = time.Now() }
	version("t1")
	i := installer(t)
	if err := i.Run(ctx); err != nil {
		t.Logf("%+v", Now(ctx))
		for _, e := range History(20) {
			t.Logf("%+v %+v", e, e.Problem)
		}
		t.Fatal(err)
	}
	took("set up")
	if !Installed() {
		t.Error("it is not known to be set up")
	}
	if st := Now(ctx); st.State != "running" || !st.Usual {
		t.Errorf("%+v", st)
	}

	// As every tool finds Docker: no address given.
	ok := func(want, stdin string, args ...string) string {
		t.Helper()
		out, err := cli(t, stdin, args...)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("docker %s: %v\n%s\nwant %q", strings.Join(args, " "), err, out, want)
		}
		return out
	}
	ok(DockerVersion, "", "version", "--format", "{{.Server.Version}}")
	ok("Alpine Linux", "", "info", "--format", "{{.OperatingSystem}}")
	const nginx, alpine = "mirror.gcr.io/library/nginx:alpine", "mirror.gcr.io/library/alpine:3"
	ok("", "", "pull", "-q", nginx)
	ok("", "", "pull", "-q", alpine)
	took("images pulled")

	work := filepath.Join(t.TempDir(), "Şeyd'in projesi")
	site := filepath.Join(work, "site")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"site/index.html": "from-windows", "Dockerfile": "FROM " + alpine + "\nCOPY site /site\nRUN cat /site/index.html\n",
		"compose.yaml": "services:\n  web:\n    image: " + nginx + "\n    ports: [\"18089:80\"]\n    volumes: [\"./site:/usr/share/nginx/html:ro\"]\n    restart: unless-stopped\n",
	} {
		if err := os.WriteFile(filepath.Join(work, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project := []string{"compose", "-p", "ownengine", "-f", filepath.Join(work, "compose.yaml")}
	ok("", "", append(project, "up", "-d")...)
	page := func(address string) string {
		c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		var last string
		for range 40 {
			r, err := c.Get(address)
			if err == nil {
				b, _ := io.ReadAll(r.Body)
				r.Body.Close()
				if r.StatusCode == 200 {
					return string(b)
				}
				last = r.Status
			} else {
				last = err.Error()
			}
			time.Sleep(500 * time.Millisecond)
		}
		return last
	}
	for _, h := range []string{"127.0.0.1", "localhost"} {
		if got := page("http://" + h + ":18089/"); got != "from-windows" {
			t.Errorf("the page at %s: %s", h, got)
		}
	}
	ok(site, "", "inspect", "-f", "{{range .Mounts}}{{.Source}}{{end}}", "ownengine-web-1")
	took("compose, a folder and a port")
	ok("hello", "hello", "run", "-i", "--rm", alpine, "cat")
	ok("from-windows", "", "build", "--progress=plain", "--no-cache", "-t", "ownengine-try", work)
	ok("from-windows", "", "exec", "ownengine-web-1", "cat", "/usr/share/nginx/html/index.html")
	took("stdin, build, exec")

	// A program of Windows that listens on localhost alone, as an IDE's does.
	ide, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ide.Close()
	go http.Serve(ide, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "from-the-ide") }))
	port := ide.Addr().(*net.TCPAddr).Port
	ok("from-the-ide", "", "run", "--rm", alpine, "wget", "-T", "10", "-qO-", fmt.Sprintf("http://host.docker.internal:%d/", port))
	// One nothing listens on is refused, not taken and dropped: Rıhtım's switch looks that way whether a
	// service runs in the IDE.
	if out, err := cli(t, "", "run", "--rm", alpine, "nc", "-z", "-w", "5", "host.docker.internal", "9"); err == nil {
		t.Error("a port nothing listens on is open", out)
	}
	ok("", "", "run", "--rm", alpine, "nc", "-z", "-w", "5", "host.docker.internal", fmt.Sprint(port))
	// The same port for a container: refused, with the program's name.
	if out, err := cli(t, "", "run", "--rm", "-p", fmt.Sprintf("%d:80", port), nginx); err == nil || !strings.Contains(out, "already in use on Windows by") {
		t.Errorf("a taken port: %v %s", err, out)
	}
	took("host.docker.internal, a taken port")
	at := time.Now()
	ok("", "", "run", "--rm", alpine, "sh", "-c", "head -c 200000000 /dev/zero | tr '\\0' x | tail -c 1")
	if out, err := exec.CommandContext(ctx, "cmd", "/c", "docker run --rm "+alpine+" head -c 200000000 /dev/zero > NUL").CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
	t.Logf("200 MB through the channel: %s", time.Since(at).Round(100*time.Millisecond))

	runs := func(what string, limit time.Duration) {
		t.Helper()
		from := time.Now()
		for time.Since(from) < limit {
			if out, err := cli(t, "", "inspect", "-f", "{{.State.Running}}", "ownengine-web-1"); err == nil && out == "true" && page("http://127.0.0.1:18089/") == "from-windows" {
				t.Logf("%s: back after %s", what, time.Since(from).Round(100*time.Millisecond))
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
		t.Errorf("%s: not back; %+v", what, Now(ctx))
	}
	since := func(kind string) bool {
		for _, e := range History(50) {
			if e.Kind == kind {
				return true
			}
		}
		return false
	}
	if out, err := runWSL(ctx, nil, "-d", Distro, "-u", "root", "-e", "pkill", "-9", "dockerd"); err != nil {
		t.Error(out, err)
	}
	time.Sleep(time.Second)
	runs("dockerd killed", 2*time.Minute)
	if t.Failed() {
		out, _ := cli(t, "", "inspect", "-f", "{{json .State}} {{json .HostConfig.RestartPolicy}}", "ownengine-web-1")
		t.Log(out)
	}
	for range 20 { // the helper looks every 5 s while the engine runs
		if since("crashed") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !since("crashed") {
		t.Errorf("the crash is not kept: %+v", History(9))
	}
	if out, err := runWSL(ctx, nil, "--shutdown"); err != nil {
		t.Error(out, err)
	}
	time.Sleep(2 * time.Second)
	runs("WSL shut down", 3*time.Minute)
	if !since("lost") {
		t.Errorf("it is not kept that WSL went: %+v", History(9))
	}

	// A newer app: its helper takes over, and the containers do not notice.
	started := ok("", "", "inspect", "-f", "{{.State.StartedAt}}", "ownengine-web-1")
	version("t2")
	if err := Launch(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	runs("the helper replaced", time.Minute)
	if st := Now(ctx); st.App != "t2" {
		t.Errorf("%+v", st)
	}
	ok(started, "", "inspect", "-f", "{{.State.StartedAt}}", "ownengine-web-1")
	took("broken and replaced")

	networks(t, ok, alpine)
	runs("the networks tried", time.Minute)
	started = ok("", "", "inspect", "-f", "{{.State.StartedAt}}", "ownengine-web-1") // it was restarted for a certificate
	took("networks")

	// Docker Desktop is installed later: its address is left to it.
	marker := filepath.Join(Dir(), "test-desktop")
	os.WriteFile(marker, nil, 0o644)
	usual := func(want bool) {
		for range 30 {
			if Now(ctx).Usual == want {
				return
			}
			time.Sleep(time.Second)
		}
		t.Errorf("Docker's usual address: want %v, %+v", want, Now(ctx))
	}
	usual(false)
	ok("true", "", "-H", Host, "inspect", "-f", "{{.State.Running}}", "ownengine-web-1")
	os.Remove(marker)
	usual(true)

	if idle, err := time.ParseDuration(os.Getenv("RIHTIM_TEST_IDLE")); err == nil {
		time.Sleep(idle)
		ok(started, "", "inspect", "-f", "{{.State.StartedAt}}", "ownengine-web-1")
		took("nobody used it")
	}

	if err := Stop(ctx); err != nil {
		t.Error(err)
	}
	if out, err := cli(t, "", "ps"); err == nil || !strings.Contains(out, "is stopped") {
		t.Errorf("stopped: %v %s", err, out)
	}
	if out, _ := runWSL(ctx, nil, "--list", "--running", "--quiet"); strings.Contains(out, Distro) {
		t.Error("its distribution still runs:", out)
	}
	if err := Start(ctx, "t2"); err != nil {
		t.Error(err)
	}
	runs("started again", time.Minute)
	took("stopped and started")

	// The second setup has nothing left to do.
	if err := i.Run(ctx); err != nil {
		t.Error(err)
	}
	took("set up once more")
	naps(t, ok, append(project, "down"))
	took("closed and opened again")
	version("t1")
	if err := Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if out, _ := runWSL(ctx, nil, "--list", "--quiet"); strings.Contains(out, Distro) {
		t.Error("its distribution is still there:", out)
	}
	if _, err := os.Stat(Dir()); err == nil {
		t.Error("its folder is still there")
	}
	for key, value := range map[string]string{runKey: runValue, envKey: "Path"} {
		k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		if v, _, _ := k.GetStringValue(value); strings.Contains(strings.ToLower(v), `rihtim\engine`) {
			t.Errorf("%s: %s", value, v)
		}
		k.Close()
	}
	took("removed")
}

// naps has the engine closed for want of use, and opened by a docker command: what the computer gets
// back, and how long that command waits.
func naps(t *testing.T, ok func(want, stdin string, args ...string) string, down []string) {
	ctx := t.Context()
	vm := func() int { // MB of WSL's virtual machine
		out, _ := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command",
			"[int]((Get-Process vmmem*,vmwp -ErrorAction SilentlyContinue | Measure-Object WorkingSet64 -Sum).Sum/1MB)").Output()
		n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		return n
	}
	free := func() uint64 { m, _ := mem.VirtualMemory(); return m.Available >> 20 }
	if err := SetNap(ctx, 1); err != nil {
		t.Error(err)
		return
	}
	time.Sleep(70 * time.Second)
	if st := Now(ctx); st.State != agent.Running {
		t.Errorf("a container runs, and it is %s", st.State)
	}
	ok("", "", down...)
	before, had := vm(), free()
	began, last := time.Now(), ""
	for Now(ctx).State != Asleep {
		if st := Now(ctx); fmt.Sprint(st.LastUse, len(st.InUse)) != last {
			last = fmt.Sprint(st.LastUse, len(st.InUse))
			t.Logf("%s: last use %s; under way %v", time.Since(began).Round(time.Second), st.LastUse, st.InUse)
		}
		if time.Since(began) > 3*time.Minute {
			t.Errorf("it is not closed: %+v", Now(ctx))
			out, _ := cli(t, "", "ps")
			t.Log(out)
			return
		}
		time.Sleep(time.Second)
	}
	t.Logf("closed %s after the last use", time.Since(began).Round(time.Second))
	time.Sleep(90 * time.Second) // WSL ends its machine a minute after the last distribution
	if out, _ := runWSL(ctx, nil, "--list", "--running", "--quiet"); strings.Contains(out, Distro) {
		t.Errorf("its distribution still runs: %s %+v", out, Now(ctx))
	}
	t.Logf("WSL's memory: %d MB, now %d MB; free: %d MB, now %d MB", before, vm(), had, free())
	t.Setenv("DOCKER_CUSTOM_HEADERS", run.LookHeader+"=1")
	if out, err := cli(t, "", "ps"); err == nil || !strings.Contains(out, "asleep") || Now(ctx).State != Asleep {
		t.Errorf("one that only looks: %v %s", err, out)
	}
	os.Unsetenv("DOCKER_CUSTOM_HEADERS")
	began = time.Now()
	ok(DockerVersion, "", "version", "--format", "{{.Server.Version}}")
	t.Logf("the first docker command, WSL's machine closed too: %s", time.Since(began).Round(100*time.Millisecond))
	for began = time.Now(); Now(ctx).State != Asleep && time.Since(began) < 3*time.Minute; {
		time.Sleep(200 * time.Millisecond)
	}
	began = time.Now()
	ok("hello", "", append([]string{"run", "--rm"}, "mirror.gcr.io/library/alpine:3", "echo", "hello")...)
	t.Logf("docker run while it was just being closed: %s", time.Since(began).Round(100*time.Millisecond))
	if err := SetNap(ctx, 15); err != nil {
		t.Error(err)
	}
}

// brokenEngine is a Docker whose dockerd says it is version and does not start; on its way it does what
// spoil says.
func brokenEngine(t *testing.T, version, spoil string) File {
	t.Helper()
	script := "#!/bin/sh\ncase $1 in\n--version) echo Docker version " + version + ", build broken;;\n--validate) ;;\n*) " + spoil + "; echo failed to start daemon: made to fail >&2; exit 1;;\nesac\n"
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	_ = w.WriteHeader(&tar.Header{Name: "docker/dockerd", Mode: 0o755, Size: int64(len(script))})
	_, _ = io.WriteString(w, script)
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(b.Bytes()) }))
	t.Cleanup(s.Close)
	return File{Name: "docker-" + version + ".tgz", URL: s.URL, Size: int64(b.Len()), Sum: fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))}
}

// An engine of last year is taken to this Rıhtım's Docker, with updates on the way that do not work: the
// containers and what they wrote are there after each.
func TestE2EOwnEngineUpdate(t *testing.T) {
	if os.Getenv("RIHTIM_TEST_OWN_ENGINE") == "" {
		t.Skip("sets up a WSL distribution on this computer: RIHTIM_TEST_OWN_ENGINE=1")
	}
	ctx := t.Context()
	last, file := DockerVersion, engineFile
	t.Cleanup(func() { DockerVersion, engineFile = last, file })
	appVersion(t, "t1")
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	i := installer(t)
	DockerVersion, engineFile = "28.5.2", docker28
	if err := i.Run(ctx); err != nil {
		t.Fatal(err)
	}
	const nginx, alpine = "mirror.gcr.io/library/nginx:alpine", "mirror.gcr.io/library/alpine:3"
	ok := func(want string, args ...string) {
		t.Helper()
		if out, err := cli(t, "", args...); err != nil || !strings.Contains(out, want) {
			t.Fatalf("docker %s: %v\n%s\nwant %q", strings.Join(args, " "), err, out, want)
		}
	}
	ok("", "run", "-d", "--name", "up-web", "--restart", "unless-stopped", "-p", "18090:80", nginx)
	ok("", "run", "-d", "--name", "up-plain", "-v", "up-data:/data", alpine, "sh", "-c", "[ -e /data/x ] || echo from-28 >/data/x; exec sleep 100000")
	ok("", "create", "--name", "up-off", alpine, "true")
	// What has to be so after every change, whether it worked or not.
	as := func(version string) {
		t.Helper()
		ok(version, "version", "--format", "{{.Server.Version}}")
		for _, c := range []string{"up-web", "up-plain"} {
			ok("true", "inspect", "-f", "{{.State.Running}}", c)
		}
		ok("created", "inspect", "-f", "{{.State.Status}}", "up-off")
		ok("from-28", "exec", "up-plain", "cat", "/data/x")
		var r *http.Response
		var err error
		for range 40 {
			if r, err = http.Get("http://127.0.0.1:18090/"); err == nil {
				r.Body.Close()
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err != nil {
			t.Error("the port:", err)
		}
		if v := VersionsHere(); v.Now != version || v.Unfinished {
			t.Errorf("%+v", v)
		}
		if list, _ := os.ReadDir(i.disk()); len(list) != 1 {
			t.Error("left on the disk:", list)
		}
		if list, _ := os.ReadDir(filepath.Join(i.Dir, "before")); len(list) != 0 {
			t.Error("a copy was left:", list)
		}
	}
	update := func(version string, f File, works bool) {
		t.Helper()
		begun := time.Now()
		DockerVersion, engineFile = version, f
		err := i.Update(ctx)
		t.Logf("%6.1f s  the update to %s: %v", time.Since(begun).Seconds(), version, err)
		if works != (err == nil) {
			t.Fatalf("%v %+v %+v", err, VersionsHere(), Now(ctx))
		}
	}
	as("28.5.2")
	update("29.99.0", brokenEngine(t, "29.99.0", "rm -rf /var/lib/docker/volumes /var/lib/docker/containers"), false)
	as("28.5.2")
	if r := VersionsHere().Refused; r == nil || !strings.Contains(fmt.Sprintf("%+v", r.Problem), "made to fail") {
		t.Errorf("%+v", r)
	}
	update("29.10.1", static("29.10.1", 78759647, "061642059fa7f2ed9b2f04a327a951cff4249585cf04b2661c2a6539197c9962"), true)
	as("29.10.1")
	update("29.99.1", brokenEngine(t, "29.99.1", "true"), false)
	as("29.10.1")
	update(last, file, true)
	as(last)
	if err := i.Back(ctx); err != nil {
		t.Fatal(err)
	}
	as("29.10.1")
	// The computer goes off just after it was turned over: it is finished by the next start of Rıhtım.
	ran, err := i.Docker(ctx, nil, "ps", "-q", "--no-trunc")
	if err != nil {
		t.Fatal(err)
	}
	_ = i.mark(func(m *marker) {
		m.Change = &Change{From: "29.10.1", To: last, Switched: time.Now(), Containers: strings.Fields(ran)}
	})
	if err := errors.Join(i.turn(ctx, last), i.stop(ctx)); err != nil {
		t.Fatal(err)
	}
	if err := i.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	as(last)
}
