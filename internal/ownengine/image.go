package ownengine

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const agentPath = "usr/local/bin/rihtim-agent"

// Files of the distribution. Windows' programs and its PATH are not brought into it, and it has no
// shortcut in the Start menu: it is not one to work in.
var distroFiles = map[string]string{
	"etc/wsl.conf": "[automount]\nenabled=true\nmountFsTab=false\noptions=metadata\n[interop]\nenabled=false\nappendWindowsPath=false\n" +
		"[network]\nhostname=rihtim-engine\n[user]\ndefault=root\n",
	"etc/wsl-distribution.conf": "[shortcut]\nenabled=false\n[windowsterminal]\nenabled=false\n",
	// A container's log does not grow without end.
	"etc/docker/daemon.json": "{\n  \"log-driver\": \"json-file\",\n  \"log-opts\": { \"max-size\": \"10m\", \"max-file\": \"3\" }\n}\n",
}

// buildDistro writes the distribution WSL is given: Alpine's root, Docker's engine and the agent.
func buildDistro(out io.Writer, root, engine io.Reader, agent []byte, now time.Time) error {
	w := tar.NewWriter(out)
	put := func(name string, mode int64, data []byte) error {
		if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(data)), ModTime: now}); err != nil {
			return err
		}
		_, err := w.Write(data)
		return err
	}
	if err := untar(root, func(h *tar.Header, r io.Reader) error {
		if _, ours := distroFiles[path.Clean(h.Name)]; ours {
			return nil
		}
		if err := w.WriteHeader(h); err != nil {
			return err
		}
		_, err := io.Copy(w, r)
		return err
	}); err != nil {
		return err
	}
	if err := untar(engine, func(h *tar.Header, r io.Reader) error {
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		h.Name, h.Uid, h.Gid, h.Uname, h.Gname = "usr/local/bin/"+path.Base(h.Name), 0, 0, "", ""
		if err := w.WriteHeader(h); err != nil {
			return err
		}
		_, err := io.Copy(w, r)
		return err
	}); err != nil {
		return err
	}
	if err := w.WriteHeader(&tar.Header{Name: "etc/docker/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: now}); err != nil {
		return err
	}
	for _, name := range []string{"etc/wsl.conf", "etc/wsl-distribution.conf", "etc/docker/daemon.json"} {
		if err := put(name, 0o644, []byte(distroFiles[name])); err != nil {
			return err
		}
	}
	if err := put(agentPath, 0o755, agent); err != nil {
		return err
	}
	return w.Close()
}

func untar(in io.Reader, each func(*tar.Header, io.Reader) error) error {
	z, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	r := tar.NewReader(z)
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := each(h, r); err != nil {
			return err
		}
	}
}

// unzip takes the one file name of an archive.
func unzip(archive, name, to string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if path.Base(strings.ReplaceAll(f.Name, `\`, "/")) != name {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		defer in.Close()
		return place(in, to)
	}
	return errors.New(name + " is not in " + filepath.Base(archive))
}

// place writes a program whole or not at all. One that runs is put aside: Windows lets it be renamed,
// not written over.
func place(in io.Reader, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	part := to + ".new"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		os.Remove(part)
		return err
	}
	old := to + ".old"
	_ = os.Remove(old)
	if err := os.Rename(part, to); err == nil {
		return nil
	}
	if err := os.Rename(to, old); err != nil {
		os.Remove(part)
		return err
	}
	if err := os.Rename(part, to); err != nil {
		return errors.Join(err, os.Rename(old, to))
	}
	_ = os.Remove(old)
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	return place(in, to)
}
