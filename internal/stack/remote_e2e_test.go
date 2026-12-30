package stack

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/state"
)

// serverHere makes this computer's own OpenSSH server and Docker the "server" lab of this process.
func serverHere(t *testing.T) {
	t.Helper()
	const sshd = "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("no OpenSSH server")
	}
	was := docker.DefaultManager()
	sock, isUnix := strings.CutPrefix(was.ActiveClient().EffectiveHost(), "unix://")
	if !isUnix || CheckDocker(t.Context()) != nil {
		t.Skip("no Docker engine on a socket")
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if me.Uid == "0" {
		if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	for _, key := range []string{"host", "client"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, key)).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	cfg := fmt.Sprintf("PidFile none\nStrictModes no\nUsePAM no\nPermitRootLogin prohibit-password\nPasswordAuthentication no\nAuthorizedKeysFile %s/client.pub\nHostKey %s/host\n", dir, dir)
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	life, end := context.WithCancel(context.Background())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			f, err := c.(*net.TCPConn).File()
			_ = c.Close()
			if err != nil {
				return
			}
			go func() {
				defer f.Close()
				cmd := exec.CommandContext(life, sshd, "-i", "-f", filepath.Join(dir, "config"))
				cmd.Stdin, cmd.Stdout = f, f
				_ = cmd.Run()
			}()
		}
	}()
	m := docker.NewContextManager(filepath.Join(dir, "contexts.json"))
	if _, err := m.Upsert(docker.DockerContext{ID: "lab", Name: "Lab", Type: docker.ContextSSH, Host: "ssh://" + l.Addr().String(), SSHUser: me.Username,
		SSHKeyPath: filepath.Join(dir, "client"), RemoteSocket: sock, SSHInsecureIgnoreHostKey: true}); err != nil {
		t.Fatal(err)
	}
	docker.SetDefaultManager(m)
	t.Cleanup(func() {
		docker.SetDefaultManager(was)
		m.Close()
		end()
		l.Close()
	})
	if err := m.Use("lab"); err != nil {
		t.Fatal(err)
	}
}

// A workspace on a server, from its first start until it is deleted: its files are there and follow what
// changes here, its gateway answers, and what it keeps there goes with it.
func TestE2EWorkspaceOnAServer(t *testing.T) {
	const image = "node:22-bookworm-slim"
	if exec.Command("docker", "image", "inspect", image).Run() != nil {
		t.Skip("missing image: " + image)
	}
	serverHere(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	root := t.TempDir()
	project := fmt.Sprintf("onserver-%d", time.Now().UnixNano())
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docker-compose.yml", fmt.Sprintf(`services:
  web:
    image: %s
    init: true
    command: ["node","-e","require('http').createServer((q,s)=>s.end(require('fs').readFileSync('/page/index.html'))).listen(80)"]
    ports: ["%d:80"]
    volumes: ["./page:/page:ro"]
`, image, port))
	write("rihtim.yaml", fmt.Sprintf("project: %s\ncompose: {files: [docker-compose.yml]}\ngateway: {kind: none}\n", project))
	write("page/index.html", "first")
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Update(func(st *state.State) { st.Engine = "lab" }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	t.Cleanup(func() {
		_ = exec.Command("docker", "compose", "-p", project, "down", "-v", "-t", "1").Run()
	})
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	copied := s.ServerCopy()
	if copied == "" || !strings.HasSuffix(copied, "/rihtim-workspaces/"+project) {
		t.Fatalf("the copy is at %q", copied)
	}
	if out, _ := exec.Command("docker", "inspect", "-f", "{{(index .Mounts 0).Source}}", project+"-web-1").Output(); !strings.HasPrefix(string(out), copied) {
		t.Errorf("the container reads %s", out)
	}
	get := func() string {
		c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
		if err != nil {
			return err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	answers := func(want string) {
		t.Helper()
		got := get()
		for end := time.Now().Add(15 * time.Second); got != want && time.Now().Before(end); got = get() {
			time.Sleep(100 * time.Millisecond)
		}
		if got != want {
			t.Fatalf("it answers %q, want %q", got, want)
		}
	}
	answers("first")

	// The server is this computer, as a Linux in WSL is: the port it publishes answers here already.
	write("page/index.html", "second")
	clashes, err := s.FollowServer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(clashes) != 0 {
		t.Errorf("clashes: %+v", clashes)
	}
	answers("second")

	// It is not started on another engine than its own.
	if _, err := s.Store.Update(func(st *state.State) { st.Engine = "elsewhere" }); err != nil {
		t.Fatal(err)
	}
	if err := s.Up(ctx, io.Discard); err == nil || !strings.Contains(err.Error(), "add it again") {
		t.Errorf("on another engine: %v", err)
	}
	if _, err := s.Store.Update(func(st *state.State) { st.Engine = "lab" }); err != nil {
		t.Fatal(err)
	}

	if err := s.Down(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	if err := s.DeleteServerCopy(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(copied); !os.IsNotExist(err) {
		t.Errorf("the copy is still there: %v", err)
	}
}

// The IDE here is reached from the containers of a workspace on a server, while something listens there,
// and nothing of the helper stays when the workspace stops.
func TestE2EBringHome(t *testing.T) {
	for _, image := range []string{"node:22-bookworm-slim", "docker:27-cli", "traefik:v3.6"} {
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			t.Skip("missing image: " + image)
		}
	}
	serverHere(t)
	relay := relayForTest(t)
	port := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	web, dash := port(), port()
	ide, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = http.Serve(ide, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "the IDE") }))
	}()
	t.Cleanup(func() { ide.Close() })
	root := t.TempDir()
	project := fmt.Sprintf("home-%d", time.Now().UnixNano())
	for name, text := range map[string]string{
		"docker-compose.yml": `services:
  api:
    image: node:22-bookworm-slim
    init: true
    command: ["node","-e","require('http').createServer((q,s)=>s.end('container')).listen(3000)"]
  caller:
    image: node:22-bookworm-slim
    init: true
    command: ["sleep","600"]
`,
		"rihtim.yaml": fmt.Sprintf(`project: %s
compose: {files: [docker-compose.yml]}
gateway: {port: %d, dashboard_port: %d}
switch: {grace: 2, stop_timeout: 1}
services:
  api: {port: 3000, local_port: %d, route: /, switch: true}
`, project, web, dash, ide.Addr().(*net.TCPAddr).Port),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Update(func(st *state.State) { st.Engine = "lab" }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", homeHelper(project), project+"-api-local").Run()
		_ = exec.Command("docker", "compose", "-p", project, "down", "-v", "-t", "1").Run()
		_ = exec.Command("docker", "network", "rm", homeHelper(project)).Run()
	})
	image := func(context.Context) (string, error) { return relay, nil }
	if err := s.BringHome(ctx, image); err != nil {
		t.Fatalf("before the workspace runs: %v", err)
	}
	var log strings.Builder
	if err := s.Up(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	ended := make(chan error, 1)
	go func() { ended <- s.BringHome(ctx, image) }()
	ask := "fetch('http://api:3000/').then(r=>r.text()).then(t=>console.log(t),e=>console.log('error '+e.cause))"
	got := ""
	for end := time.Now().Add(60 * time.Second); got != "the IDE" && time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		out, _ := exec.Command("docker", "exec", project+"-caller-1", "node", "-e", ask).CombinedOutput()
		got = strings.TrimSpace(string(out))
	}
	if got != "the IDE" {
		logs, _ := exec.Command("docker", "logs", project+"-switch-1").CombinedOutput()
		t.Fatalf("the service's name is answered by %q\n%s", got, logs)
	}
	if err := s.Down(ctx, &log); err != nil {
		t.Fatal(err, log.String())
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Error("the helper's keeper goes on after the workspace stopped")
	}
	if err := s.DeleteServerCopy(ctx); err != nil {
		t.Error(err)
	}
	if exec.Command("docker", "network", "inspect", homeHelper(project)).Run() == nil {
		t.Error("the helper's network is left behind")
	}
}

// relayForTest is an image with cmd/relay, as the desktop app brings it.
func relayForTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "relay"), "github.com/chtcngz/rihtim/cmd/relay")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	name := fmt.Sprintf("rihtim-relay-test:%d", time.Now().UnixNano())
	load := exec.Command("sh", "-c", `tar -C "$1" -c relay | docker import --change 'ENTRYPOINT ["/relay"]' --change 'USER 65532:65532' - "$2"`, "sh", dir, name)
	if out, err := load.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", "-f", name).Run() })
	return name
}

func TestPublishedBy(t *testing.T) {
	port := func(host string, n int, proto string) docker.Port {
		return docker.Port{Host: host, Public: n, Protocol: proto}
	}
	addr, names := publishedBy([]docker.Container{
		{Project: "shop", Service: "web", State: "running", Ports: []docker.Port{port("0.0.0.0", 80, "tcp"), port("::", 80, "tcp"), port("10.0.0.5", 81, "tcp"), port("", 53, "udp")}},
		{Project: "shop", Service: "old", State: "exited", Ports: []docker.Port{port("", 82, "tcp")}},
		{Project: "other", Service: "db", State: "running", Ports: []docker.Port{port("", 5432, "tcp")}},
		{Service: "api", Name: "shop-api-local", State: "running", Labels: map[string]string{standinProject: "shop"}, Ports: []docker.Port{port("127.0.0.1", 90, "tcp")}},
	}, "shop")
	if fmt.Sprint(addr) != "map[80:127.0.0.1:80 81:10.0.0.5:81 90:127.0.0.1:90]" || names[80] != "web" || names[90] != "api" {
		t.Errorf("%v %v", addr, names)
	}
}

// With COMPOSE_CONVERT_WINDOWS_PATHS compose would write D:\shop\web as /d/shop/web, which looks like
// a folder of the server: nothing would be copied.
func TestTheProjectIsReadWithThePathsOfThisComputer(t *testing.T) {
	t.Setenv("COMPOSE_CONVERT_WINDOWS_PATHS", "1")
	env := modelCommand(t.Context(), &config.Config{Root: t.TempDir()}, []string{"compose"}).Env
	if slices.Contains(env, "COMPOSE_CONVERT_WINDOWS_PATHS=1") || !slices.Contains(env, "COMPOSE_CONVERT_WINDOWS_PATHS=0") {
		t.Error("the setting reaches compose")
	}
}

func TestComeHome(t *testing.T) {
	c := &config.Config{Project: "shop"}
	model := map[string]any{"services": map[string]any{
		"api":          map[string]any{"extra_hosts": []any{"host.docker.internal=host-gateway", "db=10.0.0.1"}},
		"web":          map[string]any{"extra_hosts": []any{"host.docker.internal:host-gateway"}},
		c.SwitchName(): map[string]any{},
	}}
	comeHome(c, model)
	if got := fmt.Sprint(model); got != "map[services:map[api:map[extra_hosts:[db=10.0.0.1]] switch:map[environment:map[SWITCH_HOME_NETWORK:shop-rihtim-home]] web:map[]]]" {
		t.Error(got)
	}
}
