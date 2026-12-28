// Package host reads this computer's own resources: CPU, memory, disks, network, the busiest
// processes, and where Docker keeps its disk image (which grows on the host's drive and does not
// shrink by itself).
package host

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	hostinfo "github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

type Info struct {
	Name     string `json:"name"`
	OS       string `json:"os"`
	Platform string `json:"platform"`
	Uptime   uint64 `json:"uptime"`
	CPUModel string `json:"cpuModel"`
	Cores    int    `json:"cores"`
	Threads  int    `json:"threads"`
}

type Disk struct {
	Mount  string  `json:"mount"`
	FS     string  `json:"fs"`
	Total  uint64  `json:"total"`
	Used   uint64  `json:"used"`
	Free   uint64  `json:"free"`
	Usage  float64 `json:"usage"`
	System bool    `json:"system"`
	// DockerData: the engine keeps its images, containers and volumes on this drive (a Linux
	// engine's data root, such as /var/lib/docker); DockerRoot is that directory.
	DockerData bool   `json:"dockerData"`
	DockerRoot string `json:"dockerRoot"`
}

type Process struct {
	PID    int32   `json:"pid"`
	Name   string  `json:"name"`
	Memory uint64  `json:"memory"`
	CPU    float64 `json:"cpu"`
}

// DockerImage is a disk image Docker Desktop keeps on the host (WSL's vhdx on Windows, the VM's
// raw file on macOS).
type DockerImage struct {
	Path string `json:"path"`
	Size uint64 `json:"size"`
	// The drive it is on.
	Mount string `json:"mount"`
}

type Snapshot struct {
	Info      Info          `json:"info"`
	CPU       float64       `json:"cpu"`
	PerCore   []float64     `json:"perCore"`
	MemTotal  uint64        `json:"memTotal"`
	MemUsed   uint64        `json:"memUsed"`
	SwapTotal uint64        `json:"swapTotal"`
	SwapUsed  uint64        `json:"swapUsed"`
	Disks     []Disk        `json:"disks"`
	NetRx     float64       `json:"netRx"` // bytes per second, since the last snapshot
	NetTx     float64       `json:"netTx"`
	Processes []Process     `json:"processes"`
	Docker    []DockerImage `json:"docker"`
}

var (
	mu       sync.Mutex
	info     *Info
	lastNet  [2]uint64
	lastAt   time.Time
	lastProc = map[int32]procTimes{}
)

type procTimes struct {
	total float64
	at    time.Time
}

// Take reads the computer's state. CPU is measured over a short interval; network and process CPU
// rates over the time since the previous call.
func Take(ctx context.Context, processes bool) (Snapshot, error) {
	var s Snapshot
	s.Info = getInfo(ctx)
	if per, err := cpu.PercentWithContext(ctx, 400*time.Millisecond, true); err == nil {
		s.PerCore = per
		var sum float64
		for _, p := range per {
			sum += p
		}
		if len(per) > 0 {
			s.CPU = sum / float64(len(per))
		}
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		s.MemTotal, s.MemUsed = vm.Total, vm.Total-vm.Available
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		s.SwapTotal, s.SwapUsed = sw.Total, sw.Used
	}
	s.Disks = Disks(ctx)
	now := time.Now()
	if io, err := net.IOCountersWithContext(ctx, false); err == nil && len(io) > 0 {
		mu.Lock()
		if !lastAt.IsZero() {
			dt := now.Sub(lastAt).Seconds()
			if dt > 0 && io[0].BytesRecv >= lastNet[0] && io[0].BytesSent >= lastNet[1] {
				s.NetRx = float64(io[0].BytesRecv-lastNet[0]) / dt
				s.NetTx = float64(io[0].BytesSent-lastNet[1]) / dt
			}
		}
		lastNet, lastAt = [2]uint64{io[0].BytesRecv, io[0].BytesSent}, now
		mu.Unlock()
	}
	if processes {
		s.Processes = topProcesses(ctx, now, 10)
	}
	s.Docker = DockerImages(s.Disks)
	return s, nil
}

func getInfo(ctx context.Context) Info {
	mu.Lock()
	defer mu.Unlock()
	if info != nil {
		i := *info
		if up, err := hostinfo.UptimeWithContext(ctx); err == nil {
			i.Uptime = up
		}
		return i
	}
	var i Info
	if h, err := hostinfo.InfoWithContext(ctx); err == nil {
		i.Name, i.OS, i.Uptime = h.Hostname, h.OS, h.Uptime
		i.Platform = strings.TrimSpace(h.Platform + " " + h.PlatformVersion)
	}
	if c, err := cpu.InfoWithContext(ctx); err == nil && len(c) > 0 {
		i.CPUModel = strings.TrimSpace(c[0].ModelName)
	}
	i.Cores, _ = cpu.CountsWithContext(ctx, false)
	i.Threads, _ = cpu.CountsWithContext(ctx, true)
	info = &i
	return i
}

// Disks are the computer's fixed drives (Windows) or real file systems (elsewhere).
func Disks(ctx context.Context) []Disk {
	parts, err := disk.PartitionsWithContext(ctx, false)
	if err != nil {
		return nil
	}
	system := systemMount(runtime.GOOS)
	seen := map[string]bool{}
	var out []Disk
	for _, p := range parts {
		if seen[p.Mountpoint] || skipFS(runtime.GOOS, p) {
			continue
		}
		seen[p.Mountpoint] = true
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil || u.Total == 0 {
			continue
		}
		out = append(out, Disk{
			Mount: p.Mountpoint, FS: p.Fstype, Total: u.Total, Used: u.Used, Free: u.Free, Usage: u.UsedPercent,
			System: strings.EqualFold(p.Mountpoint, system),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].System != out[j].System {
			return out[i].System
		}
		return out[i].Mount < out[j].Mount
	})
	return out
}

func skipFS(goos string, p disk.PartitionStat) bool {
	switch goos {
	case "windows":
		return p.Fstype == "" || strings.Contains(strings.ToLower(strings.Join(p.Opts, ",")), "cdrom")
	case "darwin":
		// Beside the disk itself macOS lists the parts it is made of, which all tell the same free space, and its
		// own small images. Those, like a mounted .dmg, are read-only and always full.
		if p.Mountpoint != "/" && (strings.HasPrefix(p.Mountpoint, "/System/") || slices.Contains(p.Opts, "ro")) {
			return true
		}
	}
	switch p.Fstype {
	case "tmpfs", "devtmpfs", "overlay", "squashfs", "proc", "sysfs", "autofs", "devfs", "nullfs":
		return true
	}
	return strings.HasPrefix(p.Mountpoint, "/snap/") || strings.HasPrefix(p.Mountpoint, "/boot")
}

func systemMount(goos string) string {
	if goos == "windows" {
		if d := os.Getenv("SystemDrive"); d != "" {
			return d
		}
		return "C:"
	}
	return "/"
}

// topProcesses are the processes using the most memory, with their CPU since the last call.
func topProcesses(ctx context.Context, now time.Time, n int) []Process {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil
	}
	type cand struct {
		p   *process.Process
		rss uint64
	}
	var cands []cand
	for _, p := range procs {
		m, err := p.MemoryInfoWithContext(ctx)
		if err != nil || m == nil {
			continue
		}
		cands = append(cands, cand{p, m.RSS})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].rss > cands[j].rss })
	if len(cands) > n {
		cands = cands[:n]
	}
	threads := float64(runtime.NumCPU())
	mu.Lock()
	defer mu.Unlock()
	next := map[int32]procTimes{}
	var out []Process
	for _, c := range cands {
		name, _ := c.p.NameWithContext(ctx)
		pr := Process{PID: c.p.Pid, Name: name, Memory: c.rss}
		if t, err := c.p.TimesWithContext(ctx); err == nil {
			total := t.User + t.System
			if prev, ok := lastProc[c.p.Pid]; ok {
				if dt := now.Sub(prev.at).Seconds(); dt > 0 && total >= prev.total {
					pr.CPU = (total - prev.total) / dt / threads * 100
				}
			}
			next[c.p.Pid] = procTimes{total, now}
		}
		out = append(out, pr)
	}
	lastProc = next
	return out
}

// DockerImages are Docker Desktop's disk images on this computer, with the drive each is on.
func DockerImages(disks []Disk) []DockerImage {
	var candidates []string
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		candidates = []string{
			filepath.Join(local, "Docker", "wsl", "disk", "docker_data.vhdx"),
			filepath.Join(local, "Docker", "wsl", "data", "ext4.vhdx"),
			filepath.Join(local, "Docker", "wsl", "main", "ext4.vhdx"),
		}
	case "darwin":
		candidates = []string{
			filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms", "0", "data", "Docker.raw"),
		}
	default:
		candidates = []string{filepath.Join(home, ".docker", "desktop", "vms", "0", "data", "Docker.raw")}
	}
	var out []DockerImage
	for _, p := range candidates {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			continue
		}
		out = append(out, DockerImage{Path: p, Size: uint64(st.Size()), Mount: mountOf(p, disks)})
	}
	return out
}

// MarkDockerData marks the drive holding the engine's data root, when that is a directory of this
// computer (a Linux engine on it; Docker Desktop keeps it in its own disk image instead).
func MarkDockerData(disks []Disk, root string) {
	if root == "" {
		return
	}
	m := mountOf(root, disks)
	for i := range disks {
		if disks[i].Mount == m {
			disks[i].DockerData, disks[i].DockerRoot = true, root
		}
	}
}

func mountOf(path string, disks []Disk) string {
	best := ""
	for _, d := range disks {
		m := strings.ToLower(d.Mount)
		p := strings.ToLower(path)
		within := p == m || strings.HasPrefix(p, strings.TrimSuffix(m, "/")+"/") || strings.HasPrefix(p, strings.TrimSuffix(m, `\`)+`\`) || m == "/"
		if within && len(d.Mount) > len(best) {
			best = d.Mount
		}
	}
	return best
}
