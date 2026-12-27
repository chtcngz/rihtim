//go:build linux

package ownengine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
	"github.com/chtcngz/rihtim/internal/ownengine/outside"
)

const engineBox = "rihtim-engine-net"

func sh(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// The engine's real distribution, in a container that takes the place of WSL, and a helper outside of
// it that takes Windows'. The container's own way out is then closed, as a VPN may do, and all there is
// leads through the helper. The network's proxy is this computer's (HTTPS_PROXY), with the certificates
// of SSL_CERT_FILE, where it has one.
func TestE2ENetworkByWindows(t *testing.T) {
	work := os.Getenv("RIHTIM_TEST_ENGINE_NET")
	if work == "" {
		t.Skip("downloads Docker's engine and runs it in a privileged container: RIHTIM_TEST_ENGINE_NET=<a folder for the downloads>")
	}
	begun := time.Now()
	took := func(what string) { t.Logf("%6.1f s  %s", time.Since(begun).Seconds(), what); begun = time.Now() }
	ctx := t.Context()
	program := filepath.Join(t.TempDir(), "agent")
	build := exec.Command("go", "build", "-o", program, "../../cmd/engine-agent")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, f := range []File{rootFile, engineFile} {
		if err := f.fetch(ctx, webClient(), work, func(int64) {}); err != nil {
			t.Fatal(err)
		}
	}
	agentBytes, _ := os.ReadFile(program)
	root, _ := os.Open(filepath.Join(work, rootFile.Name))
	engine, _ := os.Open(filepath.Join(work, engineFile.Name))
	image := exec.Command("docker", "import", "-", engineBox)
	in, _ := image.StdinPipe()
	if err := image.Start(); err != nil {
		t.Fatal(err)
	}
	if err := buildDistro(in, root, engine, agentBytes, time.Now()); err != nil {
		t.Fatal(err)
	}
	in.Close()
	if err := image.Wait(); err != nil {
		t.Fatal(err)
	}
	_, _ = sh(t, "docker", "rm", "-fv", engineBox)
	if out, err := sh(t, "docker", "run", "-d", "--privileged", "--name", engineBox, "-v", "/var/lib/docker", "-v", "/var/lib/containerd", engineBox, "sleep", "infinity"); err != nil {
		t.Fatal(out)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-fv", engineBox).Run() })
	inside := func(args ...string) (string, error) {
		return sh(t, append([]string{"docker", "exec", engineBox}, args...)...)
	}
	took("distribution there")

	// Its own way out is closed before anything else: the setup has to do without, too.
	for _, chain := range []string{"INPUT", "OUTPUT", "FORWARD"} {
		dir := map[string]string{"INPUT": "-i", "OUTPUT": "-o", "FORWARD": "-o"}[chain]
		if out, err := sh(t, "nsenter", "-t", first(sh(t, "docker", "inspect", "-f", "{{.State.Pid}}", engineBox)), "-n", "iptables", "-A", chain, dir, "eth0", "-j", "DROP"); err != nil {
			t.Fatal(out)
		}
	}
	if out, err := inside("wget", "-T", "3", "-q", "-O-", "http://dl-cdn.alpinelinux.org/"); err == nil {
		t.Fatal("the way out is not closed: ", out)
	}

	took("way out closed")
	pem, _ := os.ReadFile(os.Getenv("SSL_CERT_FILE"))
	roots := exec.Command("docker", "exec", "-i", engineBox, "/"+agentPath, "roots")
	roots.Stdin = bytes.NewReader(pem)
	if out, err := roots.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	took("certificates there")
	proxy := func(u *url.URL) (*url.URL, error) {
		return http.ProxyFromEnvironment(&http.Request{URL: u})
	}
	apk := exec.Command("docker", "exec", "-i", engineBox, "/"+agentPath, "by-windows", "sh", "-c", "command -v iptables >/dev/null || apk add --no-cache iptables ip6tables ca-certificates")
	stdin, _ := apk.StdinPipe()
	stdout, _ := apk.StdoutPipe()
	var said bytes.Buffer
	apk.Stderr = &said
	if err := apk.Start(); err != nil {
		t.Fatal(err)
	}
	sess, err := channel.Client(channel.Pair{Reader: stdout, WriteCloser: stdin})
	if err != nil {
		t.Fatal(err)
	}
	web := outside.Web{Proxy: proxy, Dial: func(ctx context.Context, a string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", a)
	}}
	go sess.Serve(func(_ channel.Kind, _ int, c net.Conn) { web.Serve(c) })
	if err := apk.Wait(); err != nil {
		t.Fatalf("%v %s", err, said.String())
	}
	took("packages there: " + said.String())

	// A server of the company's, on an address only "Windows" reaches.
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "company "+r.Host) }))
	defer inner.Close()
	_, port, _ := net.SplitHostPort(inner.Listener.Addr().String())
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		b := make([]byte, 2000)
		for {
			n, from, err := echo.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = echo.WriteTo(append([]byte("echo "), b[:n]...), from)
		}
	}()
	h := &Helper{App: "t", Events: &Events{Path: filepath.Join(t.TempDir(), "events")}, Dir: t.TempDir(),
		End: func(context.Context) error { return nil }, Owner: func(int) string { return "" }, Busy: func(int) bool { return true },
		Pauses: []time.Duration{time.Second}, Tick: 200 * time.Millisecond,
		Net: Net{Proxy: proxy, Roots: func() ([]byte, error) { return pem, nil }, Every: time.Second,
			Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				host, p, _ := net.SplitHostPort(address)
				if host == "10.99.0.7" {
					address = net.JoinHostPort("127.0.0.1", p)
				}
				return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, address)
			}},
		Connect: func(context.Context) (Channel, error) {
			c := exec.Command("docker", "exec", "-i", engineBox, "/"+agentPath, "connect")
			in, _ := c.StdinPipe()
			out, _ := c.StdoutPipe()
			var said bytes.Buffer
			c.Stderr = &said
			if err := c.Start(); err != nil {
				return Channel{}, err
			}
			return Channel{channel.Pair{Reader: out, WriteCloser: in}, func() string { return said.String() }}, nil
		}}
	h.setUp()
	go h.Run(ctx)
	t.Cleanup(func() {
		if t.Failed() {
			for _, f := range []string{"/var/log/rihtim-agent.log", "/var/log/dockerd.log"} {
				out, _ := exec.Command("docker", "exec", engineBox, "tail", "-n", "25", f).CombinedOutput()
				t.Logf("%s\n%s", f, out)
			}
			t.Logf("%+v", h.networkState(context.Background()))
		}
	})
	if err := h.up(ctx); err != nil {
		t.Fatal(err)
	}
	took("engine runs")
	wait := time.Now()
	for !h.way.now().ByWindows && time.Since(wait) < 40*time.Second {
		time.Sleep(100 * time.Millisecond)
	}
	took("by windows")

	k := h.checkNetwork(ctx, checkHost)
	if k.Code != "" || k.Engine.Direct.OK {
		t.Errorf("%+v", k)
	}
	took(fmt.Sprintf("checked: %+v", *k))
	const alpine = "mirror.gcr.io/library/alpine:3.22"
	if out, err := inside("docker", "pull", "-q", alpine); err != nil {
		t.Fatalf("pull: %s", out)
	}
	took("pulled")
	run := func(want string, script string) {
		t.Helper()
		out, err := inside("docker", "run", "--rm", alpine, "sh", "-c", script)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("%s: %v %s", script, err, out)
		}
		took(script)
	}
	run("company 10.99.0.7", "wget -T 5 -qO- http://10.99.0.7:"+port+"/")
	run("company", "wget -T 5 -qO- http://host.docker.internal:"+port+"/")
	run("refused", "wget -T 5 -qO- http://10.99.0.7:1/ 2>&1; true")
	_, uport, _ := net.SplitHostPort(echo.LocalAddr().String())
	run("echo hi", "echo hi | nc -u -w 2 10.99.0.7 "+uport)
	run("", "nslookup dl-cdn.alpinelinux.org")
	run("<html", "wget -T 10 -qO- http://dl-cdn.alpinelinux.org/")
}

func first(s string, _ error) string { return s }
