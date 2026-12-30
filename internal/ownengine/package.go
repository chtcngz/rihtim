package ownengine

import (
	"archive/tar"
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The engine without internet: one file with all it is made of, released beside Rıhtım
// (tools/enginepackage), brought to the computer by hand and chosen in the window. What comes out of it
// goes where downloads go, and only if it is the very file a download would have to be; Alpine's
// packages are held to Alpine's own signature, by the distribution they are put into.

// StepPackage takes the files out of the package, in the place of StepDownload.
const StepPackage = "package"

// Codes of a package that is of no use.
const (
	BadPackage   = "package"         // another file, or a copy that is not whole
	OtherPackage = "package-version" // of another version of Rıhtım
)

// wslFile is Microsoft's own installer of WSL, for a Windows that has none and cannot download it.
var wslFile = File{"wsl.3.0.5.0.x64.msi", "https://github.com/microsoft/WSL/releases/download/3.0.5/wsl.3.0.5.0.x64.msi",
	367788032, "2313efc5873e3f8552f42e77f950fabd913c0289078fa89d2100f3421a525eaa"}

const (
	packageList = "package.json"
	alpineDir   = "alpine/"
	alpineTar   = "alpine.tar" // where a setup has Alpine's packages
	// AlpinePackages are what the engine needs of Alpine beside its root; tar is for a copy of the data.
	AlpinePackages = "iptables ip6tables ca-certificates tar"
)

var alpineName = regexp.MustCompile(`^(?:APKINDEX\.tar\.gz|[A-Za-z0-9][A-Za-z0-9._+-]*\.apk)$`)

type contents struct {
	Docker string            `json:"docker"`
	Files  map[string]string `json:"files"` // name to sum
}

// PackageName is the file this Rıhtım sets the engine up from.
func PackageName() string { return "rihtim-docker-engine-" + DockerVersion + "-windows-amd64.zip" }

func packaged() []File {
	return []File{rootFile, engineFile, cliFile, composeFile, buildxFile, wslFile}
}

// AlpineRoot is the file of Alpine's root in a folder Collect filled.
func AlpineRoot(dir string) string { return filepath.Join(dir, rootFile.Name) }

// Collect downloads what goes into the package to dir.
func Collect(ctx context.Context, client *http.Client, dir string, log io.Writer) error {
	for _, f := range packaged() {
		fmt.Fprintf(log, "%s (%d MB)\n", f.URL, f.Size>>20)
		var err error
		for range 3 {
			if err = f.fetch(ctx, client, dir, func(int64) {}); err == nil || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// WritePackage makes the package of the files in dir and of the folder with Alpine's packages.
func WritePackage(out io.Writer, dir, alpine string) error {
	list := contents{DockerVersion, map[string]string{}}
	for _, f := range packaged() {
		if !f.whole(filepath.Join(dir, f.Name)) {
			return fmt.Errorf("%s is not the file it should be", f.Name)
		}
		list.Files[f.Name] = f.Sum
	}
	z := zip.NewWriter(out)
	about, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	for name, text := range map[string][]byte{packageList: about, "README.txt": []byte(aboutPackage())} {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write(text)
		}
		if err != nil {
			return err
		}
	}
	add := func(name, from string) error {
		in, err := os.Open(from)
		if err != nil {
			return err
		}
		defer in.Close()
		method := zip.Store
		if strings.HasSuffix(name, ".exe") { // the others are compressed already
			method = zip.Deflate
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			return err
		}
		_, err = io.Copy(w, in)
		return err
	}
	for _, f := range packaged() {
		if err := add(f.Name, filepath.Join(dir, f.Name)); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(alpine)
	if err != nil {
		return err
	}
	index := false
	for _, e := range entries {
		if !alpineName.MatchString(e.Name()) {
			return fmt.Errorf("%s is no package of Alpine's", e.Name())
		}
		index = index || e.Name() == "APKINDEX.tar.gz"
		if err := add(alpineDir+e.Name(), filepath.Join(alpine, e.Name())); err != nil {
			return err
		}
	}
	if !index || len(entries) < 2 {
		return errors.New("Alpine's packages or their list are missing in " + alpine)
	}
	return z.Close()
}

func aboutPackage() string {
	text := "Rıhtım's own Docker engine, to be set up on a Windows without internet.\r\n\r\n" +
		"Do not unpack this file. In Rıhtım: Docker, \"Set up from a file\".\r\n" +
		"It belongs to the version of Rıhtım it was released with.\r\n\r\n" +
		"Each program in it is unchanged, as its makers publish it, under its own license:\r\n\r\n"
	for _, f := range packaged() {
		text += f.Name + "\r\n  " + f.URL + "\r\n"
	}
	return text + "alpine/\r\n  https://dl-cdn.alpinelinux.org/alpine/\r\n\r\n" +
		"Sources and licenses:\r\n" +
		"  Alpine Linux, BusyBox, iptables, tar (GPL and others): https://gitlab.alpinelinux.org/alpine/aports\r\n" +
		"  Docker Engine and command (Apache 2.0): https://github.com/moby/moby, https://github.com/docker/cli\r\n" +
		"  Docker Compose, Buildx (Apache 2.0): https://github.com/docker/compose, https://github.com/docker/buildx\r\n" +
		"  WSL (MIT) and its Linux kernel (GPL 2): https://github.com/microsoft/WSL, https://github.com/microsoft/WSL2-Linux-Kernel\r\n"
}

// unpack takes the files of list and Alpine's packages out of the package.
func (i *Installer) unpack(ctx context.Context, s *Step, list []File) error {
	name := filepath.Base(i.Package)
	damaged := func(err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p := diagnose(err.Error(), nil); p.Code == DiskFull {
			return p
		}
		return &Problem{Code: BadPackage, Text: fmt.Sprintf("%s could not be read, it may not have been copied whole: %v", name, err)}
	}
	i.say("%s", i.Package)
	z, err := zip.OpenReader(i.Package)
	if errors.Is(err, zip.ErrFormat) {
		return &Problem{Code: BadPackage, Text: fmt.Sprintf("%s is not a package of Rıhtım's Docker engine, or was not copied whole", name)}
	} else if err != nil {
		return damaged(err)
	}
	defer z.Close()
	in := map[string]*zip.File{}
	var alpine []*zip.File
	for _, f := range z.File {
		in[f.Name] = f
		if dir, base := path.Split(f.Name); dir == alpineDir && alpineName.MatchString(base) {
			alpine = append(alpine, f)
		}
	}
	var has contents
	if f := in[packageList]; f == nil {
		return &Problem{Code: BadPackage, Text: fmt.Sprintf("%s is not a package of Rıhtım's Docker engine, or was not copied whole", name)}
	} else if err := readJSON(f, &has); err != nil {
		return damaged(err)
	}
	for _, f := range list {
		if in[f.Name] == nil || has.Files[f.Name] != f.Sum {
			return &Problem{Code: OtherPackage, Text: fmt.Sprintf("%s is for another version of Rıhtım (it has Docker %s); this one needs %s", name, has.Docker, PackageName())}
		}
		s.Total += f.Size
	}
	if err := os.MkdirAll(i.cache(), 0o755); err != nil {
		return err
	}
	i.show()
	for _, f := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		i.say("%s (%d MB)", f.Name, f.Size>>20)
		r, err := in[f.Name].Open()
		if err != nil {
			return damaged(err)
		}
		err = f.keep(&untilDone{ctx, r}, i.cache(), i.adding(s))
		r.Close()
		if err != nil {
			return damaged(err)
		}
	}
	if err := i.alpine(alpine); err != nil {
		return damaged(err)
	}
	return nil
}

func readJSON(f *zip.File, into any) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	return json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(into)
}

type untilDone struct {
	ctx context.Context
	r   io.Reader
}

func (u *untilDone) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(p)
}

// alpine puts Alpine's packages down as one archive: plain files alone, so that it can be unpacked in
// the distribution before anybody looked at what is in them.
func (i *Installer) alpine(list []*zip.File) error {
	to := filepath.Join(i.cache(), alpineTar)
	out, err := os.Create(to + ".part")
	if err != nil {
		return err
	}
	defer os.Remove(to + ".part")
	w := tar.NewWriter(out)
	for _, f := range list {
		if err := func() error {
			r, err := f.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			if err := w.WriteHeader(&tar.Header{Name: path.Base(f.Name), Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(f.UncompressedSize64)}); err != nil {
				return err
			}
			_, err = io.Copy(w, r)
			return err
		}(); err != nil {
			out.Close()
			return err
		}
	}
	if err := errors.Join(w.Close(), out.Close()); err != nil {
		return err
	}
	return os.Rename(to+".part", to)
}

// add has Alpine's packages in the distribution where the test there finds them missing: from the
// package where there is one, else from Alpine. Of a package apk takes only what Alpine signed.
func (i *Installer) add(ctx context.Context, there string) error {
	in, err := os.Open(filepath.Join(i.cache(), alpineTar))
	if err != nil {
		i.say("apk add %s", AlpinePackages)
		return i.Computer.ByWindows(ctx, "sh", "-c", there+" || apk add --no-cache "+AlpinePackages)
	}
	defer in.Close()
	i.say("apk add --no-network %s", AlpinePackages)
	const d = "/tmp/rihtim-alpine"
	_, err = i.inside(ctx, in, "set -e; rm -rf "+d+"; mkdir -p "+d+"/x86_64; tar -xf - -C "+d+"/x86_64; { "+there+"; } || "+AddOffline(d)+"; rm -rf "+d)
	return err
}

// AddOffline is the command that adds them from a folder with x86_64/APKINDEX.tar.gz in it.
func AddOffline(dir string) string {
	return "apk add --no-network --no-cache --repositories-file /dev/null -X " + dir + " " + AlpinePackages
}

// fromPackage is the step that takes the place of a download.
func (i *Installer) fromPackage(list func(context.Context) []File) step {
	return step{StepPackage, func(ctx context.Context, s *Step) error { return i.unpack(ctx, s, list(ctx)) }}
}

func (i *Installer) needed(ctx context.Context) []File {
	i.imported = i.there(ctx)
	list := i.wanted()
	if !i.goodWSL(ctx) {
		list = slices.Insert(list, 0, wslFile)
	}
	return list
}

// Windows' codes of an installation that is done, and of one that waits for a restart.
const rebootRequired = 3010

// installWSL is what is run as administrator to put Microsoft's installer in: the file is copied to
// where only an administrator changes it, and looked at there.
func installWSL(msi, sum string) string {
	quote := func(s string) string {
		return "'" + strings.NewReplacer("'", "''", "’", "’’", "‘", "‘‘").Replace(s) + "'"
	}
	return "$ErrorActionPreference='Stop'; try { " +
		"$sys=$env:SystemRoot+'\\System32\\'; $m=$env:SystemRoot+'\\Temp\\rihtim-wsl-'+[guid]::NewGuid()+'.msi'; " +
		"Copy-Item -LiteralPath " + quote(msi) + " -Destination $m; " +
		"if ((Get-FileHash -LiteralPath $m -Algorithm SHA256).Hash -ne " + quote(sum) + ") { Remove-Item -LiteralPath $m; exit 2001 }; " +
		"$a=(Start-Process ($sys+'msiexec.exe') -ArgumentList '/i',$m,'/qn','/norestart' -Wait -PassThru).ExitCode; " +
		"Remove-Item -LiteralPath $m -ErrorAction SilentlyContinue; if ($a -ne 0 -and $a -ne 3010) { exit $a }; " +
		"$b=(Start-Process ($sys+'dism.exe') -ArgumentList '/online','/enable-feature','/featurename:VirtualMachinePlatform','/all','/norestart','/quiet' -WindowStyle Hidden -Wait -PassThru).ExitCode; " +
		"if ($b -ne 0 -and $b -ne 3010) { exit $b }; if ($a -eq 3010 -or $b -eq 3010) { exit 3010 }; exit 0 } catch { exit 2002 }"
}
