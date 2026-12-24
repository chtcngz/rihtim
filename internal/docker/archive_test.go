package docker

import (
	"bytes"
	"io"
	"testing"
)

func TestCompressionFor(t *testing.T) {
	cases := []struct {
		path   string
		chosen Compression
		want   Compression
	}{
		{"shop.tar.gz", Zstd, Gzip},
		{"shop.TGZ", Plain, Gzip},
		{"shop.tar.zst", Gzip, Zstd},
		{"shop.tzst", Gzip, Zstd},
		{"shop.tar", Zstd, Plain},
		{"shop", Zstd, Zstd},
		{"shop.v1", Gzip, Gzip},
	}
	for _, c := range cases {
		if got := CompressionFor(c.path, c.chosen); got != c.want {
			t.Errorf("CompressionFor(%q, %q) = %q, want %q", c.path, c.chosen, got, c.want)
		}
	}
}

// packed is data compressed as told.
func packed(t *testing.T, as Compression, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := as.compressor(&b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The archive's first bytes say how it is compressed; half of a compressed one is an error, never a
// shorter archive.
func TestOpenArchive(t *testing.T) {
	data := bytes.Repeat([]byte("an image's layer "), 50000)
	for _, as := range []Compression{Plain, Gzip, Zstd} {
		b := packed(t, as, data)
		r, err := OpenArchive(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%q: %v", as, err)
		}
		if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%q: %d bytes, %v", as, len(got), err)
		}
		r.Close()
		if as == Plain {
			continue
		}
		if r, err = OpenArchive(bytes.NewReader(b[:len(b)/2])); err == nil {
			_, err = io.ReadAll(r)
			r.Close()
		}
		if err == nil {
			t.Errorf("%q: half of it passed for whole", as)
		}
	}
	for _, short := range []string{"", "ab"} {
		r, err := OpenArchive(bytes.NewReader([]byte(short)))
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(r); err != nil || string(b) != short {
			t.Errorf("%q read as %q, %v", short, b, err)
		}
	}
}
