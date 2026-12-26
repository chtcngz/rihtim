package docker

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A container's files, as the Docker screen browses them. A folder is listed by a shell in the
// container (as root, so that every folder opens), or, when it does not run or has no shell, from
// the engine's archive of it. Files are read and written through that archive: no shell is needed,
// and a stopped container's files are there too.

// CEntry is an entry of a folder in a container.
type CEntry struct {
	Name string `json:"name"`
	// dir, file, link or other (a device, a socket, a pipe).
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	// -rw-r--r--; empty when it is not known.
	Mode  string `json:"mode"`
	MTime int64  `json:"mtime"`
	// A link's target, and whether it is a folder: it opens as one.
	Link    string `json:"link,omitempty"`
	LinkDir bool   `json:"linkDir,omitempty"`
}

// CDir is a folder of a container.
type CDir struct {
	Path    string   `json:"path"`
	Entries []CEntry `json:"entries"`
	// Read from the archive, which was too big to read whole: the first entries only.
	Partial bool `json:"partial"`
	// The container cannot run a shell (stopped, or none in its image): what needs one cannot be done.
	NoShell bool `json:"noShell"`
}

// CFile is a file of a container, as it is shown.
type CFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode string `json:"mode"`
	// Text, when it is one and not too big to show.
	Text    bool   `json:"text"`
	Content string `json:"content"`
	TooBig  bool   `json:"tooBig"`
}

// CPath cleans a path given for a container: absolute, without .. above the root.
func CPath(p string) string {
	return path.Clean("/" + strings.TrimSpace(p))
}

// CMount is a mount of a container: what is under Path is not in the container's own layer.
type CMount struct {
	Path string `json:"path"`
	// volume, bind, tmpfs...
	Kind string `json:"kind"`
	// The volume's name, or the path on the engine's computer.
	Source string `json:"source"`
	RW     bool   `json:"rw"`
}

// CInfo is what the file browser needs to know of a container.
type CInfo struct {
	Name    string   `json:"name"`
	Running bool     `json:"running"`
	WorkDir string   `json:"workDir"`
	Mounts  []CMount `json:"mounts"`
}

// ContainerFS tells about container id: whether it runs, where it works, what is mounted in it.
func ContainerFS(ctx context.Context, id string) (CInfo, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return CInfo{}, err
	}
	var r struct {
		Name   string
		State  struct{ Running, Paused bool }
		Config struct {
			WorkingDir string
		}
		Mounts []struct {
			Type, Name, Source, Destination string
			RW                              bool
		}
	}
	if err := e.get(ctx, "/containers/"+url.PathEscape(id)+"/json", &r); err != nil {
		return CInfo{}, err
	}
	info := CInfo{Name: strings.TrimPrefix(r.Name, "/"), Running: r.State.Running && !r.State.Paused, WorkDir: r.Config.WorkingDir}
	for _, m := range r.Mounts {
		src := m.Source
		if m.Type == "volume" && m.Name != "" {
			src = m.Name
		}
		info.Mounts = append(info.Mounts, CMount{Path: CPath(m.Destination), Kind: m.Type, Source: src, RW: m.RW})
	}
	return info, nil
}

// --- listing

const listScript = `cd -- "$1" 2>/dev/null || { [ -e "$1" ] && exit 3; exit 4; }
if command -v stat >/dev/null 2>&1; then
  stat -c '%f %s %Y %n' -- .* * 2>/dev/null
  for f in .* *; do [ -L "$f" ] || continue; d=; [ -d "$f" ] && d=D; printf 'L\t%s\t%s\t%s\n' "$d" "$(readlink -- "$f" 2>/dev/null)" "$f"; done
else
  for f in .* *; do
    case "$f" in .|..) continue;; esac
    [ -e "$f" ] || [ -L "$f" ] || continue
    if [ -L "$f" ]; then t=l; elif [ -d "$f" ]; then t=d; elif [ -f "$f" ]; then t=f; else t=o; fi
    printf 'T %s %s\n' "$t" "$f"
    if [ -L "$f" ]; then d=; [ -d "$f" ] && d=D; printf 'L\t%s\t%s\t%s\n' "$d" "$(readlink -- "$f" 2>/dev/null)" "$f"; fi
  done
fi`

// ListDir lists a folder of container id.
func ListDir(ctx context.Context, id, dir string) (CDir, error) {
	dir = CPath(dir)
	e, err := newEngine(ctx)
	if err != nil {
		return CDir{}, err
	}
	out, stderr, code, err := e.execOutput(ctx, id, []string{"/bin/sh", "-c", listScript, "sh", dir}, "0")
	switch {
	case err == nil && code == 0:
		return CDir{Path: dir, Entries: parseListing(string(out))}, nil
	case err == nil && code == 3:
		return CDir{}, fmt.Errorf("%s is not a folder that can be opened", dir)
	case err == nil && code == 4:
		return CDir{}, fmt.Errorf("%s: %w", dir, errNoPath)
	}
	// Not running, or no shell: the archive.
	d, aerr := e.listByArchive(ctx, id, dir)
	if aerr != nil {
		if err == nil && len(stderr) > 0 {
			return CDir{}, fmt.Errorf("%s", strings.TrimSpace(string(stderr)))
		}
		return CDir{}, aerr
	}
	d.NoShell = true
	return d, nil
}

// parseListing reads listScript's output.
func parseListing(out string) []CEntry {
	byName := map[string]*CEntry{}
	var order []string
	add := func(c CEntry) {
		if c.Name == "." || c.Name == ".." || c.Name == "" {
			return
		}
		if _, ok := byName[c.Name]; !ok {
			order = append(order, c.Name)
		}
		cc := c
		byName[c.Name] = &cc
	}
	var links [][]string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "L\t"):
			if f := strings.SplitN(line, "\t", 4); len(f) == 4 {
				links = append(links, f)
			}
		case strings.HasPrefix(line, "T "):
			if f := strings.SplitN(line, " ", 3); len(f) == 3 {
				add(CEntry{Name: f[2], Kind: map[string]string{"d": "dir", "f": "file", "l": "link", "o": "other"}[f[1]]})
			}
		default:
			f := strings.SplitN(line, " ", 4)
			if len(f) != 4 {
				continue
			}
			raw, err1 := strconv.ParseUint(f[0], 16, 32)
			size, err2 := strconv.ParseInt(f[1], 10, 64)
			mtime, err3 := strconv.ParseInt(f[2], 10, 64)
			if err1 != nil || err2 != nil || err3 != nil {
				continue
			}
			kind, mode := unixMode(uint32(raw))
			add(CEntry{Name: f[3], Kind: kind, Size: size, Mode: mode, MTime: mtime})
		}
	}
	for _, f := range links {
		c := byName[f[3]]
		if c == nil {
			continue
		}
		c.Kind, c.Link, c.LinkDir = "link", f[2], f[1] == "D"
	}
	list := make([]CEntry, 0, len(order))
	for _, n := range order {
		list = append(list, *byName[n])
	}
	sortEntries(list)
	return list
}

// unixMode is a raw st_mode's kind and its ls form.
func unixMode(m uint32) (string, string) {
	kind, c := "other", byte('?')
	switch m & 0xF000 {
	case 0x4000:
		kind, c = "dir", 'd'
	case 0x8000:
		kind, c = "file", '-'
	case 0xA000:
		kind, c = "link", 'l'
	case 0x2000:
		c = 'c'
	case 0x6000:
		c = 'b'
	case 0x1000:
		c = 'p'
	case 0xC000:
		c = 's'
	}
	return kind, string(c) + perms(m)
}

func perms(m uint32) string {
	b := []byte("rwxrwxrwx")
	for i := range b {
		if m&(1<<(8-i)) == 0 {
			b[i] = '-'
		}
	}
	special := func(bit uint32, at int, on, off byte) {
		if m&bit == 0 {
			return
		}
		if b[at] == 'x' {
			b[at] = on
		} else {
			b[at] = off
		}
	}
	special(0o4000, 2, 's', 'S')
	special(0o2000, 5, 's', 'S')
	special(0o1000, 8, 't', 'T')
	return string(b)
}

// sortEntries puts folders (and links to them) first, then by name.
func sortEntries(list []CEntry) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i].Kind == "dir" || list[i].LinkDir, list[j].Kind == "dir" || list[j].LinkDir
		if a != b {
			return a
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

// The archive of a folder holds all that is under it: it is read up to these.
const (
	archiveListBytes   = 64 << 20
	archiveListEntries = 50000
)

func (e *engine) listByArchive(ctx context.Context, id, dir string) (CDir, error) {
	st, err := e.stat(ctx, id, dir)
	if err != nil {
		return CDir{}, err
	}
	if st.Mode&uint32(fs.ModeSymlink) != 0 && st.LinkTarget != "" {
		dir = st.LinkTarget
	}
	resp, err := e.archive(ctx, http.MethodGet, id, dir, nil)
	if err != nil {
		return CDir{}, err
	}
	defer resp.Body.Close()
	cr := &countReader{r: resp.Body}
	tr := tar.NewReader(cr)
	d := CDir{Path: dir}
	base := ""
	for n := 0; ; n++ {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return CDir{}, err
		}
		// "./x", or "/x" when the folder is the root.
		name := strings.Trim(strings.TrimPrefix(h.Name, "./"), "/")
		// The first entry is the folder itself; the others are under its name.
		if n == 0 {
			if h.Typeflag != tar.TypeDir {
				return CDir{}, fmt.Errorf("%s is not a folder", dir)
			}
			base = name
			continue
		}
		rel, under := strings.CutPrefix(name, base+"/")
		if base == "" || base == "." {
			rel, under = name, true
		}
		// Only what is right in it; what is deeper is read past.
		if under && rel != "" && !strings.Contains(rel, "/") {
			d.Entries = append(d.Entries, entryOf(rel, h))
		}
		if cr.n > archiveListBytes || n > archiveListEntries {
			d.Partial = true
			break
		}
	}
	// A link's target that is a folder opens as one: the archive does not say which are.
	for i := range d.Entries {
		c := &d.Entries[i]
		if c.Kind != "link" {
			continue
		}
		target := c.Link
		if !path.IsAbs(target) {
			target = path.Join(dir, target)
		}
		if st, err := e.stat(ctx, id, target); err == nil {
			mode := st.Mode
			if mode&uint32(fs.ModeSymlink) != 0 && st.LinkTarget != "" {
				if t, err := e.stat(ctx, id, st.LinkTarget); err == nil {
					mode = t.Mode
				}
			}
			c.LinkDir = mode&uint32(fs.ModeDir) != 0
		}
	}
	sortEntries(d.Entries)
	return d, nil
}

func entryOf(name string, h *tar.Header) CEntry {
	c := CEntry{Name: name, Size: h.Size, MTime: h.ModTime.Unix()}
	var t uint32
	switch h.Typeflag {
	case tar.TypeDir:
		c.Kind, t = "dir", 0x4000
	case tar.TypeReg, tar.TypeRegA:
		c.Kind, t = "file", 0x8000
	case tar.TypeSymlink:
		c.Kind, t, c.Link = "link", 0xA000, h.Linkname
	case tar.TypeLink:
		// A hard link is a file like the one it shares its data with.
		c.Kind, t = "file", 0x8000
	case tar.TypeChar:
		c.Kind, t = "other", 0x2000
	case tar.TypeBlock:
		c.Kind, t = "other", 0x6000
	case tar.TypeFifo:
		c.Kind, t = "other", 0x1000
	default:
		c.Kind = "other"
	}
	_, c.Mode = unixMode(t | uint32(h.Mode)&0o7777)
	if c.Kind != "file" {
		c.Size = 0
	}
	return c
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// --- files

// pathStat is the engine's stat of a path in a container.
type pathStat struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Mode       uint32 `json:"mode"`
	LinkTarget string `json:"linkTarget"`
}

func (e *engine) stat(ctx context.Context, id, p string) (pathStat, error) {
	resp, err := e.archive(ctx, http.MethodHead, id, p, nil)
	if err != nil {
		return pathStat{}, err
	}
	resp.Body.Close()
	var st pathStat
	raw, err := base64.StdEncoding.DecodeString(resp.Header.Get("X-Docker-Container-Path-Stat"))
	if err != nil {
		return pathStat{}, err
	}
	return st, json.Unmarshal(raw, &st)
}

// errNoPath is a path that is not in the container.
var errNoPath = errors.New("no such file or folder")

// archive calls the engine's archive of a path: GET reads it, HEAD stats it, PUT extracts body (a
// tar) into it.
func (e *engine) archive(ctx context.Context, method, id, p string, body io.Reader) (*http.Response, error) {
	u := "http://docker/containers/" + url.PathEscape(id) + "/archive?path=" + url.QueryEscape(p)
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-tar")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound && method != http.MethodPut {
		// No such path, or no such container: a HEAD's answer has no message to tell which.
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		var msg struct{ Message string }
		if json.Unmarshal(data, &msg) == nil && strings.HasPrefix(msg.Message, "No such container") {
			return nil, errors.New(msg.Message)
		}
		if method == http.MethodHead {
			if err := e.get(ctx, "/containers/"+url.PathEscape(id)+"/json", nil); err != nil {
				return nil, err
			}
		}
		return nil, fmt.Errorf("%s: %w", p, errNoPath)
	}
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var msg struct{ Message string }
		if json.Unmarshal(data, &msg) == nil && msg.Message != "" {
			return nil, errors.New(msg.Message)
		}
		return nil, fmt.Errorf("docker: %s", resp.Status)
	}
	return resp, nil
}

// resolve follows a path's links to what they point at.
func (e *engine) resolve(ctx context.Context, id, p string) (string, pathStat, error) {
	for range 8 {
		st, err := e.stat(ctx, id, p)
		if err != nil {
			return "", st, err
		}
		if st.Mode&uint32(fs.ModeSymlink) == 0 || st.LinkTarget == "" || st.LinkTarget == p {
			return p, st, nil
		}
		p = st.LinkTarget
	}
	return "", pathStat{}, fmt.Errorf("%s: too many links", p)
}

// fileHeader reads the archive of a file: its tar header, and its content into w (up to max bytes
// when max > 0).
func (e *engine) fileHeader(ctx context.Context, id, p string, w io.Writer, max int64) (*tar.Header, error) {
	resp, err := e.archive(ctx, http.MethodGet, id, p, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	tr := tar.NewReader(resp.Body)
	h, err := tr.Next()
	if err != nil {
		return nil, err
	}
	if h.Typeflag == tar.TypeDir {
		return nil, fmt.Errorf("%s is a folder", p)
	}
	if w != nil {
		r := io.Reader(tr)
		if max > 0 {
			r = io.LimitReader(tr, max)
		}
		if _, err := io.Copy(w, r); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// ReadFile reads a file of container id (through its links) to show it: its content when it is text
// of at most max bytes.
func ReadFile(ctx context.Context, id, p string, max int64) (CFile, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return CFile{}, err
	}
	return e.readFile(ctx, id, p, max)
}

// ReadTextAPI is a text file of a container on this client's engine, of at most max bytes.
func (c *Client) ReadTextAPI(ctx context.Context, id, p string, max int64) (string, error) {
	f, err := c.engine().readFile(ctx, id, p, max)
	if err == nil && !f.Text {
		err = fmt.Errorf("%s is no text of at most %d bytes", f.Path, max)
	}
	return f.Content, err
}

// ReadHead is the first bytes of a file of container id, at most max: enough of a large one (a jar)
// to tell what it is. The container need not run.
func ReadHead(ctx context.Context, id, p string, max int64) ([]byte, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return nil, err
	}
	p, _, err = e.resolve(ctx, id, CPath(p))
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	_, err = e.fileHeader(ctx, id, p, &b, max)
	return b.Bytes(), err
}

// CopyFile writes a file of container id to w. The container need not run.
func CopyFile(ctx context.Context, id, p string, w io.Writer) error {
	e, err := newEngine(ctx)
	if err != nil {
		return err
	}
	if p, _, err = e.resolve(ctx, id, CPath(p)); err != nil {
		return err
	}
	_, err = e.fileHeader(ctx, id, p, w, 0)
	return err
}

func (e *engine) readFile(ctx context.Context, id, p string, max int64) (CFile, error) {
	p, st, err := e.resolve(ctx, id, CPath(p))
	if err != nil {
		return CFile{}, err
	}
	if st.Mode&uint32(fs.ModeDir) != 0 {
		return CFile{}, fmt.Errorf("%s is a folder", p)
	}
	f := CFile{Path: p, Size: st.Size, Mode: fs.FileMode(st.Mode).String()}
	if st.Size > max {
		f.TooBig = true
		return f, nil
	}
	var b bytes.Buffer
	if _, err := e.fileHeader(ctx, id, p, &b, max+1); err != nil {
		return CFile{}, err
	}
	f.Text = isText(b.Bytes())
	if f.Text {
		f.Content = b.String()
	}
	return f, nil
}

// isText: no NUL in it, and UTF-8 (a cut last rune aside).
func isText(b []byte) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	for len(b) > 0 && !utf8.Valid(b) {
		r, _ := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || len(b) < 4 {
			return false
		}
		b = b[:len(b)-1]
	}
	return true
}

// WriteFile writes content to a file of container id, through its links. A file that is there keeps
// its mode and owner; a new one is root's, 0644.
func WriteFile(ctx context.Context, id, p string, content []byte) error {
	e, err := newEngine(ctx)
	if err != nil {
		return err
	}
	p = CPath(p)
	h := &tar.Header{Mode: 0o644}
	if real, _, err := e.resolve(ctx, id, p); err == nil {
		p = real
		if old, err := e.fileHeader(ctx, id, p, nil, 0); err == nil {
			h.Mode, h.Uid, h.Gid, h.Uname, h.Gname = old.Mode, old.Uid, old.Gid, old.Uname, old.Gname
		} else {
			return err
		}
	} else if !errors.Is(err, errNoPath) {
		return err
	}
	h.Name, h.Typeflag, h.Size, h.ModTime = path.Base(p), tar.TypeReg, int64(len(content)), time.Now()
	return e.put(ctx, id, path.Dir(p), func(tw *tar.Writer) error {
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		_, err := tw.Write(content)
		return err
	})
}

// NewFile makes an empty file in container id, root's, 0644: not over one that is there.
func NewFile(ctx context.Context, id, p string) error {
	e, err := newEngine(ctx)
	if err != nil {
		return err
	}
	p = CPath(p)
	if _, err := e.stat(ctx, id, p); err == nil {
		return fmt.Errorf("%s is there already", p)
	}
	return e.put(ctx, id, path.Dir(p), func(tw *tar.Writer) error {
		return tw.WriteHeader(&tar.Header{Name: path.Base(p), Typeflag: tar.TypeReg, Mode: 0o644, ModTime: time.Now()})
	})
}

// MakeDir makes a folder in container id, root's, 0755.
func MakeDir(ctx context.Context, id, p string) error {
	e, err := newEngine(ctx)
	if err != nil {
		return err
	}
	p = CPath(p)
	if _, err := e.stat(ctx, id, p); err == nil {
		return fmt.Errorf("%s is there already", p)
	}
	return e.put(ctx, id, path.Dir(p), func(tw *tar.Writer) error {
		return tw.WriteHeader(&tar.Header{Name: path.Base(p) + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Now()})
	})
}

// CopyIn puts the file at host path from into folder dir of container id, root's, with its mode.
func CopyIn(ctx context.Context, id, dir, from string) error {
	e, err := newEngine(ctx)
	if err != nil {
		return err
	}
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", from)
	}
	mode := int64(fi.Mode().Perm())
	if mode&0o444 == 0 {
		mode = 0o644
	}
	return e.put(ctx, id, CPath(dir), func(tw *tar.Writer) error {
		if err := tw.WriteHeader(&tar.Header{Name: fi.Name(), Typeflag: tar.TypeReg, Mode: mode, Size: fi.Size(), ModTime: fi.ModTime()}); err != nil {
			return err
		}
		_, err := io.Copy(tw, f)
		return err
	})
}

// put extracts the tar write writes into folder dir of container id.
func (e *engine) put(ctx context.Context, id, dir string, write func(*tar.Writer) error) error {
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := write(tw)
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	resp, err := e.archive(ctx, http.MethodPut, id, dir, pr)
	pr.Close()
	if err != nil {
		if strings.Contains(err.Error(), "Could not find the file") || strings.Contains(err.Error(), "no such file") {
			return fmt.Errorf("%s: %w", dir, errNoPath)
		}
		return err
	}
	resp.Body.Close()
	return nil
}

// CopyOut writes a file of container id (through its links) to w, or a folder as a tar of it. It
// says which it was.
func CopyOut(ctx context.Context, id, p string, w io.Writer) (dir bool, err error) {
	e, err := newEngine(ctx)
	if err != nil {
		return false, err
	}
	p, st, err := e.resolve(ctx, id, CPath(p))
	if err != nil {
		return false, err
	}
	if st.Mode&uint32(fs.ModeDir) != 0 {
		resp, err := e.archive(ctx, http.MethodGet, id, p, nil)
		if err != nil {
			return true, err
		}
		defer resp.Body.Close()
		_, err = io.Copy(w, resp.Body)
		return true, err
	}
	_, err = e.fileHeader(ctx, id, p, w, 0)
	return false, err
}

// IsDir says whether a path of container id is a folder (through its links).
func IsDir(ctx context.Context, id, p string) (bool, error) {
	e, err := newEngine(ctx)
	if err != nil {
		return false, err
	}
	_, st, err := e.resolve(ctx, id, CPath(p))
	return st.Mode&uint32(fs.ModeDir) != 0, err
}

// RemovePath removes a file or a folder, with all in it, of container id: by its rm, so the
// container must run.
func RemovePath(ctx context.Context, id, p string) error {
	p = CPath(p)
	if p == "/" {
		return errors.New("the root is not removed")
	}
	e, err := newEngine(ctx)
	if err != nil {
		return err
	}
	_, stderr, code, err := e.execOutput(ctx, id, []string{"rm", "-rf", "--", p}, "0")
	if err != nil {
		return err
	}
	if code != 0 {
		msg := strings.TrimSpace(string(stderr))
		switch {
		case msg != "":
		case code == 126 || code == 127:
			msg = "the container has no rm (its image has no shell tools): it cannot be removed from here"
		default:
			msg = fmt.Sprintf("rm exited with %d", code)
		}
		return errors.New(msg)
	}
	return nil
}

// --- commands in a container, without a TTY

// execOutput runs cmd in container id as user (empty: the container's) and returns its output, its
// errors and its exit code. err is that it could not be run (the container does not run, say).
func (e *engine) execOutput(ctx context.Context, id string, cmd []string, user string, env ...string) ([]byte, []byte, int, error) {
	create := map[string]any{"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": cmd, "Env": append([]string{"LC_ALL=C.UTF-8"}, env...)}
	if user != "" {
		create["User"] = user
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := e.post(ctx, "/containers/"+url.PathEscape(id)+"/exec", create, &created); err != nil {
		return nil, nil, -1, err
	}
	conn, err := e.raw.Dial(ctx)
	if err != nil {
		return nil, nil, -1, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	body, _ := json.Marshal(map[string]any{"Detach": false, "Tty": false})
	req, _ := http.NewRequest(http.MethodPost, "http://docker/exec/"+created.ID+"/start", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if err := req.Write(conn); err != nil {
		return nil, nil, -1, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, nil, -1, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return nil, nil, -1, fmt.Errorf("exec: %s %s", resp.Status, strings.TrimSpace(string(data)))
	}
	var stdout, stderr bytes.Buffer
	if err := demuxTo(br, &stdout, &stderr, 32<<20); err != nil && ctx.Err() == nil {
		return nil, nil, -1, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, -1, err
	}
	var st struct{ ExitCode int }
	if err := e.get(ctx, "/exec/"+created.ID+"/json", &st); err != nil {
		return nil, nil, -1, err
	}
	return stdout.Bytes(), stderr.Bytes(), st.ExitCode, nil
}

// ExecOutputAPI runs cmd in a container of this client's engine and returns what it printed, its
// errors included. A secret goes in env: the command line is told in the engine's events.
func (c *Client) ExecOutputAPI(ctx context.Context, id string, cmd, env []string) (string, error) {
	out, errs, _, err := c.engine().execOutput(ctx, id, cmd, "", env...)
	return string(out) + string(errs), err
}

// demuxTo splits Docker's framed stream into its output and its errors, each up to max bytes.
func demuxTo(r io.Reader, stdout, stderr *bytes.Buffer, max int) error {
	head := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if !frameHead(head) {
			return errors.New("exec: a broken stream")
		}
		w := stdout
		if head[0] == 2 {
			w = stderr
		}
		n := int64(binary.BigEndian.Uint32(head[4:]))
		if w.Len()+int(n) > max {
			if _, err := io.CopyN(io.Discard, r, n); err != nil {
				return err
			}
			continue
		}
		if _, err := io.CopyN(w, r, n); err != nil {
			return err
		}
	}
}
