package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPlan(t *testing.T) {
	old, now := stamp{1, 100}, stamp{2, 200}
	file := func(s stamp) local { return local{info: fakeInfo{s}} }
	mine := map[string]local{
		"new": file(now), "same": file(now), "edited": file(now), "theirs": file(old), "both": file(now),
		"told": file(now), "db/data": file(now), "dir/": file(now),
	}
	was := sent{
		Files: map[string]stamp{"edited": old, "theirs": old, "both": old, "told": old, "gone": old, "gone-changed": old, "db/x": old},
		Kept:  map[string]stamp{"told": now},
	}
	other := stamp{9, 900}
	theirs := map[string]stamp{"same": now, "edited": old, "theirs": other, "both": other, "told": other, "gone": old, "gone-changed": other}
	send, drop, kept := plan(mine, was, theirs, []string{"db/"})
	if !slices.Equal(send, []string{"edited", "new"}) || !slices.Equal(drop, []string{"gone"}) || !slices.Equal(kept, []string{"both"}) {
		t.Errorf("send %v, drop %v, kept %v", send, drop, kept)
	}
}

type fakeInfo struct{ s stamp }

func (f fakeInfo) Name() string       { return "" }
func (f fakeInfo) Size() int64        { return f.s.Size }
func (f fakeInfo) Mode() os.FileMode  { return 0o644 }
func (f fakeInfo) ModTime() time.Time { return time.Unix(f.s.Time, 0) }
func (f fakeInfo) IsDir() bool        { return false }
func (f fakeInfo) Sys() any           { return nil }

// Against a real server and its real tar and find.
func TestE2ECopy(t *testing.T) {
	c, _ := realServer(t, "")
	ctx := context.Background()
	src, base := t.TempDir(), filepath.Join(t.TempDir(), "it's here", "ws")
	write := func(name, data string, at int64) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, time.Unix(at, 0), time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(base, name))
		if err != nil {
			return "?"
		}
		return string(b)
	}
	odd := "şehir 'a' $b\nc.txt"
	write(filepath.Join(src, "app", "conf.yml"), "one", 1000)
	write(filepath.Join(src, "app", odd), "odd", 1000)
	write(filepath.Join(src, "single.conf"), "s1", 1000)
	if err := os.Symlink("conf.yml", filepath.Join(src, "app", "link")); err != nil {
		t.Fatal(err)
	}
	f := &Place{Base: base, Note: filepath.Join(t.TempDir(), "note.json")}
	items := []Item{
		{Local: filepath.Join(src, "app"), Remote: "workspace/app"},
		{Local: filepath.Join(src, "single.conf"), Remote: "workspace/single.conf"},
		{Local: filepath.Join(src, "missing"), Remote: "workspace/missing"},
		{Local: filepath.Join(src, "seen"), Remote: "workspace/seen", Back: true},
	}
	copyNow := func(files int, kept ...string) {
		t.Helper()
		r, err := f.Copy(ctx, c.Client, items)
		if err != nil {
			t.Fatal(err)
		}
		if r.Files != files || !slices.Equal(r.Kept, kept) {
			t.Fatalf("%+v, want %d files, kept %v", r, files, kept)
		}
		if changed, err := f.Changed(items); err != nil || changed {
			t.Fatalf("still changed: %v %v", changed, err)
		}
	}
	if changed, err := f.Changed(items); err != nil || !changed {
		t.Fatal(changed, err)
	}
	copyNow(4)
	if read("workspace/app/link") != "one" || read("workspace/app/"+odd) != "odd" || read("workspace/single.conf") != "s1" {
		t.Fatal("not all there")
	}
	for _, d := range []string{"missing", "seen"} {
		if i, err := os.Stat(filepath.Join(base, "workspace", d)); err != nil || !i.IsDir() {
			t.Fatal(d, err)
		}
	}
	if i, _ := os.Stat(base); i.Mode().Perm() != 0o700 {
		t.Errorf("others may look in: %v", i.Mode())
	}
	copyNow(0)

	// The same file stays, so a container that mounts it alone sees the new text.
	before, _ := os.Stat(filepath.Join(base, "workspace/single.conf"))
	write(filepath.Join(src, "single.conf"), "s2 longer", 2000)
	copyNow(1)
	after, _ := os.Stat(filepath.Join(base, "workspace/single.conf"))
	if !os.SameFile(before, after) || read("workspace/single.conf") != "s2 longer" {
		t.Fatal("another file, or old text")
	}

	// A container wrote there: neither a new version nor a deletion here touches it.
	write(filepath.Join(base, "workspace/app/conf.yml"), "container's", 3000)
	write(filepath.Join(base, "workspace/app/made-there"), "data", 3000)
	copyNow(0)
	write(filepath.Join(src, "app", "conf.yml"), "two", 4000)
	copyNow(0, "workspace/app/conf.yml")
	copyNow(0) // told once
	if err := os.Remove(filepath.Join(src, "app", "conf.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "app", odd)); err != nil {
		t.Fatal(err)
	}
	copyNow(0)
	if read("workspace/app/conf.yml") != "container's" || read("workspace/app/made-there") != "data" || read("workspace/app/"+odd) != "?" {
		t.Fatal(read("workspace/app/conf.yml"), read("workspace/app/made-there"), read("workspace/app/"+odd))
	}
}
