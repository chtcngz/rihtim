package dockertest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	Main()
	os.Exit(m.Run())
}

func TestCLI(t *testing.T) {
	calls := CLI(t, Answer{Args: "login", Out: "ok"}, Answer{Args: "ps", Err: "no", Code: 3})
	cmd := exec.Command("docker", "login", "--password-stdin")
	cmd.Stdin = strings.NewReader("pw")
	if out, err := cmd.Output(); err != nil || string(out) != "ok" {
		t.Errorf("%q %v", out, err)
	}
	if out, err := exec.Command("docker", "ps", "-a").CombinedOutput(); err == nil || string(out) != "no" {
		t.Errorf("%q %v", out, err)
	}
	if want := []Call{{"login --password-stdin", "pw"}, {"ps -a", ""}}; !reflect.DeepEqual(calls(), want) {
		t.Errorf("calls %v", calls())
	}
}

func TestAnswer(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "answers"), []byte(`[{"Args":"a","Out":"o","Err":"e","Code":2}]`), 0o600)
	var out, errOut bytes.Buffer
	if code := answer(dir, []string{"a", "b"}, nil, &out, &errOut); code != 2 || out.String() != "o" || errOut.String() != "e" {
		t.Errorf("%d %q %q", code, &out, &errOut)
	}
	if code := answer(dir, []string{"x"}, nil, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), `nothing to say to "x"`) {
		t.Errorf("%d %q", code, &errOut)
	}
	// An answer to a password.
	if answer(dir, []string{"a", "--password-stdin"}, strings.NewReader("pw"), &out, &errOut); true {
		if b, _ := os.ReadFile(filepath.Join(dir, "calls")); !strings.Contains(string(b), `"Input":"pw"`) {
			t.Errorf("calls %s", b)
		}
	}
}

func TestCopyFile(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(from, []byte("x"), 0o600)
	os.WriteFile(to, nil, 0o600) // a link cannot be made: it is there
	if err := copyFile(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != "x" {
		t.Errorf("%q", b)
	}
	if copyFile(filepath.Join(dir, "none"), filepath.Join(dir, "c")) == nil {
		t.Error("nothing to copy")
	}
	if copyFile(from, filepath.Join(dir, "no", "c")) == nil {
		t.Error("nowhere to copy to")
	}
}
