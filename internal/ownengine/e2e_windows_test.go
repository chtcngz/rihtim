package ownengine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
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

// The whole of it on a Windows without Docker: set up, used, broken, replaced and removed. It installs
// and changes WSL, so only where it is asked for: GitHub's machine.
func TestE2EOwnEngine(t *testing.T) {
	if os.Getenv("RIHTIM_TEST_OWN_ENGINE") == "" {
		t.Skip("sets up a WSL distribution on this computer: RIHTIM_TEST_OWN_ENGINE=1")
	}
	if _, err := AgentProgram(); err != nil {
		t.Fatal(err)
	}
	version := func(v string) {
		if err := os.MkdirAll(Dir(), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(Dir(), "test-version"), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	home, _ := os.UserHomeDir()
	begun := time.Now()
	took := func(what string) { t.Logf("%6.1f s  %s", time.Since(begun).Seconds(), what); begun = time.Now() }
	version("t1")
	i := &Installer{Dir: Dir(), Plugins: filepath.Join(home, ".docker", "cli-plugins"), Computer: NewComputer("t1"), Log: t.Output(), Show: func(s Setup) {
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
