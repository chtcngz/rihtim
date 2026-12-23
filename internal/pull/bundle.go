package pull

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
)

// An offline bundle: every image a workspace runs, in one archive (docker save's tar, compressed), to
// carry to a computer that cannot pull them.

// BundleEngine saves images to an archive and loads them from one (docker.Client).
type BundleEngine interface {
	ImageExists(ctx context.Context, ref string) bool
	ImageTag(ctx context.Context, src, ref string) error
	SaveImages(ctx context.Context, refs []string, to string, as docker.Compression, progress func(int64)) error
	LoadImages(ctx context.Context, from string, progress func(int64)) ([]string, error)
}

// SaveBundle writes the images the engine has to path, compressed as told, and says which it left
// out because the engine does not have them. A save that fails leaves the file that was there.
func SaveBundle(ctx context.Context, eng BundleEngine, images []string, path string, as docker.Compression, progress func(int64)) (saved, missing []string, err error) {
	for _, image := range images {
		if eng.ImageExists(ctx, image) {
			saved = append(saved, image)
		} else {
			missing = append(missing, image)
		}
	}
	// Stopped, or out of time: the engine was not asked about the rest.
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(saved) == 0 {
		return nil, missing, fmt.Errorf("the engine has none of the images: %s", strings.Join(missing, ", "))
	}
	if err := eng.SaveImages(ctx, saved, path, as, progress); err != nil {
		return nil, missing, err
	}
	return saved, missing, nil
}

// Loaded is what loading a bundle gave: each image asked for and the ref that is it now (the
// archive's own name where it was another), and the ones it did not hold.
type Loaded struct {
	Found   map[string]string `json:"found"`
	Missing []string          `json:"missing,omitempty"`
	Other   []string          `json:"other,omitempty"` // images in the archive no one asked for
}

// LoadBundle loads the archive once and names what it held as the images asked for: the image
// itself, or the same one through another registry (inBundle).
func LoadBundle(ctx context.Context, eng BundleEngine, images []string, path string, progress func(int64)) (Loaded, error) {
	loaded, err := eng.LoadImages(ctx, path, progress)
	if err != nil {
		return Loaded{}, err
	}
	out := Loaded{Found: map[string]string{}}
	used := map[string]bool{}
	for _, image := range images {
		ref := inBundle(image, loaded)
		if ref == "" {
			out.Missing = append(out.Missing, image)
			continue
		}
		used[ref] = true
		if fullName(ref) != fullName(image) {
			if err := eng.ImageTag(ctx, ref, image); err != nil {
				return out, fmt.Errorf("tag %s as %s: %w", ref, image, err)
			}
		}
		out.Found[image] = ref
	}
	for _, ref := range loaded {
		if !used[ref] {
			out.Other = append(out.Other, ref)
		}
	}
	sort.Strings(out.Other)
	return out, nil
}

// inBundle is the one of the loaded refs that is the image: itself, else the same name and tag
// through another registry ("": none). Match, which one image picked by hand goes through, also takes
// another tag: not here, where postgres:15 would silently run as the postgres:16 the archive lacked.
func inBundle(image string, loaded []string) string {
	want := fullName(image)
	for _, ref := range loaded {
		if fullName(ref) == want {
			return ref
		}
	}
	for _, ref := range loaded {
		// nexus:8082/redis:7 is redis:7; bitnami/redis:7, on Docker Hub as redis:7 is, is another image.
		if !docker.IsDockerHub(docker.RefRegistry(ref)) && strings.HasSuffix(fullName(ref), "/"+want) {
			return ref
		}
	}
	return ""
}

// fullName is a reference as the engine lists it: without Docker Hub's own prefixes, with its tag.
func fullName(ref string) string {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "docker.io/")
	ref = strings.TrimPrefix(ref, "library/")
	if _, tag := splitTag(ref); tag == "" && !strings.Contains(ref, "@") {
		ref += ":latest"
	}
	return ref
}
