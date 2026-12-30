package ownengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// diskFolder is where WSL has the distribution's disk; where it has none, the folder the setup makes it in.
func diskFolder() string {
	usual := filepath.Join(Dir(), "disk")
	all, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Lxss`, registry.READ)
	if err != nil {
		return usual
	}
	defer all.Close()
	names, _ := all.ReadSubKeyNames(-1)
	for _, n := range names {
		k, err := registry.OpenKey(all, n, registry.READ)
		if err != nil {
			continue
		}
		name, _, _ := k.GetStringValue("DistributionName")
		base, _, _ := k.GetStringValue("BasePath")
		k.Close()
		if name == Distro && base != "" {
			return filepath.Clean(strings.TrimPrefix(base, `\\?\`))
		}
	}
	return usual
}

func (computer) Disk() string { return diskFolder() }

func (computer) User() string {
	name := strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*`, r) {
			return -1
		}
		return r
	}, os.Getenv("USERNAME"))
	if name = strings.Trim(name, " ."); name == "" {
		return "engine"
	}
	return name
}

func (computer) Others(ctx context.Context) error {
	if others := othersRun(ctx); len(others) > 0 {
		return &Problem{Code: WSLOthers, Text: "running in WSL: " + strings.Join(others, ", ")}
	}
	return nil
}

func (c computer) CloseWSL(ctx context.Context) error {
	_, _ = runWSL(ctx, nil, "--terminate", Distro)
	if err := c.Others(ctx); err != nil {
		return err
	}
	return endWSL(ctx)
}

// Private leaves the folder to this user, the administrators and Windows: what is made at the root of a
// drive can otherwise be read by everybody who signs in, and the disk has every database in it.
func (computer) Private(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(path, &sa); err != nil {
		return &os.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	return nil
}

// Drives are those the disk can go to: built in, and with a file system that takes files of any size.
func Drives() ([]Drive, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	here := diskFolder()
	var out []Drive
	for n := range 26 {
		if mask&(1<<n) == 0 {
			continue
		}
		root := string(rune('A'+n)) + `:\`
		p, err := windows.UTF16PtrFromString(root)
		if err != nil || windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		var flags uint32
		var fs [64]uint16
		if windows.GetVolumeInformation(p, nil, 0, nil, nil, &flags, &fs[0], uint32(len(fs))) != nil || flags&windows.FILE_READ_ONLY_VOLUME != 0 {
			continue // locked by BitLocker, say
		}
		if kind := windows.UTF16ToString(fs[:]); kind != "NTFS" && kind != "ReFS" {
			continue
		}
		var free uint64
		if windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
			continue
		}
		out = append(out, Drive{Root: root, Free: int64(free), Here: sameDrive(root, here)})
	}
	return out, nil
}

var (
	virtdisk            = windows.NewLazySystemDLL("virtdisk.dll")
	openVirtualDisk     = virtdisk.NewProc("OpenVirtualDisk")
	compactVirtualDisk  = virtdisk.NewProc("CompactVirtualDisk")
	virtualDiskProgress = virtdisk.NewProc("GetVirtualDiskOperationProgress")
)

// Compact is Windows' own, on a disk that is open nowhere. It needs no administrator: only what attaches
// a disk to Windows does.
func (computer) Compact(ctx context.Context, file string, tell func(done, total int64)) error {
	path, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	kind := struct {
		device uint32
		vendor windows.GUID
	}{3, windows.GUID{Data1: 0xec984aec, Data2: 0xa0f9, Data3: 0x47e9, Data4: [8]byte{0x90, 0x1f, 0x71, 0x41, 0x5a, 0x66, 0x34, 0x5b}}} // VHDX, Microsoft's
	const metaops = 0x00200000
	var disk windows.Handle
	if r, _, _ := openVirtualDisk.Call(uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(path)), metaops, 0, 0, uintptr(unsafe.Pointer(&disk))); r != 0 {
		return fmt.Errorf("the engine's disk could not be opened: %w", syscall.Errno(r))
	}
	defer windows.CloseHandle(disk)
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	under := &windows.Overlapped{HEvent: event}
	if r, _, _ := compactVirtualDisk.Call(uintptr(disk), 0, 0, uintptr(unsafe.Pointer(under))); r != 0 && syscall.Errno(r) != windows.ERROR_IO_PENDING {
		return fmt.Errorf("the engine's disk could not be made smaller: %w", syscall.Errno(r))
	}
	for {
		var p struct {
			status      uint32
			done, total uint64
		}
		if r, _, _ := virtualDiskProgress.Call(uintptr(disk), uintptr(unsafe.Pointer(under)), uintptr(unsafe.Pointer(&p))); r != 0 {
			return fmt.Errorf("the engine's disk could not be made smaller: %w", syscall.Errno(r))
		}
		switch e := syscall.Errno(p.status); {
		case e == 0:
			return nil
		case !errors.Is(e, windows.ERROR_IO_PENDING):
			return fmt.Errorf("the engine's disk could not be made smaller: %w", e)
		}
		tell(int64(p.done), int64(p.total))
		time.Sleep(200 * time.Millisecond)
	}
}
