package lab

import (
	"archive/tar"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

//go:embed relaybin/*
var relayFiles embed.FS

func (p *Proxy) StartDocker(parent context.Context, c *config.Config, name string, port int, f Fault) (Session, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done != nil {
		select {
		case <-p.done:
		default:
			return Session{}, errors.New("stop the active session first")
		}
	}
	if !f.Valid() || f.Source == name || port < 1 || port > 65535 {
		return Session{}, errors.New("invalid route or fault")
	}
	if svc := c.Service(name); svc == nil || svc.Name != name || !knownPort(svc, port) {
		return Session{}, errors.New("select a declared container port")
	}
	d := engine{run.DockerEnv()}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	list, e := d.members(ctx, c)
	if e != nil {
		return Session{}, e
	}
	src, e := unique(list, f.Source)
	if e != nil {
		return Session{}, e
	}
	dst, e := unique(list, name)
	if e != nil {
		return Session{}, e
	}
	addr := ""
	for network, ip := range dst.IP {
		if src.IP[network] != "" {
			if addr != "" {
				return Session{}, errors.New("more than one shared network")
			}
			addr = net.JoinHostPort(ip, strconv.Itoa(port))
		}
	}
	if addr == "" {
		return Session{}, errors.New("no common Docker network")
	}
	image, e := d.helper(ctx)
	if e != nil {
		return Session{}, e
	}
	arch, e := d.query(ctx, "image", "inspect", "--format", "{{.Architecture}}", image)
	if e != nil {
		return Session{}, e
	}
	binary, e := relayFiles.ReadFile("relaybin/linux-" + arch)
	if e != nil {
		return Session{}, errors.New("build the native relay for this engine before packaging")
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if e = tw.WriteHeader(&tar.Header{Name: "rihtim-relay", Mode: 0555, Size: int64(len(binary))}); e != nil {
		return Session{}, e
	}
	if _, e = tw.Write(binary); e != nil {
		return Session{}, e
	}
	if e = tw.Close(); e != nil {
		return Session{}, e
	}
	args, _ := json.Marshal(f)
	id, e := d.query(ctx, "create", "--rm", "--label", "rihtim.helper=chaos", "--network", "container:"+src.ID, "--cap-drop=ALL", "--security-opt", "no-new-privileges", "--user", "65534", "--memory", "64m", "--pids-limit", "64", image, "/rihtim-relay", addr, string(args))
	if e != nil {
		return Session{}, e
	}
	cleanup := func() {
		clean, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, _ = d.query(clean, "rm", "-f", id)
	}
	started := false
	defer func() {
		if !started {
			cleanup()
		}
	}()
	cmd := run.Command(ctx, "docker", "cp", "-", id+":/")
	cmd.Env = d.env
	cmd.Stdin = &buf
	if e = cmd.Run(); e != nil {
		return Session{}, e
	}
	if _, e = d.query(ctx, "start", id); e != nil {
		return Session{}, e
	}
	end := time.Now().Add(time.Duration(f.Seconds) * time.Second)
	local := ""
	for i := 0; i < 10; i++ {
		local, e = d.query(ctx, "logs", id)
		if e != nil {
			return Session{}, e
		}
		if strings.HasPrefix(local, "127.0.0.1:") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, _, e = net.SplitHostPort(local); e != nil || !strings.HasPrefix(local, "127.0.0.1:") {
		return Session{}, errors.New("relay did not start")
	}
	active, stop := context.WithDeadline(parent, end)
	done := make(chan struct{})
	p.cancel, p.done = stop, done
	p.session = Session{Address: local, Target: addr, Until: end.UTC().Format(time.RFC3339Nano), Root: c.HomeDir(), Service: name, Source: src.Name}
	started = true
	go func() {
		defer close(done)
		defer cleanup()
		defer stop()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-active.Done():
				return
			case <-ticker.C:
				out, e := d.query(active, "inspect", "--format", "{{.State.Running}} {{.State.StartedAt}}", src.ID, dst.ID)
				if e != nil || out != fmt.Sprintf("true %s\ntrue %s", src.Started, dst.Started) {
					return
				}
			}
		}
	}()
	return p.session, nil
}
func knownPort(s *config.Service, port int) bool {
	for _, n := range s.ContainerPorts() {
		if n == port {
			return true
		}
	}
	return false
}
