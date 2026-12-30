package stack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/config"
)

const localRunYAML = `# The workspace.
project: demo
services:
  api:
    image: alpine
    port: 8080
    route: /api
    local_port: 8081
    host_env:
      # where the database is
      DB_URL: jdbc:postgresql://localhost:5432/app
      OLD: "1"
  web:
    image: alpine
    port: 9000
    route: /web
`

func localRunStack(t *testing.T) (*Stack, func() string) {
	t.Helper()
	root := t.TempDir()
	file := filepath.Join(root, "rihtim.yaml")
	if err := os.WriteFile(file, []byte(localRunYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, func() string { data, _ := os.ReadFile(file); return string(data) }
}

func localRunOf(t *testing.T, s *Stack, name string) (LocalRun, *config.Service) {
	t.Helper()
	r, err := s.LocalRun(name)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	return r, c.Service(name)
}

// The Switch tab's settings are Rıhtım's own: they hold, and rihtim.yaml stays as it is.
func TestSaveLocalRunLeavesTheFile(t *testing.T) {
	s, file := localRunStack(t)
	before := s.ConfigStamp()
	if err := s.SaveLocalRun("api", LocalRunInput{Switch: true, LocalPort: 18081, Stamp: before,
		Env: []LocalEnvPair{{"DB_URL", "jdbc:postgresql://localhost:15432/app"}, {"DEBUG", "true"}}}); err != nil {
		t.Fatal(err)
	}
	if file() != localRunYAML {
		t.Fatalf("rihtim.yaml was written:\n%s", file())
	}
	if s.ConfigStamp() == before {
		t.Error("the watcher does not see the change")
	}
	r, svc := localRunOf(t, s, "api")
	if !svc.Switch || svc.LocalPort != 18081 || len(svc.HostEnv) != 2 {
		t.Errorf("the stack does not have it: %+v", svc)
	}
	if v, _ := svc.HostEnv.Get("DEBUG"); v != "true" {
		t.Errorf("DEBUG: %q", v)
	}
	if !r.Switch || r.LocalPort != 18081 || r.DefaultPort != 0 || len(r.Env) != 2 {
		t.Errorf("the tab shows %+v", r)
	}
	if r.File == nil || r.File.Switch || r.File.LocalPort != 8081 || len(r.File.Env) != 2 {
		t.Errorf("what rihtim.yaml says: %+v", r.File)
	}
	if err := s.SaveLocalRun("api", LocalRunInput{Stamp: before}); err != ErrStale {
		t.Errorf("saved over newer settings: %v", err)
	}

	// All off, over what rihtim.yaml gives.
	if err := s.SaveLocalRun("api", LocalRunInput{}); err != nil {
		t.Fatal(err)
	}
	if _, svc = localRunOf(t, s, "api"); svc.Switch || svc.LocalPort != 0 || len(svc.HostEnv) != 0 {
		t.Errorf("not off: %+v", svc)
	}
	// Back to rihtim.yaml: nothing is kept.
	if err := s.SaveLocalRun("api", LocalRunInput{LocalPort: r.File.LocalPort, Env: r.File.Env}); err != nil {
		t.Fatal(err)
	}
	if r, _ = localRunOf(t, s, "api"); r.File != nil || r.LocalPort != 8081 {
		t.Errorf("%+v", r)
	}
	if st, _ := s.Store.Load(); len(st.Local) != 0 {
		t.Errorf("kept: %+v", st.Local)
	}
}

// What the tab did not change is still rihtim.yaml's word; an edit there that no longer goes with the
// tab's settings leaves those aside and says so, and the workspace opens.
func TestLocalRunFollowsTheFile(t *testing.T) {
	s, _ := localRunStack(t)
	if err := s.SaveLocalRun("web", LocalRunInput{Switch: true, LocalPort: 9000}); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(s.Root, "rihtim.yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Replace(localRunYAML, "route: /web", "route: /site\n    host_env: {A: b}", 1))
	if _, svc := localRunOf(t, s, "web"); !svc.Switch || svc.LocalPort != 9000 || svc.Route != "/site" || len(svc.HostEnv) != 1 {
		t.Errorf("%+v", svc)
	}
	write(strings.Replace(localRunYAML, "local_port: 8081", "local_port: 9000", 1))
	c, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "9000") || c.Service("web").Switch {
		t.Errorf("warnings %q, web %+v", c.Warnings, c.Service("web"))
	}
	// Such a setting is refused when it is made.
	if err := s.SaveLocalRun("web", LocalRunInput{Switch: true, LocalPort: 9000}); err == nil {
		t.Error("a port another service has is saved")
	}
	// The service is gone from the workspace.
	write("project: demo\nservices:\n  api:\n    image: alpine\n")
	if c, _, err := s.Load(); err != nil || len(c.Services) != 1 {
		t.Errorf("%v", err)
	}
}
