package ownengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// File is something the engine is made of. Its sum is of the very file that was tried with this
// version of Rıhtım: another one is never used.
type File struct {
	Name string
	URL  string
	Size int64
	Sum  string // sha256
}

// What the engine is made of. A newer Docker comes with a newer Rıhtım, and to an engine that is set up
// already by an update (update.go). A newer Compose or Buildx: add the sum of the one here to earlier.
var DockerVersion = "29.10.2"

var (
	rootFile = File{"alpine-minirootfs-3.25.1-x86_64.tar.gz", "https://dl-cdn.alpinelinux.org/alpine/v3.25/releases/x86_64/alpine-minirootfs-3.25.1-x86_64.tar.gz",
		3722961, "b1382140c8e6c1b83d2aa7a1e2f1ea96d049110e9e75f79ea64af63ec0fa5a53"}
	engineFile = File{"docker-29.10.2.tgz", "https://download.docker.com/linux/static/stable/x86_64/docker-29.10.2.tgz",
		78853339, "6813af07af22b513006ef8c5a06ce9de8e19342274fdd300999ebd11ef5501d9"}
	cliFile = File{"docker-29.10.2.zip", "https://download.docker.com/win/static/stable/x86_64/docker-29.10.2.zip",
		54092216, "3438bfa948dbdc580c02d2f8679589a3ff18876192ee5ec999275b27a67b54bf"}
	composeFile = File{"docker-compose.exe", "https://github.com/docker/compose/releases/download/v5.8.1/docker-compose-windows-x86_64.exe",
		34348032, "7a0e8c884521adfb5dbf7c6250f89172cd7f5cb68ce284c401cc3fe1a116f988"}
	buildxFile = File{"docker-buildx.exe", "https://github.com/docker/buildx/releases/download/v0.39.1/buildx-v0.39.1.windows-amd64.exe",
		// Signed after its provenance was written: without the signature its sum is the one there.
		69929000, "4a665d2c71f6f87a42313cb8847b8e834e2dfb1626a1b57fcdbaacf41a6c8387"}
)

// whole tells whether path is f, put there by an earlier attempt or by hand.
func (f File) whole(path string) bool {
	if st, err := os.Stat(path); err != nil || st.Size() != f.Size {
		return false
	}
	sum, err := sumOf(path)
	return err == nil && sum == f.Sum
}

func sumOf(path string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	h := sha256.New()
	_, err = io.Copy(h, in)
	return hex.EncodeToString(h.Sum(nil)), err
}

type counter struct {
	hash.Hash
	add func(int64)
}

func (c counter) Write(p []byte) (int, error) { c.add(int64(len(p))); return c.Hash.Write(p) }

// How long a download may stand still.
var stalled = time.Minute

// fetch puts f into dir; add is told of its bytes as they come (all at once for one that is there).
func (f File) fetch(ctx context.Context, client *http.Client, dir string, add func(int64)) error {
	path := filepath.Join(dir, f.Name)
	if f.whole(path) {
		add(f.Size)
		return nil
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slow := time.AfterFunc(stalled, func() { cancel(fmt.Errorf("nothing came for %s", stalled)) })
	defer slow.Stop()
	why := func(err error) error {
		if c := context.Cause(ctx); c != nil && !errors.Is(c, context.Canceled) {
			err = c
		}
		return fmt.Errorf("%s was not downloaded: %w", f.URL, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	r, err := client.Do(req)
	if err != nil {
		return why(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return why(errors.New(r.Status))
	}
	return f.keep(r.Body, dir, func(n int64) { slow.Reset(stalled); add(n) }, why)
}

// keep writes what in gives to dir, if it is f.
func (f File) keep(in io.Reader, dir string, add func(int64), why ...func(error) error) error {
	path := filepath.Join(dir, f.Name)
	part := path + ".part"
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, counter{h, add}), io.LimitReader(in, f.Size+1))
	if err = errors.Join(err, out.Close()); err != nil {
		for _, w := range why {
			err = w(err)
		}
		return err
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != f.Sum {
		return fmt.Errorf("%s is not the file it should be: something on the way (a proxy, an antivirus) may have changed it", f.URL)
	}
	return os.Rename(part, path)
}

func webClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:               systemProxy,
		DialContext:         (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
		TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 30 * time.Second, ForceAttemptHTTP2: true,
	}}
}
