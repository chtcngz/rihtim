package run

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The test binary plays the programs too: a parent that starts a child and waits for it, and a child
// that writes to a file for as long as it lives.
func TestMain(m *testing.M) {
	file := os.Getenv("TREE_TEST_FILE")
	switch os.Getenv("TREE_TEST_ROLE") {
	case "parent":
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "TREE_TEST_ROLE=child")
		_ = child.Run()
		return
	case "child":
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				return
			}
			_, _ = f.WriteString(".")
			f.Close()
		}
		return
	}
	os.Exit(m.Run())
}

func TestEndTreeEndsTheChildToo(t *testing.T) {
	file := filepath.Join(t.TempDir(), "alive")
	size := func() int64 {
		st, err := os.Stat(file)
		if err != nil {
			return 0
		}
		return st.Size()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), "TREE_TEST_ROLE=parent", "TREE_TEST_FILE="+file)
	EndTree(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(15 * time.Second); size() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the child did not start")
		}
	}
	cancel()
	_ = cmd.Wait()
	time.Sleep(200 * time.Millisecond)
	was := size()
	time.Sleep(500 * time.Millisecond)
	if now := size(); now != was {
		t.Errorf("the child goes on after the cancel: %d, then %d", was, now)
	}
}

// What a cancelled task streams ends with it: docker compose and docker buildx are children of docker.
func TestStreamCancelledEndsTheChildToo(t *testing.T) {
	file := filepath.Join(t.TempDir(), "alive")
	t.Setenv("TREE_TEST_ROLE", "parent")
	t.Setenv("TREE_TEST_FILE", file)
	size := func() int64 {
		st, err := os.Stat(file)
		if err != nil {
			return 0
		}
		return st.Size()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Stream(ctx, "", io.Discard, os.Args[0]) }()
	for end := time.Now().Add(15 * time.Second); size() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the child did not start")
		}
	}
	cancel()
	if err := <-done; err == nil {
		t.Error("a cancelled command is no success")
	}
	time.Sleep(200 * time.Millisecond)
	was := size()
	time.Sleep(500 * time.Millisecond)
	if now := size(); now != was {
		t.Errorf("the child goes on after the cancel: %d, then %d", was, now)
	}
}
