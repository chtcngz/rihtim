package pull

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

// LoadEngine loads image archives (docker load) and names images.
type LoadEngine interface {
	ImageLoad(ctx context.Context, r io.Reader) ([]string, error)
	ImageTag(ctx context.Context, src, ref string) error
}

// LoadFile loads an archive (docker save's, unpacked on the way where it is compressed) and names what it
// held as the image: the image itself, the same image from another registry
// (nexus.corp:8082/postgres:16 for postgres:16), or another tag of it (a newer version).
func LoadFile(ctx context.Context, eng LoadEngine, image, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	r, err := docker.OpenArchive(f)
	if err != nil {
		return "", err
	}
	defer r.Close()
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
