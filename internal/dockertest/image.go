package dockertest

import (
	"archive/tar"
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// Image makes a small image of the test's own on the real engine, named ref, and removes it when the
// test ends. Tests that remove and load images use one each: packages are tested at the same time,
// and an image they shared would vanish under one of them. Nothing is pulled.
func Image(t testing.TB, ref string) {
	t.Helper()
	var layer bytes.Buffer
	w := tar.NewWriter(&layer)
	body := strings.Repeat(ref+"\n", 1000)
	if err := w.WriteHeader(&tar.Header{Name: "name.txt", Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("docker", "import", "-", ref)
	cmd.Stdin = &layer
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker import: %v: %s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rmi", "-f", ref).Run() })
}
