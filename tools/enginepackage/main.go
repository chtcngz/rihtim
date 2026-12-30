// enginepackage makes the file Rıhtım's own Docker engine is set up from on a Windows without internet
// (internal/ownengine/package.go), which is released beside Rıhtım. Alpine's packages are asked of the
// very Alpine the engine has, and then added to it once more without a network, so it needs Docker:
//
//	go run ./tools/enginepackage dist
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/chtcngz/rihtim/internal/ownengine"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: enginepackage <folder>")
	}
	tmp, err := os.MkdirTemp("", "rihtim-package")
	if err != nil {
		log.Fatal(err)
	}
	path, err := build(context.Background(), os.Args[1], tmp, alpine)
	os.RemoveAll(tmp)
	if err != nil {
		log.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s (%d MB)\n", path, st.Size()>>20)
}

// build collects everything in tmp and writes the package to dir.
func build(ctx context.Context, dir, tmp string, alpine func(ctx context.Context, root, to string) error) (string, error) {
	files, packages := filepath.Join(tmp, "files"), filepath.Join(tmp, "repo", "x86_64")
	for _, d := range []string{dir, files, packages} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	if err := ownengine.Collect(ctx, http.DefaultClient, files, os.Stderr); err != nil {
		return "", err
	}
	if err := alpine(ctx, ownengine.AlpineRoot(files), packages); err != nil {
		return "", err
	}
	to := filepath.Join(dir, ownengine.PackageName())
	out, err := os.Create(to + ".part")
	if err != nil {
		return "", err
	}
	defer os.Remove(to + ".part")
	if err := errors.Join(ownengine.WritePackage(out, files, packages), out.Close()); err != nil {
		return "", err
	}
	return to, os.Rename(to+".part", to)
}

const image = "rihtim.local/engine-package"

// alpine puts the packages and Alpine's signed list of them in to.
func alpine(ctx context.Context, root, to string) error {
	docker := func(args ...string) error {
		c := exec.CommandContext(ctx, "docker", args...)
		c.Stdout, c.Stderr = os.Stderr, os.Stderr
		if err := c.Run(); err != nil {
			return fmt.Errorf("docker %s: %w", args[0], err)
		}
		return nil
	}
	if err := docker("import", root, image); err != nil {
		return err
	}
	defer func() { _ = docker("rmi", "-f", image) }()
	// http: what comes is held to Alpine's signature.
	const from = `set -e; m="http://dl-cdn.alpinelinux.org/alpine/v$(cut -d. -f1,2 /etc/alpine-release)/main"; echo "$m" >/etc/apk/repositories; `
	if err := docker("run", "--rm", "--network", "host", "-e", "HTTP_PROXY", "-e", "http_proxy="+os.Getenv("HTTP_PROXY"), "-v", to+":/to", image, "sh", "-c",
		from+`wget -qO /to/APKINDEX.tar.gz "$m/x86_64/APKINDEX.tar.gz"; apk fetch --recursive -o /to `+ownengine.AlpinePackages+"; chmod -R a+rwX /to"); err != nil {
		return err
	}
	// As the engine does it.
	return docker("run", "--rm", "--network", "none", "-v", filepath.Dir(to)+":/repo:ro", image, "sh", "-c",
		ownengine.AddOffline("/repo")+" && iptables --version && ip6tables --version && tar --version | grep GNU")
}
