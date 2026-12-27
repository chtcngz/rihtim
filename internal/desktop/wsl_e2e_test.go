package desktop

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// With a real engine in a WSL distribution: RIHTIM_TEST_WSL_DISTRO names it, DOCKER_HOST is its address.
func TestE2EEngineInWSL(t *testing.T) {
	distro := os.Getenv("RIHTIM_TEST_WSL_DISTRO")
	if runtime.GOOS != "windows" || distro == "" {
		t.Skip("no WSL distribution to test with")
	}
	cl := docker.NewClient(docker.DockerContext{ID: docker.ContextLocal, Type: docker.ContextLocal})
	defer cl.Close()
	open := func() (*Manager, Connected) {
		c := Connected{Host: cl.EffectiveHost(), FromEnv: true, Local: cl.IsLocal(), Ask: func(ctx context.Context) (string, error) {
			info, err := cl.InfoAPI(ctx)
			return info.ID, err
		}}
		if info, err := cl.InfoAPI(context.Background()); err == nil {
			c.ID, c.OS = info.ID, info.OS
		}
		return Open(os.Getenv("RIHTIM_TEST_DIR"), 0, 0, c), c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	m, c := open()
	s, err := m.Read(ctx, Distros(ctx))
	if err != nil || m.Kind != "wsl" || s.Distro != distro || !s.Running {
		t.Fatalf("%s, %+v, %v (connected to %+v)", m.Kind, s, err, c)
	}
	var out strings.Builder
	text := `{"log-opts": {"max-size": "10m"}, "log-driver": "json-file"}`
	if err := m.Apply(ctx, Change{Daemon: &text}, nil, &out); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if s, err = m.Read(ctx, nil); err != nil || strings.TrimSpace(s.Daemon) != text {
		t.Errorf("%q, %v", s.Daemon, err)
	}
	if err := m.Stop(ctx, &out); err != nil {
		t.Fatal(err)
	}
	// The distribution goes on; the engine is found in it again though it does not answer.
	m, c = open()
	if c.ID != "" || m.control.Running() {
		t.Errorf("still answers: %+v", c)
	}
	if err := m.Start(ctx, &out); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if !m.control.Running() {
		t.Error("does not run")
	}
	// systemd's limit of three starts a minute is not the person's.
	for range 3 {
		if err := m.Restart(ctx, false, &out); err != nil {
			t.Fatalf("%v\n%s", err, &out)
		}
	}
	time.Sleep(3 * time.Second)
	// One process stays in it, however often it was started.
	in, err := runWSL(ctx, "", "-d", distro, "-u", "root", "-e", "pgrep", "-c", "-f", "^sh -c up")
	if strings.TrimSpace(in) != "1" {
		t.Errorf("%q stay in it, %v", in, err)
	}
	// WSL ends a distribution nobody is in after 15 seconds: Docker is still there after that.
	time.Sleep(75 * time.Second)
	if !m.control.Running() {
		t.Error("WSL ended it a while after the start")
	}
	if err := m.Stop(ctx, &out); err != nil {
		t.Error(err)
	}
}
