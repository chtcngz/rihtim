package ownengine

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

// The computer may go off between any two commands of a restore: what was there before comes back, and what
// was put there stays once it is there.
func TestSwap(t *testing.T) {
	for _, had := range []bool{true, false} {
		for cut := 0; cut < 12; cut++ {
			for again := 0; again < 8; again++ {
				dir := t.TempDir()
				in := func(s string) string {
					return strings.NewReplacer(dockerData, dir+"/docker", "/etc/docker", dir).Replace(s)
				}
				// The first n commands that change something are done, then the power goes.
				run := func(script string, n int) {
					cut := "n=0; go() { n=$((n+1)); [ $n -le " + strconv.Itoa(n) + " ] || exit 9; command \"$@\"; }; mv() { go mv \"$@\"; }; cp() { go cp \"$@\"; }; rm() { go rm \"$@\"; }; sync() { :; }; "
					_ = exec.Command("sh", "-c", cut+in(script)).Run()
				}
				put := func(path, text string) {
					_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o755)
					if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				put("docker/data", "old")
				put("docker.new/data", "new")
				put("daemon.json.new", "new")
				if had {
					put("daemon.json", "old")
				}
				run(swapIn, cut)
				got, _ := os.ReadFile(filepath.Join(dir, "docker/data"))
				if string(got) == "new" && cut > 6 { // done
					conf, _ := os.ReadFile(filepath.Join(dir, "daemon.json"))
					if string(conf) != "new" {
						t.Fatalf("daemon.json: %q", conf)
					}
				}
				run(swapBack, again)
				run(swapBack, 99)
				got, _ = os.ReadFile(filepath.Join(dir, "docker/data"))
				conf, err := os.ReadFile(filepath.Join(dir, "daemon.json"))
				if string(got) != "old" || had && string(conf) != "old" || !had && err == nil {
					t.Fatalf("had %v, cut at %d and %d: %q, daemon.json %q", had, cut, again, got, conf)
				}
				list, _ := os.ReadDir(dir)
				if want := map[bool]int{true: 2, false: 1}[had]; len(list) != want {
					t.Fatalf("had %v, cut at %d and %d, left: %v", had, cut, again, list)
				}
			}
		}
	}
}
