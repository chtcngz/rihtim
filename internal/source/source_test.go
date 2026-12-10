package source

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A checkout whose origin has main with run.sh (LF) and a module directory.
func newCheckout(t *testing.T) (checkout string, push func(file, content string) string) {
	base := t.TempDir()
	origin := filepath.Join(base, "origin.git")
	work := filepath.Join(base, "work")
	checkout = filepath.Join(base, "checkout")
	git(t, base, "init", "--quiet", "--bare", "-b", "main", origin)
	git(t, base, "clone", "--quiet", origin, work)
	git(t, work, "checkout", "--quiet", "-b", "main")
	push = func(file, content string) string {
		path := filepath.Join(work, filepath.FromSlash(file))
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(content), 0o755)
		git(t, work, "add", ".")
		git(t, work, "commit", "--quiet", "-m", file)
		git(t, work, "push", "--quiet", "origin", "HEAD:main")
		return git(t, work, "rev-parse", "HEAD")
	}
	push("run.sh", "#!/bin/sh\necho one\n")
	push("module/pom.xml", "<project/>\n")
	git(t, base, "clone", "--quiet", origin, checkout)
	return checkout, push
}

func TestPrepareFetchesTheLatestCommitAndExportsItWithLF(t *testing.T) {
	checkout, push := newCheckout(t)
	// What a Windows checkout does to line endings.
	git(t, checkout, "config", "core.autocrlf", "true")
	root := t.TempDir()
	commit := push("run.sh", "#!/bin/sh\necho two\n")

	var log bytes.Buffer
	info, err := Prepare(context.Background(), Request{Root: root, Service: "svc", RepoDir: checkout, Ref: "main", Context: "module"}, &log)
	if err != nil {
		t.Fatal(err)
	}
	if info.Commit != commit || info.Revision != commit[:12] || info.Ref != "main" {
		t.Errorf("info %+v, want commit %s", info, commit)
	}
	if want := filepath.Join(root, ".rihtim", "src", "svc", "module"); info.Context != want {
		t.Errorf("context %s, want %s", info.Context, want)
	}
	data, err := os.ReadFile(filepath.Join(root, ".rihtim", "src", "svc", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "#!/bin/sh\necho two\n" {
		t.Errorf("exported %q: the latest commit, with LF", data)
	}
	if head := git(t, checkout, "rev-parse", "HEAD"); head == commit {
		t.Error("the checkout's own branch must not move")
	}
	if got, ok := ReadInfo(root, "svc"); !ok || got != info {
		t.Errorf("ReadInfo = %+v, %v", got, ok)
	}

	// Offline: the checkout's own ref is built, with a warning.
	git(t, checkout, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	log.Reset()
	if _, err := Prepare(context.Background(), Request{Root: root, Service: "svc", RepoDir: checkout, Ref: "main"}, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "WARNING") {
		t.Errorf("want a warning, got %s", log.String())
	}
	if _, err := Prepare(context.Background(), Request{Root: root, Service: "svc", RepoDir: checkout, Ref: "no-such-branch"}, &log); err == nil {
		t.Error("an unknown ref must fail")
	}
}

func TestPrepareWorkingTree(t *testing.T) {
	checkout, _ := newCheckout(t)
	os.WriteFile(filepath.Join(checkout, "run.sh"), []byte("changed\n"), 0o644)
	info, err := Prepare(context.Background(), Request{Root: t.TempDir(), Service: "svc", RepoDir: checkout, Ref: WorkingTree}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Context != checkout || !strings.HasSuffix(info.Revision, "+changes") || info.Ref != "working tree (main)" {
		t.Errorf("info %+v", info)
	}
}

func TestPrepareWithoutCheckout(t *testing.T) {
	_, err := Prepare(context.Background(), Request{Root: t.TempDir(), Service: "svc", RepoDir: t.TempDir(), Ref: "main"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "no git checkout") {
		t.Errorf("err = %v", err)
	}
}

func TestBranches(t *testing.T) {
	checkout, _ := newCheckout(t)
	branches, err := Branches(context.Background(), checkout)
	if err != nil || len(branches) != 1 || branches[0] != "main" {
		t.Errorf("Branches = %v, %v", branches, err)
	}
}
