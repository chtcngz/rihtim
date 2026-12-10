package host

import "testing"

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
