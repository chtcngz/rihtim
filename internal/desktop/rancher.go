package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/run"
)

// rancherApp is Rancher Desktop on Windows. Its engine lives and ends with the app: a dockerd stopped
// in its distribution would be started again, or leave the app broken.
type rancherApp struct {
	cli
	exe string
}

const rancherName = "Rancher Desktop.exe"

func (r *rancherApp) Running() bool { return processRuns(rancherName) }

func (r *rancherApp) Stop(ctx context.Context) error {
	return quit(ctx, stopTimeout, func(ctx context.Context) error {
		_, err := run.Output(ctx, "", rdctl(r.exe), "shutdown")
		return err
	}, r.Running)
}

func (r *rancherApp) Start() error {
	if r.exe == "" {
		return errors.New("Rancher Desktop.exe was not found")
	}
	return launch(r.exe)
}

func (r *rancherApp) StopWSL(ctx context.Context) error { return stopWSL(ctx) }

// RancherInstalled tells whether Rancher Desktop is on this Windows.
func RancherInstalled() bool { return rancherExe() != "" }

func rancherExe() string {
	onPath, _ := exec.LookPath("rdctl")
	return rancherIn(onPath, os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"))
}

// rancherIn looks in the folders programs are installed in, and where the rdctl on the PATH is from.
func rancherIn(rdctlPath string, programs ...string) string {
	var dirs []string
	for _, p := range programs {
		dirs = append(dirs, filepath.Join(p, "Rancher Desktop"))
	}
	if rdctlPath != "" { // <app>\resources\resources\win32\bin\rdctl.exe
		dirs = append(dirs, filepath.Join(filepath.Dir(rdctlPath), "..", "..", "..", ".."))
	}
	for _, d := range dirs {
		if p := filepath.Join(d, rancherName); exists(p) {
			return p
		}
	}
	return ""
}

// rdctl is Rancher Desktop's command: the app's own, else the one on the PATH.
func rdctl(exe string) string {
	if p := filepath.Join(filepath.Dir(exe), "resources", "resources", "win32", "bin", "rdctl.exe"); exists(p) {
		return p
	}
	return "rdctl"
}

// rancherLast tells whether Rancher Desktop was the engine that answered last on this computer's usual
// connection, and keeps it in the file mark: a stopped one cannot be asked.
func rancherLast(mark string, c Connected) bool {
	if c.OS == "" || c.FromEnv {
		return exists(mark)
	}
	is := docker.IsRancher(c.OS)
	if is && !exists(mark) {
		_ = os.WriteFile(mark, nil, 0o600)
	} else if !is && exists(mark) {
		_ = os.Remove(mark)
	}
	return is
}
