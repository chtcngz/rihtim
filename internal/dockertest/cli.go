// Package dockertest stands in for the docker command in tests: what is asked of it is answered from
// a list and kept, and nothing reaches a real engine.
package dockertest

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const dirEnv = "RIHTIM_FAKE_DOCKER"

// Answer is what docker says to a command that begins with Args ("buildx ls"). The first that fits
// is taken; a command none fits fails.
type Answer struct {
	Args     string
	Out, Err string
	Code     int
}

// Call is a command docker was given.
type Call struct {
	Args  string
	Input string // for --password-stdin
}

// Main is called first in a package's TestMain: the test's own program, copied, is the fake docker.
func Main() {
	dir := os.Getenv(dirEnv)
	if dir == "" || strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "docker" {
		return
	}
	os.Exit(answer(dir, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func answer(dir string, args []string, in io.Reader, out, errOut io.Writer) int {
	c := Call{Args: strings.Join(args, " ")}
	if strings.Contains(c.Args, "--password-stdin") {
		b, _ := io.ReadAll(in)
		c.Input = string(b)
	}
	line, _ := json.Marshal(c)
	if f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, string(line))
		f.Close()
	}
	var answers []Answer
	data, _ := os.ReadFile(filepath.Join(dir, "answers"))
	_ = json.Unmarshal(data, &answers)
	for _, a := range answers {
		if strings.HasPrefix(c.Args, a.Args) {
			io.WriteString(out, a.Out)
			io.WriteString(errOut, a.Err)
			return a.Code
		}
	}
	fmt.Fprintf(errOut, "fake docker: nothing to say to %q\n", c.Args)
	return 1
}

// CLI puts a docker that gives the answers first on the PATH until the test ends. The function it
// returns tells what docker was given so far.
func CLI(t testing.TB, answers ...Answer) func() []Call {
	t.Helper()
	dir := t.TempDir()
	data, _ := json.Marshal(answers)
	if err := os.WriteFile(filepath.Join(dir, "answers"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "docker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := copyFile(self, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv(dirEnv, dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []Call {
		var calls []Call
		data, _ := os.ReadFile(filepath.Join(dir, "calls"))
		for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var c Call
			if json.Unmarshal([]byte(l), &c) == nil {
				calls = append(calls, c)
			}
		}
		return calls
	}
}

func copyFile(from, to string) error {
	if os.Link(from, to) == nil { // the same file, where the folder is on the same drive
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
