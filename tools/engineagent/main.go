// engineagent builds the agent of Rıhtım's own Docker engine (cmd/engine-agent) for Linux and puts it
// where the desktop app carries it (internal/ownengine/agentprogram). Run it from the repository root
// before building the desktop app.
package main

import (
	"compress/gzip"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	dir := "internal/ownengine/agentprogram"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := build(dir); err != nil {
		log.Fatal(err)
	}
}

func build(dir string) error {
	tmp, err := os.MkdirTemp("", "rihtim-agent")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "agent")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w -buildid=", "-o", path, "github.com/chtcngz/rihtim/cmd/engine-agent")
	// The engine is for x64 computers, whatever this one is.
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out, err := os.Create(filepath.Join(dir, "agent.gz"))
	if err != nil {
		return err
	}
	z := gzip.NewWriter(out)
	_, err = io.Copy(z, in)
	return errors.Join(err, z.Close(), out.Close())
}
