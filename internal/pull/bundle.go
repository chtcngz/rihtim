package pull

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// An offline bundle: every image a workspace runs, in one archive (docker save's tar, gzip'd), to
// carry to a computer that cannot pull them.

// SaveEngine writes images as docker save does.
type SaveEngine interface {
	ImageSave(ctx context.Context, refs []string, w io.Writer) error
	ImageExists(ctx context.Context, ref string) bool
}

// SaveBundle writes the images the engine has to path (.tar.gz: gzip'd), and says which it left
// out because the engine does not have them. written is told the bytes written as they go.
func SaveBundle(ctx context.Context, eng SaveEngine, images []string, path string, written func(int64)) (saved, missing []string, err error) {
	for _, image := range images {
		if eng.ImageExists(ctx, image) {
			saved = append(saved, image)
		} else {
			missing = append(missing, image)
		}
	}
	if len(saved) == 0 {
		return nil, missing, fmt.Errorf("the engine has none of the images: %s", strings.Join(missing, ", "))
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, missing, err
	}
	var w io.Writer = &counter{w: f, tell: written}
	var gz *gzip.Writer
	if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".tgz") {
		gz = gzip.NewWriter(w)
		w = gz
	}
	err = eng.ImageSave(ctx, saved, w)
	if gz != nil {
		if cerr := gz.Close(); err == nil {
			err = cerr
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return nil, missing, err
	}
	return saved, missing, os.Rename(tmp, path)
}

type counter struct {
	w    io.Writer
	n    int64
	tell func(int64)
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if c.tell != nil {
		c.tell(c.n)
	}
	return n, err
}

// Loaded is what loading a bundle gave: each image asked for and the ref that is it now (the
// archive's own name where it was another), and the ones it did not hold.
type Loaded struct {
	Found   map[string]string `json:"found"`
	Missing []string          `json:"missing,omitempty"`
	Other   []string          `json:"other,omitempty"` // images in the archive no one asked for
}

// LoadBundle loads the archive once and names what it held as the images asked for (Match): the
// image itself, the same through another registry, or another tag of it.
func LoadBundle(ctx context.Context, eng LoadEngine, images []string, path string) (Loaded, error) {
	f, err := os.Open(path)
	if err != nil {
		return Loaded{}, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".tgz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return Loaded{}, err
		}
		defer gz.Close()
		r = gz
	}
	loaded, err := eng.ImageLoad(ctx, r)
	if err != nil {
		return Loaded{}, err
	}
	out := Loaded{Found: map[string]string{}}
	used := map[string]bool{}
	for _, image := range images {
		ref := Match(image, loaded)
		if ref == "" {
			out.Missing = append(out.Missing, image)
			continue
		}
		used[ref] = true
		if ref != image {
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
