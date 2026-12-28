package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type ext4 struct {
	path     string
	reserved string // its file in /sys
	usual    int64  // what was in it at first
}

// ownDisk is the disk path is on. Of ext4 it is known how much is to be left alone, by everybody: beyond
// that a write says that there is no space, as on any disk.
func ownDisk(path string) Disk {
	d := &ext4{path: path}
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return d
	}
	major, minor := st.Dev>>8&0xfff, st.Dev&0xff|st.Dev>>12&0xfff00
	name, err := os.Readlink(fmt.Sprintf("/sys/dev/block/%d:%d", major, minor))
	if err != nil {
		return d
	}
	file := filepath.Join("/sys/fs/ext4", filepath.Base(name), "reserved_clusters")
	if b, err := os.ReadFile(file); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
			d.reserved = file
			d.usual = min(n, 4096) // an agent before this one may have changed it
		}
	}
	return d
}

func (d *ext4) Leave(free, file int64, runs bool) error {
	if d.reserved == "" {
		return nil
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(d.path, &st); err != nil {
		return err
	}
	size := int64(st.Bsize)
	left := int64(st.Bfree)
	keep := left - room(free, file, (int64(st.Blocks)-left)*size, runs)/size
	return os.WriteFile(d.reserved, []byte(strconv.FormatInt(max(keep, d.usual), 10)), 0o644)
}

// ReadOnly tries it: since Linux 6.15 a disk that was taken away after an error has no flag that says so.
func (d *ext4) ReadOnly() bool {
	f, err := os.OpenFile(filepath.Join(d.path, ".rihtim-writable"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		f.Close()
	}
	return errors.Is(err, syscall.EROFS)
}
