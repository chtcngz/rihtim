package snapshot

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

// Tree is what a volume or its archive holds. ID is the same for two with the same files, contents,
// owners and modes; the order in the archive and the times do not count.
type Tree struct {
	ID    string
	Files int
	Bytes int64
}

type sum = [sha256.Size]byte

// readTree reads a tar to its end.
func readTree(r io.Reader) (Tree, error) {
	var t Tree
	var entries []sum
	// A file with several names comes once with its contents and then as links to that name, and which
	// name is first depends on the folder's order on disk: each name counts as the file itself.
	type file struct{ body, meta sum }
	files := map[sum]file{}
	links := map[sum][]string{}
	add := func(name string, f file, linked string) {
		entries = append(entries, sha256.Sum256(fmt.Appendf(nil, "%q %x %x %q", name, f.meta, f.body, linked)))
	}
	names := map[sum]string{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return t, err
		}
		name := path.Clean(h.Name)
		if path.IsAbs(h.Name) || name == ".." || strings.HasPrefix(name, "../") {
			return t, fmt.Errorf("unsafe name in the archive: %q", h.Name)
		}
		t.Files++
		key := sha256.Sum256([]byte(name))
		if h.Typeflag == tar.TypeLink {
			to := sha256.Sum256([]byte(path.Clean(h.Linkname)))
			if _, ok := files[to]; !ok {
				return t, fmt.Errorf("a link in the archive has no file: %q", h.Name)
			}
			links[to] = append(links[to], name)
			continue
		}
		body := sha256.New()
		n, err := io.Copy(body, tr)
		if err != nil {
			return t, err
		}
		t.Bytes += n
		f := file{meta: sha256.Sum256(fmt.Appendf(nil, "%d %d %d %d %d %d %d %q", h.Typeflag, h.Mode, h.Uid, h.Gid, h.Size, h.Devmajor, h.Devminor, h.Linkname))}
		body.Sum(f.body[:0])
		if h.Typeflag != tar.TypeReg {
			add(name, f, "")
			continue
		}
		files[key] = f
		names[key] = name
	}
	if t.Files == 0 {
		return t, errors.New("the archive is empty")
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return t, err
	}
	for key, f := range files {
		all := append([]string{names[key]}, links[key]...)
		if len(all) == 1 {
			add(all[0], f, "")
			continue
		}
		slices.Sort(all)
		for _, n := range all {
			add(n, f, all[0])
		}
	}
	slices.SortFunc(entries, func(a, b sum) int { return bytes.Compare(a[:], b[:]) })
	id := sha256.New()
	for _, e := range entries {
		id.Write(e[:])
	}
	t.ID = fmt.Sprintf("%x", id.Sum(nil))
	return t, nil
}
