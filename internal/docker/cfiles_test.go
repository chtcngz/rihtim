package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseListing(t *testing.T) {
	out := strings.Join([]string{
		"41ed 4096 1700000000 .",
		"41ed 4096 1700000000 ..",
		"81a4 120 1700000100 nginx.conf",
		"41ed 4096 1700000200 conf.d",
		"a1ff 11 1700000300 current",
		"a1ff 9 1700000300 latest.log",
		"81ed 2048 1700000400 with spaces.sh",
		"21b6 0 1700000500 null",
		"4bed 4096 1700000600 Sticky",
		"L\tD\t/etc/nginx/conf.d\tcurrent",
		"L\t\tapp.log\tlatest.log",
		"garbage line",
		"",
	}, "\n")
	got := parseListing(out)
	var names []string
	for _, c := range got {
		names = append(names, c.Name)
	}
	if strings.Join(names, "|") != "conf.d|current|Sticky|latest.log|nginx.conf|null|with spaces.sh" {
		t.Fatalf("order %q", names)
	}
	by := map[string]CEntry{}
	for _, c := range got {
		by[c.Name] = c
	}
	if c := by["nginx.conf"]; c.Kind != "file" || c.Size != 120 || c.Mode != "-rw-r--r--" || c.MTime != 1700000100 {
		t.Errorf("file %+v", c)
	}
	if c := by["current"]; c.Kind != "link" || !c.LinkDir || c.Link != "/etc/nginx/conf.d" {
		t.Errorf("link to a folder %+v", c)
	}
	if c := by["latest.log"]; c.Kind != "link" || c.LinkDir || c.Link != "app.log" {
		t.Errorf("link to a file %+v", c)
	}
	if c := by["null"]; c.Kind != "other" || c.Mode != "crw-rw-rw-" {
		t.Errorf("device %+v", c)
	}
	if c := by["Sticky"]; c.Mode != "drwsr-xr-t" {
		t.Errorf("special bits %+v", c)
	}

	// Without stat: names and kinds.
	plain := parseListing("T d etc\nT f a b.txt\nT l x\nL\t\ta b.txt\tx\nT o fifo\n")
	if len(plain) != 4 || plain[0].Name != "etc" || plain[1].Name != "a b.txt" || plain[1].Kind != "file" || plain[2].Kind != "other" || plain[3].Link != "a b.txt" {
		t.Errorf("plain %+v", plain)
	}
}

func TestIsText(t *testing.T) {
	for in, want := range map[string]bool{
		"": true, "key: value\n": true, "ünïcödé ✓": true, "a\x00b": false, "\xff\xfe": false,
		// Cut in the middle of a rune: still text.
		"çok"[:2]: true,
	} {
		if got := isText([]byte(in)); got != want {
			t.Errorf("isText(%q) = %v", in, got)
		}
	}
}

func TestDemuxTo(t *testing.T) {
	var in bytes.Buffer
	for _, f := range []struct {
		kind byte
		text string
	}{{1, "out1 "}, {2, "err "}, {1, "out2"}, {1, strings.Repeat("x", 100)}} {
		h := make([]byte, 8)
		h[0] = f.kind
		binary.BigEndian.PutUint32(h[4:], uint32(len(f.text)))
		in.Write(h)
		in.WriteString(f.text)
	}
	var out, errs bytes.Buffer
	if err := demuxTo(&in, &out, &errs, 50); err != nil {
		t.Fatal(err)
	}
	// What would go past max is left out.
	if out.String() != "out1 out2" || errs.String() != "err " {
		t.Errorf("out %q err %q", out.String(), errs.String())
	}
}

func TestCPath(t *testing.T) {
	for in, want := range map[string]string{"": "/", "etc": "/etc", "/etc/../..": "/", " /var/log/ ": "/var/log", "a//b/./c": "/a/b/c"} {
		if got := CPath(in); got != want {
			t.Errorf("CPath(%q) = %q", in, got)
		}
	}
}

// fakeFS is a container's files as the engine's archive API gives them.
type fakeFS struct {
	mu    sync.Mutex
	files map[string]*fakeFile
}

type fakeFile struct {
	mode     fs.FileMode
	data     []byte
	uid, gid int
	link     string
}

func (f *fakeFS) statOf(p string) (pathStat, bool) {
	x := f.files[p]
	if x == nil {
		return pathStat{}, false
	}
	st := pathStat{Name: path.Base(p), Size: int64(len(x.data)), Mode: uint32(x.mode)}
	if x.link != "" {
		st.LinkTarget = x.link
		if !path.IsAbs(st.LinkTarget) {
			st.LinkTarget = path.Join(path.Dir(p), x.link)
		}
	}
	return st, true
}

func (f *fakeFS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/exec") {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "container c1 is not running"})
		return
	}
	if r.URL.Path == "/containers/c1/json" {
		_, _ = io.WriteString(w, `{"Name":"/c1","State":{"Running":false}}`)
		return
	}
	if r.URL.Path != "/containers/c1/archive" {
		http.NotFound(w, r)
		return
	}
	p := r.URL.Query().Get("path")
	switch r.Method {
	case http.MethodHead, http.MethodGet:
		st, ok := f.statOf(p)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		b, _ := json.Marshal(st)
		w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(b))
		if r.Method == http.MethodHead {
			return
		}
		tw := tar.NewWriter(w)
		base := path.Base(p)
		var names []string
		for name := range f.files {
			if name == p || strings.HasPrefix(name, strings.TrimSuffix(p, "/")+"/") {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			x := f.files[name]
			h := &tar.Header{Name: base + strings.TrimPrefix(name, p), Mode: int64(x.mode.Perm()), Uid: x.uid, Gid: x.gid, ModTime: time.Unix(1700000000, 0)}
			switch {
			case x.mode.IsDir():
				h.Typeflag, h.Name = tar.TypeDir, h.Name+"/"
			case x.mode&fs.ModeSymlink != 0:
				h.Typeflag, h.Linkname = tar.TypeSymlink, x.link
			default:
				h.Typeflag, h.Size = tar.TypeReg, int64(len(x.data))
			}
			_ = tw.WriteHeader(h)
			_, _ = tw.Write(x.data)
		}
		_ = tw.Close()
	case http.MethodPut:
		if x := f.files[p]; x == nil || !x.mode.IsDir() {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "Could not find the file " + p + " in container c1"})
			return
		}
		tr := tar.NewReader(r.Body)
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(tr)
			mode := fs.FileMode(h.Mode).Perm()
			if h.Typeflag == tar.TypeDir {
				mode |= fs.ModeDir
			}
			f.files[path.Join(p, h.Name)] = &fakeFile{mode: mode, data: data, uid: h.Uid, gid: h.Gid}
		}
	}
}

func fakeEngine(t *testing.T) *fakeFS {
	t.Helper()
	f := &fakeFS{files: map[string]*fakeFile{
		"/":                      {mode: fs.ModeDir | 0o755},
		"/etc":                   {mode: fs.ModeDir | 0o755},
		"/etc/app":               {mode: fs.ModeDir | 0o755},
		"/etc/app/app.yml":       {mode: 0o640, data: []byte("port: 8080\n"), uid: 1000, gid: 1000},
		"/etc/app/logo.png":      {mode: 0o644, data: []byte("\x89PNG\x00\x00")},
		"/etc/app/conf.d":        {mode: fs.ModeDir | 0o755},
		"/etc/app/conf.d/a.conf": {mode: 0o644, data: []byte("a")},
		"/etc/app/current.yml":   {mode: fs.ModeSymlink | 0o777, link: "app.yml"},
		"/etc/app/more":          {mode: fs.ModeSymlink | 0o777, link: "/etc/app/conf.d"},
		"/var":                   {mode: fs.ModeDir | 0o755},
		"/var/big.bin":           {mode: 0o644, data: bytes.Repeat([]byte("x"), 5000)},
	}}
	useEngine(t, f)
	return f
}

// useEngine makes h the engine this test's calls reach.
func useEngine(t *testing.T, h http.Handler) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	mgr := NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	c, err := mgr.Upsert(DockerContext{Name: "fake", Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Switch(c.ID); err != nil {
		t.Fatal(err)
	}
	old := DefaultManager()
	SetDefaultManager(mgr)
	t.Cleanup(func() { SetDefaultManager(old) })
}

func TestContainerFilesThroughTheArchive(t *testing.T) {
	f := fakeEngine(t)
	ctx := context.Background()

	// A stopped container: listed from the archive, only what is right in the folder.
	d, err := ListDir(ctx, "c1", "/etc/app/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range d.Entries {
		names = append(names, c.Name+":"+c.Kind)
	}
	if !d.NoShell || d.Path != "/etc/app" || strings.Join(names, " ") != "conf.d:dir more:link app.yml:file current.yml:link logo.png:file" {
		t.Fatalf("listed %+v", d)
	}
	for _, c := range d.Entries {
		if c.Name == "app.yml" && (c.Mode != "-rw-r-----" || c.Size != 11) {
			t.Errorf("app.yml %+v", c)
		}
		if c.Name == "more" && !c.LinkDir {
			t.Errorf("a link to a folder opens as one: %+v", c)
		}
	}
	if _, err := ListDir(ctx, "c1", "/etc/app/app.yml"); err == nil {
		t.Error("a file listed as a folder")
	}

	// Read through a link; binary and big ones are not shown.
	file, err := ReadFile(ctx, "c1", "/etc/app/current.yml", 1000)
	if err != nil || !file.Text || file.Content != "port: 8080\n" || file.Path != "/etc/app/app.yml" {
		t.Fatalf("read %+v %v", file, err)
	}
	if file, _ := ReadFile(ctx, "c1", "/etc/app/logo.png", 1000); file.Text || file.Content != "" {
		t.Errorf("binary %+v", file)
	}
	if file, _ := ReadFile(ctx, "c1", "/var/big.bin", 1000); !file.TooBig || file.Size != 5000 {
		t.Errorf("big %+v", file)
	}
	if _, err := ReadFile(ctx, "c1", "/nope", 1000); !errors.Is(err, errNoPath) {
		t.Errorf("missing: %v", err)
	}
	if _, err := ReadFile(ctx, "c2", "/etc/app/app.yml", 1000); err == nil || errors.Is(err, errNoPath) {
		t.Errorf("no such container: %v", err)
	}

	// Written through the link: the file keeps its mode and owner. A new one is root's.
	if err := WriteFile(ctx, "c1", "/etc/app/current.yml", []byte("port: 9090\n")); err != nil {
		t.Fatal(err)
	}
	if x := f.files["/etc/app/app.yml"]; string(x.data) != "port: 9090\n" || x.mode != 0o640 || x.uid != 1000 {
		t.Errorf("written %+v", x)
	}
	if x := f.files["/etc/app/current.yml"]; x.link != "app.yml" {
		t.Errorf("the link was replaced: %+v", x)
	}
	if err := WriteFile(ctx, "c1", "/etc/app/new.env", []byte("A=1\n")); err != nil {
		t.Fatal(err)
	}
	if x := f.files["/etc/app/new.env"]; x == nil || x.mode != 0o644 || x.uid != 0 {
		t.Errorf("new %+v", x)
	}
	if err := WriteFile(ctx, "c1", "/no/such/dir/x", []byte("x")); !errors.Is(err, errNoPath) {
		t.Errorf("into a missing folder: %v", err)
	}

	if err := MakeDir(ctx, "c1", "/etc/app/extra"); err != nil {
		t.Fatal(err)
	}
	if x := f.files["/etc/app/extra"]; x == nil || !x.mode.IsDir() {
		t.Errorf("made %+v", x)
	}
	if err := MakeDir(ctx, "c1", "/etc/app/extra"); err == nil {
		t.Error("made twice")
	}

	// Out: a file as it is, a folder as a tar.
	var b bytes.Buffer
	if dir, err := CopyOut(ctx, "c1", "/etc/app/app.yml", &b); err != nil || dir || b.String() != "port: 9090\n" {
		t.Errorf("out file %q %v %v", b.String(), dir, err)
	}
	b.Reset()
	dir, err := CopyOut(ctx, "c1", "/etc/app/more", &b)
	if err != nil || !dir {
		t.Fatalf("out folder %v %v", dir, err)
	}
	tr := tar.NewReader(&b)
	var inTar []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		inTar = append(inTar, h.Name)
	}
	if strings.Join(inTar, " ") != "conf.d/ conf.d/a.conf" {
		t.Errorf("tar %q", inTar)
	}

	// In: a file of this computer, with its mode.
	src := filepath.Join(t.TempDir(), "run.sh")
	if err := writeTestFile(src, "#!/bin/sh\n", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CopyIn(ctx, "c1", "/etc/app", src); err != nil {
		t.Fatal(err)
	}
	sourceInfo, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	if x := f.files["/etc/app/run.sh"]; x == nil || x.mode != sourceInfo.Mode().Perm() || string(x.data) != "#!/bin/sh\n" {
		t.Errorf("in %+v", x)
	}

	// Removing needs the container to run.
	if err := RemovePath(ctx, "c1", "/etc/app/new.env"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("remove: %v", err)
	}
	if err := RemovePath(ctx, "c1", "/.."); err == nil {
		t.Error("the root was removed")
	}
}

func writeTestFile(name, text string, mode fs.FileMode) error {
	if err := os.WriteFile(name, []byte(text), mode); err != nil {
		return err
	}
	return os.Chmod(name, mode)
}
