package agent

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

type ext4 struct {
	path     string
	reserved string // its file in /sys
	usual    int64  // what was in it at first
	ofRoot   int64  // blocks only root may take, on top of those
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
			d.usual = min(n, 4096) // an agent before this one may have changed it
			// The twentieth part of the disk ext4 keeps for root is more than many computers have free: what is
			// kept here comes on top of it for everybody else, Postgres for one.
			_ = forAll(path)
			if d.ofRoot, err = ofRoot("/dev/" + filepath.Base(name)); err == nil {
				d.reserved = file
			}
		}
	}
	return d
}

// forAll has ext4 keep nothing for root, on Linux 6.18 and later.
var forAll = func(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const (
		tune     = 0x40e8662e // EXT4_IOC_SET_TUNE_SB_PARAM
		reserved = 0x20       // EXT4_TUNE_FL_RESERVED_BLOCKS
	)
	// struct ext4_tune_sb_params: what to set, and all of it 0.
	var p [232]byte
	binary.NativeEndian.PutUint32(p[:], reserved)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), tune, uintptr(unsafe.Pointer(&p))); e != 0 {
		return e
	}
	return nil
}

// ofRoot reads from an ext4's superblock how many blocks are kept for root.
func ofRoot(dev string) (int64, error) {
	f, err := os.Open(dev)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var sb [1024]byte
	if _, err := f.ReadAt(sb[:], 1024); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint16(sb[0x38:]) != 0xef53 {
		return 0, errors.ErrUnsupported
	}
	return int64(binary.LittleEndian.Uint32(sb[8:])) | int64(binary.LittleEndian.Uint32(sb[0x154:]))<<32, nil
}

// Leave goes by those who are not root: where something is kept for root, root can take that too.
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
	keep := left - room(free, file, (int64(st.Blocks)-left)*size, runs)/size - d.ofRoot
	return os.WriteFile(d.reserved, []byte(strconv.FormatInt(max(keep, d.usual), 10)), 0o644)
}

func (d *ext4) Used() int64 {
	var st syscall.Statfs_t
	if d.reserved == "" || syscall.Statfs(d.path, &st) != nil {
		return 0
	}
	return (int64(st.Blocks) - int64(st.Bfree)) * int64(st.Bsize)
}

// ReadOnly tries it: since Linux 6.15 a disk that was taken away after an error has no flag that says so.
func (d *ext4) ReadOnly() bool {
	f, err := os.OpenFile(filepath.Join(d.path, ".rihtim-writable"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		f.Close()
	}
	return errors.Is(err, syscall.EROFS)
}
