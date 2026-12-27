package report

import (
	"os"
	"path/filepath"
	goruntime "runtime"

	"github.com/chtcngz/rihtim/internal/anon"
	"github.com/chtcngz/rihtim/internal/applog"
)

// Start opens a program's log under one of the names above, and has a crash of it written down. It
// gives the stand-ins the log is written with, and why the last run crashed ("": it did not). A log
// that cannot be written keeps nobody from working.
func Start(name, version string) (a *anon.Anon, crash string) {
	return startIn(applog.Dir(), anon.DefaultFile(), name, version)
}

func startIn(dir, key, name, version string) (*anon.Anon, string) {
	a := anon.New(key)
	if applog.Open(dir, name, a) != nil {
		return a, ""
	}
	log := applog.For("app")
	log.Info("started", "version", version, "os", goruntime.GOOS+"/"+goruntime.GOARCH)
	crash := applog.CatchCrashes(dir, name, a)
	if crash != "" {
		log.Error("the last run crashed", "why", applog.Reason(crash))
	}
	return a, crash
}

func homeDownloads() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	if dir := filepath.Join(home, "Downloads"); isDir(dir) {
		return dir
	}
	return home
}

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
