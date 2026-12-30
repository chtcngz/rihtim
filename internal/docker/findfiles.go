package docker

import (
	"archive/tar"
	"context"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// What a search in one container may read where it has no find of its own.
const (
	findBytes   = 16 << 20
	findEntries = 20_000
	findDepth   = "8"
)

// FindFilesAPI looks for the files with the extension in a container. find of the container's image
// looks everywhere; an image without it, or a stopped container, has only the folders given read.
// What could not be looked through is left out.
func (c *Client) FindFilesAPI(ctx context.Context, id, ext string, folders []string) []string {
	e := c.engine()
	cmd := []string{"find", "/", "-maxdepth", findDepth,
		"(", "-path", "/proc", "-o", "-path", "/sys", "-o", "-path", "/dev", "-o", "-name", "node_modules", "-o", "-name", ".git", ")", "-prune",
		"-o", "-type", "f", "-name", "*" + ext, "-print"}
	// Its errors (a folder that went meanwhile) do not make what it found wrong; 126 and 127 are no find.
	if out, _, code, err := e.execOutput(ctx, id, cmd, "0"); err == nil && code < 126 {
		var list []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "/") && strings.HasSuffix(line, ext) {
				list = append(list, line)
			}
		}
		return list
	}
	var list []string
	seen := map[string]bool{}
	left := int64(findBytes)
	for _, dir := range folders {
		if ctx.Err() != nil || left <= 0 {
			break
		}
		for _, p := range e.findByArchive(ctx, id, dir, ext, &left) {
			if !seen[p] {
				seen[p] = true
				list = append(list, p)
			}
		}
	}
	return list
}

func (e *engine) findByArchive(ctx context.Context, id, dir, ext string, left *int64) []string {
	dir, st, err := e.resolve(ctx, id, CPath(dir))
	if err != nil || dir == "/" {
		return nil
	}
	if st.Mode&uint32(fs.ModeDir) == 0 { // a file mounted by itself
		if strings.HasSuffix(dir, ext) {
			return []string{dir}
		}
		return nil
	}
	resp, err := e.archive(ctx, http.MethodGet, id, dir, nil)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	cr := &countReader{r: io.LimitReader(resp.Body, *left)}
	defer func() { *left -= cr.n }()
	var list []string
	tr := tar.NewReader(cr)
	for range findEntries {
		h, err := tr.Next()
		if err != nil {
			break // its end, or as much as may be read
		}
		if h.Typeflag == tar.TypeReg && strings.HasSuffix(h.Name, ext) {
			list = append(list, path.Join(path.Dir(dir), h.Name)) // the names start with the folder's own
		}
	}
	return list
}

// FilesUnder are the files with the extension in a folder of a container, however deep. The folder is one
// known to hold them, so more of it is read than in a search.
func FilesUnder(ctx context.Context, id, dir, ext string) []string {
	e, err := newEngine(ctx)
	if err != nil {
		return nil
	}
	left := int64(16 * findBytes)
	return e.findByArchive(ctx, id, dir, ext, &left)
}
