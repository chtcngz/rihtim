package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Overwrite writes data over the file at path, or makes it with perm. A write that fails leaves the
// file as it was: on a drive with no room left, os.WriteFile empties the file first and loses it. The
// file stays the same one (no rename): a container that has it mounted by itself goes on seeing it.
func Overwrite(path string, data []byte, perm fs.FileMode) error {
	old, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(path, data, perm); err != nil {
			if _, statErr := os.Lstat(path); statErr == nil {
				os.Remove(path)
			}
			return err
		}
		return nil
	}
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	err = overwrite(f, old, data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// file is what overwrite needs of an *os.File.
type file interface {
	WriteAt(p []byte, off int64) (int, error)
	Truncate(size int64) error
	Sync() error
}

// overwrite takes the room for a longer text first, past the end of the old one, which is whole until
// that has succeeded; the rest is written where the old text already has its room.
func overwrite(f file, old, data []byte) error {
	if len(data) > len(old) {
		_, err := f.WriteAt(data[len(old):], int64(len(old)))
		if err == nil {
			err = f.Sync()
		}
		if err != nil {
			_ = f.Truncate(int64(len(old)))
			return err
		}
	}
	if _, err := f.WriteAt(data[:min(len(old), len(data))], 0); err != nil {
		_, _ = f.WriteAt(old, 0)
		_ = f.Truncate(int64(len(old)))
		return err
	}
	if len(data) < len(old) {
		return f.Truncate(int64(len(data)))
	}
	return nil
}

// Replace puts a new file with data in the place of the one at path, whole or not at all: a reader, a
// full drive or the program ended midway never leaves half of it. For the files Rıhtım keeps for itself.
func Replace(path string, data []byte, perm fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync() // else a power cut can leave the new name with nothing in it
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// Windows refuses while another program (an antivirus, a second reader) has the old file open.
	for try := 0; ; try++ {
		if err = os.Rename(tmp, path); err == nil || try == 5 {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}
