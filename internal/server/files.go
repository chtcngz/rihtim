package server

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/chtcngz/rihtim/internal/files"
)

// A workspace on a server keeps its files here, where they are edited; what its containers mount is
// copied there. A file goes again when it changed here. One that changed there since (a database's
// data, what a container writes into its folder) is the server's from then on: it is never written
// over nor deleted, and nothing comes back.

// Item is a file or folder that containers mount: Local here, Remote below the workspace's folder there.
type Item struct {
	Local  string `json:"local"`
	Remote string `json:"remote"` // with slashes
	// Written there and read here: only the folder is made.
	Back bool `json:"back,omitempty"`
}

// stamp is a file as both sides can tell it: the copy gets the time of its original.
type stamp struct {
	Size int64 `json:"s"`
	Time int64 `json:"t"` // seconds
}

type sent struct {
	Files map[string]stamp `json:"files"` // by the path there
	Kept  map[string]stamp `json:"kept"`  // changed on both sides: as it is here, told once
}

// Place is a workspace's place on a server.
type Place struct {
	Base string   // there, absolute
	Note string   // the file here that remembers what was sent
	Skip []string // folders here that do not go

	mu sync.Mutex
}

// Result is what a copying did.
type Result struct {
	Files int
	Bytes int64
	// Changed on both sides, and left as they are there.
	Kept []string
}

// Home is the login's home folder there.
func Home(ctx context.Context, c *ssh.Client) (string, error) {
	out, err := (&Conn{Client: c}).run(ctx, `printf '%s' "$HOME"`+"\n")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(out, "/") {
		return "", errors.New("the server's user has no home folder")
	}
	return out, nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

type local struct {
	file string
	info fs.FileInfo
	link string
}

func (l local) stamp() stamp {
	if l.link != "" {
		return stamp{Size: int64(len(l.link))}
	}
	return stamp{l.info.Size(), l.info.ModTime().Unix()}
}

// here lists the items' files by their path there. Folders end with a slash.
func (f *Place) here(items []Item) (map[string]local, error) {
	out := map[string]local{}
	skip := map[string]bool{}
	for _, p := range f.Skip {
		skip[p] = true
	}
	for _, it := range items {
		if it.Back {
			skip[it.Local] = true
		}
	}
	for _, it := range items {
		if it.Back {
			continue
		}
		err := filepath.WalkDir(it.Local, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) && p != it.Local {
					return nil // gone meanwhile, or a container's own
				}
				return err
			}
			if skip[p] {
				return filepath.SkipDir
			}
			rel, err := filepath.Rel(it.Local, p)
			if err != nil {
				return err
			}
			name := path.Join(it.Remote, filepath.ToSlash(rel))
			info, err := d.Info()
			if p == it.Local {
				info, err = os.Stat(p) // a mounted link is what it leads to
			}
			if err != nil {
				return nil //nolint:nilerr // gone meanwhile
			}
			switch {
			case info.IsDir():
				out[name+"/"] = local{file: p, info: info}
			case info.Mode().IsRegular():
				out[name] = local{file: p, info: info}
			case info.Mode()&fs.ModeSymlink != 0:
				if to, err := os.Readlink(p); err == nil {
					out[name] = local{file: p, info: info, link: filepath.ToSlash(to)}
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// there lists the server's side; closed are the folders this user may not look into: a container's.
func (f *Place) there(ctx context.Context, c *ssh.Client) (got map[string]stamp, dirs map[string]bool, closed []string, err error) {
	out, err := (&Conn{Client: c}).run(ctx, `mkdir -p `+quote(f.Base)+` && chmod 700 `+quote(f.Base)+` && cd `+quote(f.Base)+` || exit 1
find . -mindepth 1 \( -type d ! -readable -printf 'x 0 0 %P\0' -prune \) -o \( -type d ! -executable -printf 'x 0 0 %P\0' -prune \) -o -type d -printf 'd 0 0 %P\0' -o -type l -printf 'l %s 0 %P\0' -o -type f -printf 'f %s %T@ %P\0' 2>/dev/null
exit 0
`)
	if err != nil {
		return nil, nil, nil, err
	}
	got, dirs = map[string]stamp{}, map[string]bool{}
	for line := range strings.SplitSeq(out, "\x00") {
		p := strings.SplitN(line, " ", 4)
		if len(p) != 4 {
			continue
		}
		switch p[0] {
		case "x":
			closed = append(closed, p[3]+"/")
			dirs[p[3]] = true
		case "d":
			dirs[p[3]] = true
		default:
			size, _ := strconv.ParseInt(p[1], 10, 64)
			whole, _, _ := strings.Cut(p[2], ".")
			at, _ := strconv.ParseInt(whole, 10, 64)
			got[p[3]] = stamp{size, at}
		}
	}
	return got, dirs, closed, nil
}

func (f *Place) remembered() sent {
	s := sent{Files: map[string]stamp{}, Kept: map[string]stamp{}}
	if data, err := os.ReadFile(f.Note); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	if s.Files == nil {
		s.Files = map[string]stamp{}
	}
	if s.Kept == nil {
		s.Kept = map[string]stamp{}
	}
	return s
}

func (f *Place) remember(s sent) error {
	if err := os.MkdirAll(filepath.Dir(f.Note), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return files.Replace(f.Note, data, 0o600)
}

// plan tells what goes, what is deleted there and what is left to the server.
func plan(mine map[string]local, was sent, theirs map[string]stamp, closed []string) (send, drop, kept []string) {
	isClosed := func(name string) bool {
		return slices.ContainsFunc(closed, func(d string) bool { return strings.HasPrefix(name, d) })
	}
	for name, l := range mine {
		if strings.HasSuffix(name, "/") || isClosed(name) {
			continue
		}
		now := l.stamp()
		before, known := was.Files[name]
		remote, exists := theirs[name]
		switch {
		case exists && remote == now:
			// The same already.
		case !exists:
			send = append(send, name)
		case known && remote == before:
			send = append(send, name)
		case known && now == before:
			// Only the server's changed.
		case was.Kept[name] != now:
			kept = append(kept, name)
		}
	}
	for name, before := range was.Files {
		if _, still := mine[name]; !still && theirs[name] == before && !isClosed(name) {
			drop = append(drop, name)
		}
	}
	slices.Sort(send)
	slices.Sort(drop)
	slices.Sort(kept)
	return send, drop, kept
}

// Changed tells, without asking the server, whether something changed here since the last copying.
func (f *Place) Changed(items []Item) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mine, err := f.here(items)
	if err != nil {
		return false, err
	}
	was := f.remembered()
	for name, l := range mine {
		if now := l.stamp(); !strings.HasSuffix(name, "/") && was.Files[name] != now && was.Kept[name] != now {
			return true, nil
		}
	}
	for name := range was.Files {
		if _, still := mine[name]; !still {
			return true, nil
		}
	}
	return false, nil
}

// Copy brings the server's copy of the items up to date.
func (f *Place) Copy(ctx context.Context, c *ssh.Client, items []Item) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var r Result
	mine, err := f.here(items)
	if err != nil {
		return r, err
	}
	theirs, dirs, closed, err := f.there(ctx, c)
	if err != nil {
		return r, err
	}
	was := f.remembered()
	send, drop, kept := plan(mine, was, theirs, closed)
	r.Kept = kept

	// A folder that is there keeps its owner and mode: a container may have changed them.
	var folders []string
	want := func(dir string) {
		for d := dir; d != "." && d != "" && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
			folders = append(folders, d)
		}
	}
	for name := range mine {
		if strings.HasSuffix(name, "/") {
			want(strings.TrimSuffix(name, "/"))
		} else {
			want(path.Dir(name))
		}
	}
	for _, it := range items {
		if it.Back {
			want(it.Remote)
		} else if _, err := os.Stat(it.Local); errors.Is(err, fs.ErrNotExist) {
			want(it.Remote) // docker makes a missing folder too
		}
	}
	slices.SortFunc(folders, func(a, b string) int { return cmp.Compare(a, b) })

	if len(send)+len(folders) > 0 {
		gone, err := f.send(ctx, c, mine, folders, send)
		if err != nil {
			return r, err
		}
		send = slices.DeleteFunc(send, func(n string) bool { return gone[n] })
	}
	if len(drop) > 0 {
		// Only files Rıhtım sent, and that are as it sent them.
		var list strings.Builder
		for _, n := range drop {
			list.WriteString(" " + quote("./"+n))
		}
		if _, err := (&Conn{Client: c}).run(ctx, "cd "+quote(f.Base)+" || exit 1\nfor n in"+list.String()+"; do rm -f -- \"$n\"; done\nexit 0\n"); err != nil {
			return r, err
		}
	}
	next := sent{Files: map[string]stamp{}, Kept: map[string]stamp{}}
	for name, l := range mine {
		if strings.HasSuffix(name, "/") {
			continue
		}
		now := l.stamp()
		remote, exists := theirs[name]
		switch {
		case slices.Contains(kept, name) || was.Kept[name] == now:
			next.Kept[name] = now
			if b, ok := was.Files[name]; ok {
				next.Files[name] = b
			}
		case exists && remote != now && was.Files[name] == now:
			next.Files[name] = now
		default:
			next.Files[name] = now
		}
	}
	for _, n := range send {
		r.Files++
		r.Bytes += mine[n].stamp().Size
		next.Files[n] = mine[n].stamp()
		delete(next.Kept, n)
	}
	return r, f.remember(next)
}

// send writes folders and files through tar. --overwrite writes into a file that is there: one that a
// container mounts by itself stays the same file.
func (f *Place) send(ctx context.Context, c *ssh.Client, mine map[string]local, folders, names []string) (map[string]bool, error) {
	s, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer stop()
	in, err := s.StdinPipe()
	if err != nil {
		return nil, err
	}
	var said bytes.Buffer
	s.Stderr = &said
	if err := s.Start("umask 022; tar -xzpf - --overwrite --no-same-owner -C " + quote(f.Base)); err != nil {
		return nil, err
	}
	gone := map[string]bool{}
	writeErr := func() error {
		gz, _ := gzip.NewWriterLevel(in, gzip.BestSpeed)
		tw := tar.NewWriter(gz)
		for _, d := range folders {
			mode := int64(0o755)
			if l, ok := mine[d+"/"]; ok {
				mode = modeOf(l.info)
			}
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d + "/", Mode: mode}); err != nil {
				return err
			}
		}
		for _, n := range names {
			if err := add(tw, n, mine[n]); errors.Is(err, fs.ErrNotExist) {
				gone[n] = true
			} else if err != nil {
				return err
			}
		}
		return errors.Join(tw.Close(), gz.Close(), in.Close())
	}()
	if writeErr != nil {
		_ = in.Close()
	}
	if err := s.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("copy the workspace's files to the server: %w %s", err, strings.TrimSpace(said.String()))
	}
	return gone, writeErr
}

// modeOf: Windows has no modes. There a mounted file can be read, written and run by every user of a
// container, as with Docker Desktop; on the server nobody else gets through the workspace's folder.
func modeOf(info fs.FileInfo) int64 {
	if runtime.GOOS == "windows" {
		return 0o777
	}
	return int64(info.Mode().Perm())
}

func add(tw *tar.Writer, name string, l local) error {
	h := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: modeOf(l.info), Size: l.info.Size(), ModTime: l.info.ModTime().Truncate(1e9)}
	if l.link != "" {
		h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, l.link, 0
		return tw.WriteHeader(h)
	}
	file, err := os.Open(l.file)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	// A file that grows meanwhile is cut at the size told, one that shrinks is filled up; the next
	// copying sees that it changed.
	n, err := io.Copy(tw, io.LimitReader(file, h.Size))
	if err != nil {
		return err
	}
	_, err = io.CopyN(tw, zeros{}, h.Size-n)
	return err
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }

// Read is a small file of the workspace's folder there; false when there is none.
func (f *Place) Read(ctx context.Context, c *ssh.Client, name string) (string, bool, error) {
	out, err := (&Conn{Client: c}).run(ctx, "f="+quote(f.Base+"/"+name)+"\n[ -r \"$f\" ] && printf + && head -c 65536 \"$f\"\nexit 0\n")
	text, there := strings.CutPrefix(out, "+")
	return text, there, err
}

// FolderName is where the workspaces' copies are, in the home folder of the server's user.
const FolderName = "rihtim-workspaces"

// Delete removes the workspace's folder there. What containers wrote as another user stays, and is told.
func (f *Place) Delete(ctx context.Context, c *ssh.Client) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(f.Base, "/") || path.Clean(f.Base) != f.Base || path.Base(path.Dir(f.Base)) != FolderName {
		return fmt.Errorf("%s is not a workspace's folder on a server", f.Base)
	}
	out, err := (&Conn{Client: c}).run(ctx, "rm -rf -- "+quote(f.Base)+" 2>/dev/null\n[ -e "+quote(f.Base)+" ] && echo left\nexit 0\n")
	if err != nil {
		return err
	}
	if strings.Contains(out, "left") {
		return fmt.Errorf("some files that containers wrote are left on the server; this removes them there: sudo rm -r %s", quote(f.Base))
	}
	return nil
}
