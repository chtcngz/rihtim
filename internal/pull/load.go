package pull

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// LoadEngine loads image archives (docker load) and names images.
type LoadEngine interface {
	ImageLoad(ctx context.Context, r io.Reader) ([]string, error)
	ImageTag(ctx context.Context, src, ref string) error
}

// LoadFile loads an archive (docker save's .tar, or .tar.gz unpacked on the way) and names what it
// held as the image: the image itself, the same image from another registry
// (nexus.corp:8082/postgres:16 for postgres:16), or another tag of it (a newer version).
func LoadFile(ctx context.Context, eng LoadEngine, image, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".tgz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return "", err
		}
		defer gz.Close()
		r = gz
	}
	loaded, err := eng.ImageLoad(ctx, r)
	if err != nil {
		return "", err
	}
	ref := Match(image, loaded)
	if ref == "" {
		return "", fmt.Errorf("the archive holds %s, not %s", strings.Join(loaded, ", "), image)
	}
	if ref != image {
		if err := eng.ImageTag(ctx, ref, image); err != nil {
			return "", fmt.Errorf("tag %s as %s: %w", ref, image, err)
		}
	}
	return ref, nil
}

// Match is the one of the loaded refs that is the image: itself, the same name and tag through
// another registry, else another tag of it ("": none).
func Match(image string, loaded []string) string {
	name, _ := splitTag(image)
	path := Route(image, Settings{}, nil).Candidates[0].Ref // the image as its own registry names it
	for _, ref := range loaded {
		if ref == image {
			return ref
		}
	}
	for _, ref := range loaded {
		if strings.HasSuffix(ref, "/"+path) {
			return ref
		}
	}
	for _, ref := range loaded {
		if n, _ := splitTag(ref); n == name {
			return ref
		}
	}
	return ""
}

// splitTag is a reference's name and tag ("" where it names none).
func splitTag(ref string) (string, string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, ""
}
