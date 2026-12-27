package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	if err := build(dir); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, "agent.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	// A program for 64-bit Linux on x64, whatever this computer is.
	if err != nil || !bytes.HasPrefix(b, []byte("\x7fELF\x02")) || b[18] != 0x3e {
		t.Fatalf("%v, % x", err, b[:min(20, len(b))])
	}
}
