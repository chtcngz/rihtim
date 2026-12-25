package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// drive is a file on a drive with a given room.
type drive struct {
	data []byte
	room int
}

var errFull = errors.New("no space left on device")

func (d *drive) WriteAt(p []byte, off int64) (int, error) {
	n := 0
	for ; n < len(p); n++ {
		i := int(off) + n
		if i >= d.room {
			return n, errFull
		}
		if i == len(d.data) {
			d.data = append(d.data, p[n])
		} else {
			d.data[i] = p[n]
		}
	}
	return n, nil
}

func (d *drive) Truncate(size int64) error { d.data = d.data[:size]; return nil }
func (d *drive) Sync() error               { return nil }

func TestOverwriteOnAFullDrive(t *testing.T) {
	old := "project: shop\n"
	cases := map[string]struct {
		data string
		room int
		full bool
	}{
		"longer, no room":     {old + strings.Repeat("x", 100), 40, true},
		"longer, no byte":     {old + "x", len(old), true},
		"longer, room":        {"a: b\n" + strings.Repeat("x", 100), 200, false},
		"same size, no room":  {strings.ToUpper(old), len(old), false},
		"shorter, no room":    {"a: b\n", len(old), false},
		"emptied, no room":    {"", len(old), false},
		"written for nothing": {old, len(old), false},
	}
	for name, c := range cases {
		d := &drive{data: []byte(old), room: c.room}
		err := overwrite(d, []byte(old), []byte(c.data))
		want := c.data
		if c.full {
			want = old
		}
		if errors.Is(err, errFull) != c.full || string(d.data) != want {
			t.Errorf("%s: err %v, the file has %q, want %q", name, err, d.data, want)
		}
	}
}

func TestOverwriteKeepsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.yml")
	if err := Overwrite(path, []byte("one two"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"1", "a much longer text than before", ""} {
		if err := Overwrite(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != text {
			t.Errorf("read %q, want %q", got, text)
		}
	}
	// The same file: a container that mounted it by itself still sees it.
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
		t.Errorf("another file, or another mode: %v, %v", after, err)
	}
	if err := Overwrite(filepath.Join(t.TempDir(), "none", "a.yml"), nil, 0o644); err == nil {
		t.Error("written into a folder that is not there")
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	for _, text := range []string{"first", "2"} {
		if err := Replace(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != text {
			t.Errorf("read %q, want %q", got, text)
		}
	}
	// A folder is in its place: it fails, and no half-written file stays beside it.
	if err := os.MkdirAll(filepath.Join(dir, "folder", "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Replace(filepath.Join(dir, "folder"), []byte("x"), 0o600); err == nil {
		t.Error("a folder was replaced")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("left behind: %v", entries)
	}
}
