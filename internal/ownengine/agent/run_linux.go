package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/channel"
)

const (
	dir          = "/run/rihtim"
	socket       = dir + "/agent.sock"
	dockerSocket = "/var/run/docker.sock"
	Log          = "/var/log/dockerd.log"
	ownLog       = "/var/log/rihtim-agent.log"
)

// Main is the agent's program: "connect" is what the helper runs through wsl.exe, and it starts
// "serve" where that does not run; "roots" and "by-windows" are for the setup. They are two so that the engine and its containers go on while the
// helper is replaced by a newer one.
func Main(args []string) error {
	if len(args) > 1 && args[0] == "by-windows" {
		return byWindows(args[1:])
	}
	if len(args) == 1 {
		switch args[0] {
		case "roots":
			_, err := addRoots(os.Stdin)
			return err
		case "connect":
			return connect()
		case "serve":
			return serve()
		}
	}
	return errors.New("use: connect | serve | roots | by-windows <command>")
}

func connect() error {
	c, err := net.Dial("unix", socket)
	if err != nil {
		if err := background(); err != nil {
			return err
		}
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if c, err = net.Dial("unix", socket); err == nil {
				break
			}
			if time.Now().After(end) {
				return fmt.Errorf("the agent did not start: %w", err)
			}
		}
	}
	channel.Join(c.(*net.UnixConn), stdio{})
	return nil
}

type stdio struct{}

func (stdio) Read(b []byte) (int, error)  { return os.Stdin.Read(b) }
func (stdio) Write(b []byte) (int, error) { return os.Stdout.Write(b) }
func (stdio) Close() error {
	os.Stdin.Close()
	return os.Stdout.Close()
}

func background() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	_ = os.Rename(ownLog, ownLog+".1") // why the one before ended
	f, err := os.OpenFile(ownLog, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command(self, "serve")
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func serve() error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// One is enough, however many helpers come at once.
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil
	}
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	prepare()
	s := &Server{Socket: dockerSocket, Logs: []string{Log, Log + ".1", ownLog, ownLog + ".1"}, Disk: ownDisk("/")}
	s.Engine = &Supervisor{
		Command: s.dockerd, Log: Log, Ready: answers, Clean: func() { endContainers("/proc", 10*time.Second) },
		Pauses:  []time.Duration{time.Second, 3 * time.Second, 10 * time.Second, 30 * time.Second},
		Healthy: 10 * time.Minute, StopTimeout: 90 * time.Second,
	}
	if err := s.openGate(); err != nil { // the engine is of use without it
		log.Print("the way through Windows: ", err)
	}
	s.Engine.Start()
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			if err := s.Attach(c); err != nil {
				log.Print("a helper left: ", err)
			}
		}()
	}
}

func sh(script string) {
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
		log.Printf("%s: %v %s", script, err, out)
	}
}

func prepare() {
	// Left by a distribution that was ended: dockerd takes them for one that runs.
	sh("pidof dockerd >/dev/null || rm -f /var/run/docker.pid /var/run/docker/containerd/containerd.pid")
}

func (s *Server) dockerd() *exec.Cmd {
	program, env := engineAt(EngineLink)
	cmd := exec.Command(program, "--host", "unix://"+dockerSocket, "--host-gateway-ip", channel.HostIP)
	cmd.Env = env
	if s.gate { // a proxy named in daemon.json goes before it
		cmd.Env = append(cmd.Env, "HTTP_PROXY="+webProxy, "HTTPS_PROXY="+webProxy, "NO_PROXY=localhost,127.0.0.0/8,::1")
	}
	s.rootsUsed()
	return cmd
}

// engineAt is the dockerd link leads to, and an environment in which it finds the containerd and the
// runc it came with.
func engineAt(link string) (string, []string) {
	env := os.Environ()
	dir, err := filepath.EvalSymlinks(link)
	if err != nil {
		return "dockerd", env
	}
	program := filepath.Join(dir, "dockerd")
	if st, err := os.Stat(program); err != nil || st.Mode()&0o111 == 0 {
		return "dockerd", env
	}
	return program, append(env, "PATH="+dir+":"+os.Getenv("PATH"))
}

// endContainers ends the containers that outlived a crashed dockerd. A new one would do it, but then
// takes them for stopped by hand, and those with "restart: unless-stopped" would not come back.
func endContainers(proc string, wait time.Duration) {
	for sig, end := syscall.SIGTERM, time.Now().Add(wait); ; {
		left := contained(proc)
		if len(left) == 0 {
			return
		}
		for _, pid := range left {
			_ = syscall.Kill(pid, sig)
		}
		if time.Now().After(end) {
			if sig == syscall.SIGKILL {
				log.Print("containers of the crashed engine go on: ", left)
				return
			}
			sig, end = syscall.SIGKILL, time.Now().Add(2*time.Second)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// contained are the first processes of the containers: the children of containerd's shims.
func contained(proc string) []int {
	stats, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "stat"))
	shims, parents := map[int]bool{}, map[int]int{}
	for _, f := range stats {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // it ended meanwhile
		}
		// pid (name) state parent …; the name may hold spaces and brackets.
		s := string(b)
		from, to := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if from < 1 || to < from {
			continue
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(s[:from]))
		rest := strings.Fields(s[to+1:])
		if pid == 0 || len(rest) < 2 || rest[0] == "Z" {
			continue
		}
		parents[pid], _ = strconv.Atoi(rest[1])
		shims[pid] = strings.HasPrefix(s[from+1:to], "containerd-shim")
	}
	var out []int
	for pid, parent := range parents {
		if shims[parent] {
			out = append(out, pid)
		}
	}
	sort.Ints(out)
	return out
}

func answers() bool {
	c := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", dockerSocket)
		}}}
	r, err := c.Get("http://docker/_ping")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}
