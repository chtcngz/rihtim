package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The archive is what docker load takes and what the desktop app reads: the manifest first, its tag
// the config's digest, and the layer the config names.
func TestArchive(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("go", "run", "./tools/kafkaimage", dir)
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f, err := os.Open(filepath.Join(dir, "kafka-agent.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	files := map[string][]byte{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		files[h.Name] = b
	}
	if len(names) != 3 || names[0] != "manifest.json" {
		t.Fatalf("files %v", names)
	}
	var manifest []struct {
		Config           string
		RepoTags, Layers []string
	}
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil || len(manifest) != 1 {
		t.Fatalf("%v %s", err, files["manifest.json"])
	}
	config := files[manifest[0].Config]
	if want := fmt.Sprintf("rihtim.local/kafka-agent:%x", sha256.Sum256(config)); manifest[0].RepoTags[0] != want {
		t.Fatalf("tag %s, want %s", manifest[0].RepoTags[0], want)
	}
	if want := fmt.Sprintf("sha256:%x", sha256.Sum256(files[manifest[0].Layers[0]])); !strings.Contains(string(config), want) {
		t.Fatalf("config %s lacks %s", config, want)
	}
}

// A release whose desktop app was built without the agent has no Kafka screen, and one without datacc
// opens no PostgreSQL offline; nothing else would tell: every build of the app in the workflow makes
// both images first.
func TestReleasesCarryTheImages(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/build.yml")
	if err != nil {
		t.Fatal(err)
	}
	jobs := regexp.MustCompile(`(?m)^  [\w-]+:$`).Split(string(b), -1)
	built := 0
	for _, job := range jobs {
		app := regexp.MustCompile(`go build .*\./cmd/rihtim-desktop`).FindStringIndex(job)
		if app == nil {
			continue
		}
		built++
		for _, tool := range []string{"kafkaimage", "dataccimage"} {
			if image := strings.Index(job, "go run ./tools/"+tool+"\n"); image < 0 || image > app[0] {
				t.Errorf("a job builds the desktop app without %s:\n%.400s", tool, job)
			}
		}
	}
	if built != 2 {
		t.Fatalf("%d jobs build the desktop app, want 2 (Windows and Linux, macOS)", built)
	}
}
