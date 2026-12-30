package ownengine

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newPackage makes one of the files of the bench, on a computer whose downloads all fail afterwards.
func newPackage(t *testing.T, b *bench) string {
	t.Helper()
	msi := []byte("microsoft's installer")
	was := wslFile
	t.Cleanup(func() { wslFile = was })
	sum := sha256.Sum256(msi)
	wslFile.URL, wslFile.Size, wslFile.Sum = strings.Replace(rootFile.URL, rootFile.Name, wslFile.Name, 1), int64(len(msi)), hex.EncodeToString(sum[:])
	b.served[wslFile.Name] = msi
	dir, alpine := t.TempDir(), t.TempDir()
	if err := Collect(t.Context(), b.Client, dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"APKINDEX.tar.gz", "iptables-1.8.13-r0.apk"} {
		if err := os.WriteFile(filepath.Join(alpine, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), PackageName())
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WritePackage(out, dir, alpine); err != nil {
		t.Fatal(err)
	}
	out.Close()
	clear(b.served)
	b.asked = 0
	return path
}

func TestSetupFromAPackage(t *testing.T) {
	b := newBench(t)
	b.Package = newPackage(t, b)
	b.shut = http.StatusForbidden
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err, b.log.String())
	}
	if got := b.states(); got != strings.Replace(allDone, "wsl:done download:done", "package:done wsl:done", 1) {
		t.Error(got)
	}
	calls := strings.Join(b.pc.calls, ",")
	if b.asked+b.heads != 0 || strings.Contains(calls, "by windows") || strings.Contains(calls, "admin") {
		t.Error("the internet or an administrator was asked", b.asked, calls)
	}
	for path, want := range map[string]string{filepath.Join(b.bin(), "docker.exe"): "cli", filepath.Join(b.Plugins, "docker-compose.exe"): "compose"} {
		if data, _ := os.ReadFile(path); string(data) != want {
			t.Errorf("%s: %q", path, data)
		}
	}
	if s := b.shown[len(b.shown)-1].Steps[1]; s.Total == 0 || s.Done != s.Total {
		t.Errorf("%+v", s)
	}
}

// WSL comes out of the package too; after the restart nobody has to give the file again.
func TestSetupFromAPackageWithoutWSL(t *testing.T) {
	b := newBench(t)
	b.Package = newPackage(t, b)
	b.pc.version, b.pc.restart = "", true
	problem(t, b.Run(t.Context()), NeedsRestart)
	if calls := strings.Join(b.pc.calls, ","); !strings.Contains(calls, "admin msi") || strings.Contains(calls, "admin --") {
		t.Error(calls)
	}
	b.Package = ""
	b.pc.booted, b.pc.restart = time.Now().Add(time.Second), false
	if err := b.Run(t.Context()); err != nil {
		t.Fatal(err, b.log.String())
	}
	if b.asked+b.heads != 0 || strings.Count(strings.Join(b.pc.calls, ","), "admin") != 1 {
		t.Error(b.asked, b.pc.calls)
	}
}

func TestPackageOfNoUse(t *testing.T) {
	b := newBench(t)
	good := newPackage(t, b)
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	is := func(name string, data []byte, code string) {
		t.Helper()
		b.Package = filepath.Join(t.TempDir(), "x.zip")
		if err := os.WriteFile(b.Package, data, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log(name)
		problem(t, b.Run(t.Context()), code)
		if len(b.pc.distros) != 0 {
			t.Error("something was set up of it")
		}
	}
	is("cut short", data[:len(data)/2], BadPackage)
	var other bytes.Buffer
	zip.NewWriter(&other).Close()
	is("another zip", other.Bytes(), BadPackage)
	// A byte changed on the way: compose is stored packed, the installer as it is.
	at := bytes.Index(data, b.contentOf(t, good, rootFile.Name))
	torn := bytes.Clone(data)
	torn[at+5] ^= 1
	is("changed", torn, BadPackage)
	was := engineFile.Sum
	engineFile.Sum = strings.Repeat("0", 64)
	is("of another Rıhtım", data, OtherPackage)
	engineFile.Sum = was
	b.Package = filepath.Join(t.TempDir(), "gone.zip")
	problem(t, b.Run(t.Context()), BadPackage)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.Package = good
	if err := b.unpack(ctx, &Step{}, []File{rootFile}); err != context.Canceled {
		t.Error(err)
	}
}

func (b *bench) contentOf(t *testing.T, path, name string) []byte {
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	r, err := z.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(r)
	return data
}

// What is unpacked in the distribution is plain files of Alpine's names, whatever the package has.
func TestPackageGivesAlpinePlainFilesOnly(t *testing.T) {
	b := newBench(t)
	path := newPackage(t, b)
	in, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	b.Package = filepath.Join(t.TempDir(), "x.zip")
	out, _ := os.Create(b.Package)
	w := zip.NewWriter(out)
	for _, f := range in.File {
		if err := w.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	in.Close()
	for _, name := range []string{"alpine/../../etc/passwd", "alpine/x/y.apk", "alpine/-rf.apk", "alpine/evil.sh"} {
		f, _ := w.Create(name)
		io.WriteString(f, "x")
	}
	w.Close()
	out.Close()
	if err := b.unpack(t.Context(), &Step{}, []File{rootFile}); err != nil {
		t.Fatal(err)
	}
	a, err := os.Open(filepath.Join(b.cache(), alpineTar))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var names []string
	for r := tar.NewReader(a); ; {
		h, err := r.Next()
		if err != nil {
			break
		}
		if h.Typeflag != tar.TypeReg {
			t.Errorf("%+v", h)
		}
		names = append(names, h.Name)
	}
	if got := strings.Join(names, " "); got != "APKINDEX.tar.gz iptables-1.8.13-r0.apk" {
		t.Error(got)
	}
}

func TestWritePackageRefuses(t *testing.T) {
	b := newBench(t)
	newPackage(t, b)
	if err := WritePackage(io.Discard, t.TempDir(), t.TempDir()); err == nil {
		t.Error("made without its files")
	}
}

// The person's folder may have any name, and nothing in it ends the quotes.
func TestInstallWSLCommand(t *testing.T) {
	got := installWSL(`C:\Users\O'Şeyd\wsl.msi`, "abc")
	if !strings.Contains(got, `-LiteralPath 'C:\Users\O''Şeyd\wsl.msi' `) || !strings.Contains(got, "-ne 'abc'") || strings.Contains(got, `"`) {
		t.Error(got)
	}
}

func TestUpdateFromAPackage(t *testing.T) {
	for _, v := range []struct{ from, to string }{{"29.10.1", "29.10.2"}, {"28.5.2", "29.10.2"}} {
		b, e := newUpdate(t, v.from, v.to)
		b.Package = newPackage(t, b)
		if err := b.Update(t.Context()); err != nil {
			t.Fatal(v, err, b.log.String())
		}
		if got := b.states(); !strings.HasPrefix(got, "package:done computer:done place:done ") {
			t.Error(got)
		}
		major := v.from[:2] != v.to[:2]
		if offline := strings.Contains(strings.Join(e.scripts, "\n"), "--no-network"); offline != major || strings.Contains(strings.Join(b.pc.calls, ","), "by windows") {
			t.Error(v, e.scripts, b.pc.calls)
		}
		if b.asked != 0 {
			t.Error("something was downloaded")
		}
	}
}
