package importer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func manyFiles(t *testing.T, n int) string {
	t.Helper()
	src := t.TempDir()
	for i := 0; i < n; i++ {
		write(t, src, fmt.Sprintf("web/m%d/f%d.ts", i%20, i), "export const x = 1\n")
	}
	write(t, src, "node_modules/left/out.js", "x")
	return src
}

func TestApplyWithReportsAndCopiesEverything(t *testing.T) {
	src := manyFiles(t, 300)
	target := filepath.Join(t.TempDir(), "ws")
	p := &Plan{ProjectDir: src, Target: target, YAML: "project: x\n"}
	var steps []string
	var last Progress
	root, err := ApplyWith(context.Background(), p, func(pr Progress) {
		if len(steps) == 0 || steps[len(steps)-1] != pr.Step {
			steps = append(steps, pr.Step)
		}
		if pr.Step == "copy" {
			last = pr
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(steps) != "[list copy write]" {
		t.Errorf("steps: %v", steps)
	}
	if last.Done != 300 || last.Total != 300 || last.Bytes != last.TotalBytes {
		t.Errorf("last copy progress: %+v", last)
	}
	if _, err := os.Stat(filepath.Join(root, "web/m7/f7.ts")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules")); err == nil {
		t.Error("node_modules was copied")
	}
	if _, err := os.Stat(filepath.Join(root, "rihtim.yaml")); err != nil {
		t.Error(err)
	}
}

func TestApplyWithCancelledRemovesWhatItMade(t *testing.T) {
	src := manyFiles(t, 200)
	target := filepath.Join(t.TempDir(), "ws")
	p := &Plan{ProjectDir: src, Target: target, YAML: "project: x\n"}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWith(ctx, p, func(pr Progress) {
		if pr.Step == "list" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("the half-made workspace is left: %v", err)
	}
	// Tried again at once, it is made.
	if _, err := ApplyWith(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
}

func TestApplyWithFailureKeepsAFolderThatHadFiles(t *testing.T) {
	src := manyFiles(t, 5)
	target := t.TempDir()
	write(t, target, "mine.txt", "keep")
	p := &Plan{ProjectDir: src, Target: target, YAML: "project: x\n", Options: Options{Overwrite: true}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ApplyWith(ctx, p, nil); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(filepath.Join(target, "mine.txt")); err != nil {
		t.Error("a folder that had files was removed")
	}
}
