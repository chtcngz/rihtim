package ownengine

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// What Docker's layers are made of comes back from a copy as it was: whiteouts, attributes, links, owners.
func TestPack(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("makes device files: only as root")
	}
	dir := t.TempDir()
	sh := func(in io.Reader, script string) []byte {
		t.Helper()
		c := exec.Command("sh", "-c", script)
		var out, said bytes.Buffer
		c.Stdin, c.Stdout, c.Stderr = in, &out, &said
		if err := c.Run(); err != nil {
			t.Fatalf("%s: %v %s", script, err, said.String())
		}
		return out.Bytes()
	}
	sh(nil, "cd "+dir+"; mkdir -p l/d; echo x >l/f; ln l/f l/hard; ln -s /nowhere l/sym; mknod l/gone c 0 0; mkfifo l/pipe; chown 1000:33 l/f; chmod 4755 l/f; truncate -s 200M l/sparse; touch -d 2001-02-03 l/f; echo of-old >.hidden")
	const attr, value = "user.overlay.opaque", "y"
	if err := unix.Setxattr(filepath.Join(dir, "l/d"), attr, []byte(value), 0); err != nil {
		t.Skip("no attributes on this disk: ", err)
	}
	list := func() string {
		return string(sh(nil, "cd "+dir+`; find . -mindepth 1 ! -name . -printf '%p %y %m %U:%G %n %l %s\n' | sort; stat -c '%Y %t:%T' l/f l/gone`))
	}
	before := list()
	data := sh(nil, pack(dir))
	if len(data) > 1<<20 {
		t.Errorf("the hole of a file is written out: %d bytes", len(data))
	}
	sh(nil, "cd "+dir+"; rm -rf l .hidden; mkdir new; echo y >new/file")
	sh(bytes.NewReader(data), unpack(dir))
	if after := list(); after != before {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
	got := make([]byte, 8)
	n, err := unix.Getxattr(filepath.Join(dir, "l/d"), attr, got)
	if err != nil || string(got[:n]) != value {
		t.Errorf("%q %v", got, err)
	}
}
