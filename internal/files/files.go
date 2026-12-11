// Package files tells which files of a folder have contents to copy.
package files

import (
	"io/fs"
	"os"
)

const special = fs.ModeNamedPipe | fs.ModeSocket | fs.ModeDevice | fs.ModeCharDevice

// Copyable tells whether the file at path, as a walk reports it (mode: Lstat's), has contents to
// copy: a regular file; a link to one; or a file Windows keeps as a reparse point, which Go reports
// as irregular: every OneDrive file (Files On-Demand) is one, and reading it fetches it if it is
// only in the cloud. Not a folder, a pipe, a socket or a device.
func Copyable(path string, mode fs.FileMode) bool {
	if mode.IsRegular() {
		return true
	}
	if mode&(special|fs.ModeDir) != 0 {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Mode()&special == 0
}

// Special tells a pipe, a socket or a device: nothing to copy.
func Special(mode fs.FileMode) bool {
	return mode&special != 0
}
