package snapshot

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/shirou/gopsutil/v4/disk"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
)

// A disk filled to the last byte stops more than the snapshot, Docker first of all.
const spare = 2 << 30

// freeOn is the room left where a folder is. Replaced in tests.
var freeOn = func(dir string) (int64, error) {
	u, err := disk.Usage(dir)
	if err != nil {
		return 0, err
	}
	return int64(u.Free), nil
}

// roomWriter writes a file and stops while there is still room on its disk.
type roomWriter struct {
	file    *os.File
	n, next int64
}

func (w *roomWriter) Write(p []byte) (int, error) {
	if w.n >= w.next {
		w.next = w.n + 128<<20
		dir := filepath.Dir(w.file.Name())
		if free, err := freeOn(dir); err == nil && free < spare {
			return 0, errors.New(i18n.F("Not enough room on the disk of %s: only %s are left", dir, docker.FormatBytes(free)))
		}
	}
	n, err := w.file.Write(p)
	w.n += int64(n)
	return n, err
}
