package snapshot

import (
	"archive/tar"
	"bytes"
	"testing"
	"time"
)

type entry struct {
	tar.Header
	body string
}

func tarOf(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		e.Size = int64(len(e.body))
		if err := w.WriteHeader(&e.Header); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &b
}

func reg(name, body string, mode int64) entry {
	return entry{tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: mode}, body}
}

func link(name, to string, kind byte) entry {
	return entry{tar.Header{Name: name, Typeflag: kind, Linkname: to}, ""}
}

func TestTreeIdentity(t *testing.T) {
	id := func(entries ...entry) string {
		t.Helper()
		got, err := readTree(tarOf(t, entries...))
		if err != nil {
			t.Fatal(err)
		}
		return got.ID
	}
	late := reg("./b", "2", 0o644)
	late.ModTime = time.Unix(1e9, 0)
	base := id(reg("./a", "1", 0o644), reg("./b", "2", 0o644))
	if got := id(late, reg("a", "1", 0o644)); got != base {
		t.Error("the order and the times count")
	}
	// Which of a file's names comes with the contents depends on the folder's order on disk.
	if id(reg("a", "1", 0o644), link("b", "a", tar.TypeLink)) != id(reg("b", "1", 0o644), link("a", "b", tar.TypeLink)) {
		t.Error("a file of two names differs with the order")
	}
	for name, other := range map[string]string{
		"contents":    id(reg("a", "1", 0o644), reg("b", "3", 0o644)),
		"mode":        id(reg("a", "1", 0o600), reg("b", "2", 0o644)),
		"name":        id(reg("a", "1", 0o644), reg("c", "2", 0o644)),
		"one missing": id(reg("a", "1", 0o644)),
		"swapped":     id(reg("a", "2", 0o644), reg("b", "1", 0o644)),
		"linked":      id(reg("a", "1", 0o644), link("b", "a", tar.TypeLink)),
	} {
		if other == base {
			t.Errorf("%s: not told apart", name)
		}
	}
	if id(link("a", "x", tar.TypeSymlink)) == id(link("a", "y", tar.TypeSymlink)) {
		t.Error("where a symbolic link points does not count")
	}
}

func TestTreeRefuses(t *testing.T) {
	whole := tarOf(t, reg("a", "some contents", 0o644)).Bytes()
	for name, b := range map[string]*bytes.Buffer{
		"outside":   tarOf(t, reg("../a", "1", 0o644)),
		"absolute":  tarOf(t, reg("/a", "1", 0o644)),
		"empty":     tarOf(t),
		"cut short": bytes.NewBuffer(whole[:515]),
		"lost link": tarOf(t, link("a", "b", tar.TypeLink)),
	} {
		if _, err := readTree(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
