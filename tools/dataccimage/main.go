// dataccimage downloads the newest published image of datacc (getccapps/datacc:latest), for the
// architecture it runs on, without a Docker daemon (the release runners of Windows and macOS have
// none). Run it from the repository root before building the desktop app, which carries the archive
// inside (internal/explorer/dataccimage).
//
// The archive is the one docker save makes of a pulled image: the registry's own blobs, each checked
// against its digest, so an engine that keeps digests knows the loaded image as the registry's.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	repo      = "getccapps/datacc"
	indexType = "application/vnd.oci.image.index.v1+json"
	imageType = "application/vnd.oci.image.manifest.v1+json"
	accepted  = indexType + ", " + imageType + ", application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json"
	maxBlob   = 64 << 20
)

// registries are asked in order: Docker Hub refuses at times (its limit on anonymous pulls), and
// Google's mirror of it has the image too.
var registries = []string{"https://registry-1.docker.io", "https://mirror.gcr.io"}

type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Platform    *platform         `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type platform struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
}

// image is what was downloaded: its blobs by digest, in the order they go in the archive.
type image struct {
	index   descriptor
	config  string
	layers  []string
	order   []string
	blobs   map[string][]byte
	version string
}

func main() {
	dir := "internal/explorer/dataccimage"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	var errs []error
	for try := range 3 {
		time.Sleep(time.Duration(try) * 5 * time.Second)
		for _, base := range registries {
			img, err := fetch(base, runtime.GOARCH)
			if err == nil {
				err = write(dir, img)
			}
			if err == nil {
				log.Printf("datacc %s (linux/%s) from %s", img.version, runtime.GOARCH, base)
				return
			}
			errs = append(errs, fmt.Errorf("%s: %w", base, err))
		}
	}
	log.Fatal(errors.Join(errs...))
}

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func fetch(base, arch string) (*image, error) {
	c := &client{base: base, http: &http.Client{Timeout: 5 * time.Minute}}
	img := &image{blobs: map[string][]byte{}}
	body, mediaType, err := c.get("/v2/" + repo + "/manifests/latest")
	if err != nil {
		return nil, err
	}
	img.index = descriptor{MediaType: mediaType, Digest: digestOf(body), Size: int64(len(body)), Annotations: map[string]string{
		"io.containerd.image.name": "docker.io/" + repo + ":latest", "org.opencontainers.image.ref.name": "latest",
	}}
	img.add(img.index.Digest, body)
	var index struct{ Manifests []descriptor }
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, err
	}
	var manifest struct {
		Config descriptor
		Layers []descriptor
	}
	for _, m := range index.Manifests {
		if m.Platform != nil && m.Platform.OS == "linux" && m.Platform.Architecture == arch {
			if body, err = c.verified("/manifests/", m.Digest); err != nil {
				return nil, err
			}
			img.add(m.Digest, body)
			if err := json.Unmarshal(body, &manifest); err != nil {
				return nil, err
			}
			break
		}
	}
	if manifest.Config.Digest == "" || len(manifest.Layers) == 0 {
		return nil, fmt.Errorf("no image for linux/%s", arch)
	}
	if body, err = c.verified("/blobs/", manifest.Config.Digest); err != nil {
		return nil, err
	}
	var config struct {
		Config struct{ Labels map[string]string }
	}
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, err
	}
	img.config, img.version = manifest.Config.Digest, config.Config.Labels["org.opencontainers.image.version"]
	if !versionPattern.MatchString(img.version) {
		return nil, fmt.Errorf("the image names no version (%q)", img.version)
	}
	img.add(img.config, body)
	found := false
	for _, l := range manifest.Layers {
		if body, err = c.verified("/blobs/", l.Digest); err != nil {
			return nil, err
		}
		img.add(l.Digest, body)
		img.layers = append(img.layers, l.Digest)
		here, err := checkBinary(body, arch)
		if err != nil {
			return nil, err
		}
		found = found || here
	}
	if !found {
		return nil, errors.New("the image has no /datacc in it")
	}
	return img, nil
}

func (img *image) add(digest string, body []byte) {
	if _, ok := img.blobs[digest]; !ok {
		img.order = append(img.order, digest)
	}
	img.blobs[digest] = body
}

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

// checkBinary tells whether the layer has the program, which must be one of this architecture: the
// arm64 image of datacc 0.13.1 and earlier held amd64's.
func checkBinary(layer []byte, arch string) (bool, error) {
	gz, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return false, err
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if strings.TrimPrefix(h.Name, "/") != "datacc" {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxBlob))
		if err != nil {
			return false, err
		}
		f, err := elf.NewFile(bytes.NewReader(b))
		if err != nil {
			return false, fmt.Errorf("/datacc: %w", err)
		}
		if f.Machine != machines[arch] {
			return false, fmt.Errorf("the linux/%s image holds a program for %s", arch, f.Machine)
		}
		return true, nil
	}
}

func digestOf(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

func write(dir string, img *image) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	blob := func(digest string) string { return "blobs/sha256/" + strings.TrimPrefix(digest, "sha256:") }
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	put := func(name string, b []byte) error {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b))}); err != nil {
			return err
		}
		_, err := w.Write(b)
		return err
	}
	var layers []string
	for _, l := range img.layers {
		layers = append(layers, blob(l))
	}
	index, err := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": indexType, "manifests": []descriptor{img.index}})
	if err != nil {
		return err
	}
	// manifest.json: for the engines that keep images the older way (and Docker before 25).
	manifest, err := json.Marshal([]map[string]any{{"Config": blob(img.config), "RepoTags": []string{repo + ":latest"}, "Layers": layers}})
	if err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		body []byte
	}{{"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)}, {"index.json", index}, {"manifest.json", manifest}} {
		if err := put(f.name, f.body); err != nil {
			return err
		}
	}
	for _, d := range img.order {
		if err := put(blob(d), img.blobs[d]); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	meta, err := json.Marshal(map[string]string{"version": img.version, "digest": img.index.Digest})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "datacc.tar"), buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "datacc.json"), append(meta, '\n'), 0o644)
}

// client reads a registry, with the anonymous token it asks for.
type client struct {
	base, token string
	http        *http.Client
}

func (c *client) verified(kind, digest string) ([]byte, error) {
	b, _, err := c.get("/v2/" + repo + kind + digest)
	if err != nil {
		return nil, err
	}
	if got := digestOf(b); got != digest {
		return nil, fmt.Errorf("%s came as %s", digest, got)
	}
	return b, nil
}

func (c *client) get(path string) ([]byte, string, error) {
	resp, err := c.ask(path)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode == http.StatusUnauthorized && c.token == "" {
		resp.Body.Close()
		if err := c.authorize(resp.Header.Get("WWW-Authenticate")); err != nil {
			return nil, "", err
		}
		if resp, err = c.ask(path); err != nil {
			return nil, "", err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s: %s", path, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBlob))
	return b, resp.Header.Get("Content-Type"), err
}

func (c *client) ask(path string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accepted)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return c.http.Do(req)
}

var challengePart = regexp.MustCompile(`(\w+)="([^"]*)"`)

func (c *client) authorize(challenge string) error {
	parts := map[string]string{}
	for _, m := range challengePart.FindAllStringSubmatch(challenge, -1) {
		parts[m[1]] = m[2]
	}
	if parts["realm"] == "" {
		return errors.New("the registry asks for a login")
	}
	resp, err := c.http.Get(parts["realm"] + "?" + url.Values{"service": {parts["service"]}, "scope": {"repository:" + repo + ":pull"}}.Encode())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct{ Token string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return err
	}
	if out.Token == "" {
		return fmt.Errorf("no token: %s", resp.Status)
	}
	c.token = out.Token
	return nil
}
