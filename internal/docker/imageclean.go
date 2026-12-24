package docker

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// ImageCleanup is what became of the images picked for removal.
type ImageCleanup struct {
	Removed int   `json:"removed"`
	Freed   int64 `json:"freed"` // measured: layers the images shared count too
	// InCache is what the images left to the build cache: an image built here shares its layers with
	// it, and they stay on the disk until it is cleared.
	InCache int64       `json:"inCache"`
	Kept    []KeptImage `json:"kept"`
}

// KeptImage is a picked image that is still there.
type KeptImage struct {
	Name   string `json:"name"`
	InUse  bool   `json:"inUse"` // a container was made of it after the list was read
	Reason string `json:"reason,omitempty"`
}

// RemoveUnusedImages removes the images with these IDs, with all their names, unless a container uses
// them. Nothing is forced: the engine too refuses the last name of an image in use.
func RemoveUnusedImages(ctx context.Context, ids []string) (ImageCleanup, error) {
	res := ImageCleanup{Kept: []KeptImage{}}
	now, err := GetObjects(ctx)
	if err != nil {
		return res, err
	}
	before, measured := diskOf(ctx)
	// The CLI has a row for each name.
	rows := map[string][]Image{}
	for _, im := range now.Images {
		rows[im.ID] = append(rows[im.ID], im)
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		found := rows[id]
		if len(found) == 0 {
			continue // gone already, or picked twice
		}
		delete(rows, id)
		refs := imageRefs(found)
		name := refs[0]
		if found[0].Containers > 0 {
			res.Kept = append(res.Kept, KeptImage{Name: name, InUse: true})
			continue
		}
		if err := removeRefs(ctx, refs); err != nil {
			res.Kept = append(res.Kept, KeptImage{Name: name, Reason: err.Error()})
			continue
		}
		res.Removed++
	}
	if after, ok := diskOf(ctx); ok && measured {
		res.InCache = max(0, after.cache-before.cache)
		res.Freed = max(0, before.images-after.images-res.InCache)
	}
	return res, nil
}

// imageRefs are the names to remove for an image to go: its tags, then its digests (removing the last
// tag of a repository takes its digests along, but not those of another), or its ID when it has none.
func imageRefs(rows []Image) []string {
	var refs []string
	for _, im := range rows {
		switch {
		case len(im.Tags) > 0:
			refs = append(refs, im.Tags...)
		case !im.Dangling && im.Tag != "<none>":
			refs = append(refs, im.Repository+":"+im.Tag)
		}
	}
	refs = append(refs, rows[0].Digests...)
	if len(refs) == 0 {
		refs = []string{rows[0].ID}
	}
	return refs
}

func removeRefs(ctx context.Context, refs []string) error {
	for _, ref := range refs {
		if err := RemoveImage(ctx, ref, false); err != nil && !noSuchImage(err) {
			return err
		}
	}
	return nil
}

func noSuchImage(err error) bool {
	var refused *APIError
	if errors.As(err, &refused) {
		return refused.Status == http.StatusNotFound
	}
	return strings.Contains(err.Error(), "No such image")
}

// imageDisk is the disk space of all images, a shared layer counted once, and of the build cache that
// no image shares.
type imageDisk struct{ images, cache int64 }

func diskOf(ctx context.Context) (d imageDisk, ok bool) {
	usage, err := DiskUsage(ctx)
	if err != nil {
		return d, false
	}
	for _, u := range usage {
		switch u.Type {
		case "Images":
			d.images, ok = u.Size, true
		case "Build Cache":
			d.cache = u.Reclaimable
		}
	}
	return d, ok
}
