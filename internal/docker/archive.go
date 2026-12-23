package docker

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Compression is how an archive of images is compressed.
type Compression string

const (
	Plain Compression = ""
	Gzip  Compression = "gzip" // every Docker loads it
	Zstd  Compression = "zstd" // smaller, quicker to open; docker load reads it from Docker 23.0 on
)

// CompressionFor is what a file's name says of its compression (.tar, .tar.gz, .tgz, .tar.zst,
// .tzst), else the one chosen: a file is never called what it is not.
func CompressionFor(path string, chosen Compression) Compression {
	name := strings.ToLower(path)
	for _, k := range []struct {
		ext string
		c   Compression
	}{{".tar", Plain}, {".gz", Gzip}, {".tgz", Gzip}, {".zst", Zstd}, {".tzst", Zstd}} {
		if strings.HasSuffix(name, k.ext) {
			return k.c
		}
	}
	return chosen
}

// compressor compresses what is written to it into w; it must be closed (w is left open).
func (c Compression) compressor(w io.Writer) (io.WriteCloser, error) {
	switch c {
	case Gzip:
		return gzip.NewWriter(w), nil
	case Zstd:
		return zstd.NewWriter(w, zstd.WithEncoderLevel(zstd.SpeedBetterCompression))
	}
	return plainWriter{w}, nil
}

type plainWriter struct{ io.Writer }

func (plainWriter) Close() error { return nil }

// OpenArchive reads an archive uncompressed. What it is compressed with is told by its first bytes,
// not by its name: gzip and zstd are opened here, so that an engine too old for zstd loads it too;
// anything else (a plain tar, or a kind only the engine knows) is handed on as it is.
func OpenArchive(r io.Reader) (io.ReadCloser, error) {
	b := bufio.NewReaderSize(r, 64<<10)
	head, err := b.Peek(4)
	if err != nil && err != io.EOF {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		return gzip.NewReader(b)
	case bytes.Equal(head, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		z, err := zstd.NewReader(b)
		if err != nil {
			return nil, err
		}
		return z.IOReadCloser(), nil
	}
	return io.NopCloser(b), nil
}
