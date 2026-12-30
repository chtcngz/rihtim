// relayimage builds a single-layer docker load archive without requiring a Docker daemon
// on the desktop release runners. Run it from the repository root before building
// the desktop app, which carries the archive inside (internal/explorer/relayimage).
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func put(w *tar.Writer, name string, b []byte, mode int64) {
	check(w.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(b))}))
	_, err := w.Write(b)
	check(err)
}
func main() {
	dir := "internal/explorer/relayimage"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	check(os.MkdirAll(dir, 0755))
	other := map[string]string{"amd64": "arm64"}[runtime.GOARCH]
	if other == "" {
		other = "amd64"
	}
	image(dir, "relay.tar.gz", runtime.GOARCH)
	image(dir, "relay-other.tar.gz", other) // a server may have the other processor
}

func image(dir, file, arch string) {
	tmp, err := os.MkdirTemp("", "rihtim-relay")
	check(err)
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "relay")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", path, "./cmd/relay")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	check(cmd.Run())
	bin, err := os.ReadFile(path)
	check(err)
	var layer bytes.Buffer
	l := tar.NewWriter(&layer)
	put(l, "relay", bin, 0755)
	check(l.Close())
	config := []byte(fmt.Sprintf(`{"architecture":"%s","os":"linux","config":{"User":"65532:65532","Entrypoint":["/relay"]},"rootfs":{"type":"layers","diff_ids":["sha256:%x"]}}`, arch, sha256.Sum256(layer.Bytes())))
	name := fmt.Sprintf("%x.json", sha256.Sum256(config))
	manifest, err := json.Marshal([]map[string]any{{"Config": name, "RepoTags": []string{fmt.Sprintf("rihtim.local/relay:%x", sha256.Sum256(config))}, "Layers": []string{"layer.tar"}}})
	check(err)
	out, err := os.Create(filepath.Join(dir, file))
	check(err)
	gz := gzip.NewWriter(out)
	w := tar.NewWriter(gz)
	put(w, "manifest.json", manifest, 0644)
	put(w, name, config, 0644)
	put(w, "layer.tar", layer.Bytes(), 0644)
	check(w.Close())
	check(gz.Close())
	check(out.Close())
}
