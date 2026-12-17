package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// countDocker puts a docker in front of the real one on PATH that notes each run of docker compose
// config --profiles (one per read of the project); it gives the count so far.
func countDocker(t *testing.T) func() int {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the counting docker is a shell script")
	}
	real, err := exec.LookPath("docker")
	if err != nil || exec.Command(real, "compose", "version").Run() != nil {
		t.Skip("docker compose is not installed")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "runs")
	script := "#!/bin/sh\ncase \"$*\" in *'config --profiles'*) echo run >> '" + log + "';; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "run")
	}
}

func sampleCopy(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../examples/compose-sample")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Loads that come together while the model is not read yet (as after a save, from the app's every
// view at once) share one run of docker compose.
func TestConcurrentLoadsRunComposeOnce(t *testing.T) {
	runs := countDocker(t)
	root := sampleCopy(t)
	ForgetModel()
	defer ForgetModel()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := Load(root)
			if err == nil && len(c.Services) == 0 {
				err = os.ErrNotExist
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := runs(); n != 1 {
		t.Fatalf("docker compose read the project %d times for 8 loads together, want 1", n)
	}
}

// Saving a file docker compose does not read keeps the model; saving one it reads drops it.
func TestForgetModelOfOnlyWhatComposeReads(t *testing.T) {
	runs := countDocker(t)
	root := sampleCopy(t)
	ForgetModel()
	defer ForgetModel()
	if _, err := Load(root); err != nil {
		t.Fatal(err)
	}
	ForgetModelOf(filepath.Join(root, "imports", "not-read-by-compose.conf"))
	if _, err := Load(root); err != nil {
		t.Fatal(err)
	}
	if n := runs(); n != 1 {
		t.Fatalf("a file compose does not read made it read the project again (%d runs)", n)
	}
	ForgetModelOf(filepath.Join(root, "docker-compose.yml"))
	if _, err := Load(root); err != nil {
		t.Fatal(err)
	}
	if n := runs(); n != 2 {
		t.Fatalf("a compose file's change kept the model (%d runs, want 2)", n)
	}
}
