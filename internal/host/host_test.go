package host

import (
	"slices"
	"testing"

	"github.com/shirou/gopsutil/v4/disk"
)

func TestMarkDockerData(t *testing.T) {
	disks := []Disk{{Mount: "/"}, {Mount: "/var"}, {Mount: "/var/lib/docker2"}}
	MarkDockerData(disks, "/var/lib/docker")
	if disks[0].DockerData || !disks[1].DockerData || disks[2].DockerData {
		t.Fatalf("want /var marked only: %+v", disks)
	}
	if disks[1].DockerRoot != "/var/lib/docker" {
		t.Fatalf("root: %q", disks[1].DockerRoot)
	}
	win := []Disk{{Mount: "C:"}, {Mount: "D:"}}
	if got := mountOf(`D:\docker\data`, win); got != "D:" {
		t.Fatalf("windows mount: %q", got)
	}
	MarkDockerData(win, "")
	if win[0].DockerData || win[1].DockerData {
		t.Fatal("empty root marks nothing")
	}
}

// What macOS 15 lists on a Mac with one disk, a .dmg open and a USB drive in it.
func TestMacDrives(t *testing.T) {
	var got []string
	for _, p := range []disk.PartitionStat{
		{Mountpoint: "/", Fstype: "apfs", Opts: []string{"ro"}},
		{Mountpoint: "/dev", Fstype: "devfs"},
		{Mountpoint: "/System/Volumes/VM", Fstype: "apfs", Opts: []string{"rw"}},
		{Mountpoint: "/System/Volumes/Data", Fstype: "apfs", Opts: []string{"rw"}},
		{Mountpoint: "/System/Library/AssetsV2/com_apple_MobileAsset_PKITrustStore/x.asset/.AssetData", Fstype: "apfs", Opts: []string{"ro"}},
		{Mountpoint: "/Volumes/Rihtim", Fstype: "hfs", Opts: []string{"ro"}},
		{Mountpoint: "/Volumes/USB", Fstype: "exfat", Opts: []string{"rw"}},
	} {
		if !skipFS("darwin", p) {
			got = append(got, p.Mountpoint)
		}
	}
	if want := []string{"/", "/Volumes/USB"}; !slices.Equal(got, want) {
		t.Errorf("drives: %q, want %q", got, want)
	}
	// Docker Desktop's image, in the user's folder, is on the drive that is called the system's.
	if on := mountOf("/Users/ann/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw", []Disk{{Mount: "/"}, {Mount: "/Volumes/USB"}}); on != systemMount("darwin") {
		t.Errorf("Docker's image is on %q, the system on %q", on, systemMount("darwin"))
	}
}

// A read-only drive elsewhere stays listed.
func TestLinuxDrives(t *testing.T) {
	for mount, skip := range map[string]bool{"/": false, "/mnt/ro": false, "/snap/core/1": true, "/boot/efi": true} {
		if got := skipFS("linux", disk.PartitionStat{Mountpoint: mount, Fstype: "ext4", Opts: []string{"ro"}}); got != skip {
			t.Errorf("%s: skipped %v, want %v", mount, got, skip)
		}
	}
}
