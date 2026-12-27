// Package docker reads and manages the whole Docker engine, beyond any one workspace: its
// containers, images, volumes, networks, disk use and live resource use. It drives the docker CLI
// (as the rest of rihtim does), reading its JSON output.
package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/run"
)

func output(ctx context.Context, args ...string) (string, error) {
	return run.Output(ctx, "", "docker", args...)
}

// jsonLines decodes the one-object-per-line output of docker's --format '{{json .}}'.
func jsonLines[T any](text string) ([]T, error) {
	var out []T
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var v T
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return nil, fmt.Errorf("docker's output: %w", err)
		}
		out = append(out, v)
	}
	return out, sc.Err()
}

// --- the engine ----------------------------------------------------------------------------------

type Info struct {
	// The engine's own, kept as long as its data folder is: tells two engines apart.
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	OS            string   `json:"os"`
	OSType        string   `json:"osType"`
	Kernel        string   `json:"kernel"`
	Arch          string   `json:"arch"`
	RootDir       string   `json:"rootDir"`
	Driver        string   `json:"driver"`
	CPUs          int      `json:"cpus"`
	Memory        int64    `json:"memory"`
	Containers    int      `json:"containers"`
	Running       int      `json:"running"`
	Paused        int      `json:"paused"`
	Stopped       int      `json:"stopped"`
	Images        int      `json:"images"`
	Warnings      []string `json:"warnings"`
	LoggingDriver string   `json:"loggingDriver,omitempty"`
	Rootless      bool     `json:"rootless,omitempty"` // containers' addresses: in a namespace of their own
	ContextID     string   `json:"contextId,omitempty"`
	ContextName   string   `json:"contextName,omitempty"`
	ContextHost   string   `json:"contextHost,omitempty"`
	ContextEnv    string   `json:"contextEnv,omitempty"`
}

func GetInfo(ctx context.Context) (Info, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if info, err := cl.InfoAPI(ctx); err == nil {
			return info, nil
		} else if !cliFallback(cl, err) {
			return Info{}, err
		}
	}
	out, err := output(ctx, "info", "--format", "{{json .}}")
	if err != nil {
		return Info{}, err
	}
	var raw struct {
		Name              string
		ServerVersion     string
		OperatingSystem   string
		OSType            string
		KernelVersion     string
		Architecture      string
		ID                string
		DockerRootDir     string
		Driver            string
		NCPU              int
		MemTotal          int64
		Containers        int
		ContainersRunning int
		ContainersPaused  int
		ContainersStopped int
		Images            int
		Warnings          []string
		LoggingDriver     string
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return Info{}, fmt.Errorf("docker info: %w", err)
	}
	act := DefaultManager().Active()
	return Info{
		ID: raw.ID, Name: raw.Name, Version: raw.ServerVersion, OS: raw.OperatingSystem, OSType: raw.OSType,
		Kernel: raw.KernelVersion, Arch: raw.Architecture, RootDir: raw.DockerRootDir, Driver: raw.Driver,
		CPUs: raw.NCPU, Memory: raw.MemTotal, Containers: raw.Containers, Running: raw.ContainersRunning,
		Paused: raw.ContainersPaused, Stopped: raw.ContainersStopped, Images: raw.Images, Warnings: raw.Warnings,
		LoggingDriver: raw.LoggingDriver,
		ContextID:     act.ID, ContextName: act.Name, ContextHost: act.Host, ContextEnv: act.Environment,
	}, nil
}

// Usage is one line of docker system df: images, containers, local volumes or the build cache.
type Usage struct {
	Type        string `json:"type"`
	Count       int    `json:"count"`
	Active      int    `json:"active"`
	Size        int64  `json:"size"`
	Reclaimable int64  `json:"reclaimable"`
}

func DiskUsage(ctx context.Context) ([]Usage, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if usage, _, err := cl.DiskUsageAPI(ctx); err == nil {
			return usage, nil
		} else if !cliFallback(cl, err) {
			return nil, err
		}
	}
	out, err := output(ctx, "system", "df", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	rows, err := jsonLines[struct{ Type, TotalCount, Active, Size, Reclaimable string }](out)
	if err != nil {
		return nil, err
	}
	var usage []Usage
	for _, r := range rows {
		usage = append(usage, Usage{
			Type: r.Type, Count: atoi(r.TotalCount), Active: atoi(r.Active),
			Size: ParseSize(r.Size), Reclaimable: ParseSize(r.Reclaimable),
		})
	}
	return usage, nil
}

// --- containers ----------------------------------------------------------------------------------

type Container struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Image        string            `json:"image"`
	ImageID      string            `json:"imageId,omitempty"` // the image it runs: another than its tag's now when the tag was pulled again
	Command      string            `json:"command"`
	State        string            `json:"state"`
	Status       string            `json:"status"`
	Created      string            `json:"created"`
	Ports        []Port            `json:"ports"`
	Networks     []string          `json:"networks"`
	IPs          []string          `json:"-"` // on Docker's networks; see DomainTable
	Mounts       []string          `json:"mounts"`
	Project      string            `json:"project"`
	Service      string            `json:"service"`
	Labels       map[string]string `json:"labels"`
	Health       string            `json:"health,omitempty"`
	RestartCount int               `json:"restartCount,omitempty"`
	OOMKilled    bool              `json:"oomKilled,omitempty"`
	ExitCode     int               `json:"exitCode,omitempty"`
	Serves       bool              `json:"serves,omitempty"` // a server: ended with 0 it was stopped, not done
	CrashLoop    bool              `json:"crashLoop,omitempty"`
	SizeRw       int64             `json:"sizeRw,omitempty"`
	SizeRootFs   int64             `json:"sizeRootFs,omitempty"`
	LogSize      int64             `json:"logSize,omitempty"`
	// The service explorer that opens it (postgres, redis, kafka; "": none): internal/explorer.
	ExplorerType string `json:"explorerType,omitempty"`
}

// HoldsPorts tells whether the container keeps its published ports: a paused one does too.
func (c Container) HoldsPorts() bool {
	return c.State == "running" || c.State == "restarting" || c.State == "paused"
}

// Port is one published port: HostPort on the host reaches Private in the container.
type Port struct {
	Host     string `json:"host"`
	Public   int    `json:"public"`
	Private  int    `json:"private"`
	Protocol string `json:"protocol"`
}

func Containers(ctx context.Context) ([]Container, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if list, err := cl.ContainersAPI(ctx, false); err == nil {
			sortContainers(list)
			return list, nil
		} else if !cliFallback(cl, err) {
			return nil, err
		}
	}
	out, err := output(ctx, "ps", "-a", "--no-trunc", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	rows, err := jsonLines[struct{ ID, Names, Image, Command, State, Status, CreatedAt, Ports, Networks, Mounts, Labels string }](out)
	if err != nil {
		return nil, err
	}
	list := make([]Container, 0, len(rows))
	for _, r := range rows {
		labels := parseLabels(r.Labels)
		if isInternal(labels) {
			continue
		}
		list = append(list, Container{
			ID: r.ID, Name: strings.Split(r.Names, ",")[0], Image: r.Image, Command: strings.Trim(r.Command, `"`),
			State: r.State, Status: r.Status, Created: r.CreatedAt, Ports: parsePorts(r.Ports),
			Networks: splitList(r.Networks), Mounts: splitList(r.Mounts),
			Project: projectOf(labels), Service: labels["com.docker.compose.service"], Labels: labels,
			Health: parseHealthFromStatus(r.Status),
		})
		list[len(list)-1].ExplorerType = detectExplorer(list[len(list)-1])
	}
	sortContainers(list)
	return list, nil
}

// StandinLabel holds the compose project of a stand-in (internal/generate/switch.sh): the container
// that has a switched service's names and ports while the service runs on the developer's machine.
const StandinLabel = "rihtim.standin.project"

// projectOf is the compose project a container belongs to. Compose itself does not know a stand-in:
// it would take it for an orphan.
func projectOf(labels map[string]string) string {
	if p := labels["com.docker.compose.project"]; p != "" {
		return p
	}
	return labels[StandinLabel]
}

func sortContainers(list []Container) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Project != list[j].Project {
			return list[i].Project < list[j].Project
		}
		return list[i].Name < list[j].Name
	})
}

// Stat is a running container's resource use at one moment.
type Stat struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CPU        float64 `json:"cpu"`
	Memory     int64   `json:"memory"`
	MemLimit   int64   `json:"memLimit"`
	MemPercent float64 `json:"memPercent"`
	NetRx      int64   `json:"netRx"`
	NetTx      int64   `json:"netTx"`
	BlockRead  int64   `json:"blockRead"`
	BlockWrite int64   `json:"blockWrite"`
	PIDs       int     `json:"pids"`
}

// ContainerAction is start, stop, restart, pause, unpause, kill or remove (forced: a running one too).
func ContainerAction(ctx context.Context, action, id string) error {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if err := cl.ContainerActionAPI(ctx, action, id); err == nil {
			return nil
		} else if !cliFallback(cl, err) {
			return err
		}
	}
	var args []string
	switch action {
	case "start", "stop", "restart", "pause", "unpause", "kill":
		args = []string{action, id}
	case "remove":
		args = []string{"rm", "-f", "-v", id}
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	_, err := output(ctx, args...)
	return err
}

// Logs are a container's last lines, with their timestamps.
func Logs(ctx context.Context, id string, tail int) (string, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if out, err := cl.ContainerLogsAPI(ctx, id, tail); err == nil {
			return out, nil
		} else if !cliFallback(cl, err) {
			return "", err
		}
	}
	cmd := run.Command(ctx, "docker", "logs", "--timestamps", "--tail", strconv.Itoa(tail), id)
	var b strings.Builder
	cmd.Stdout = &b
	cmd.Stderr = &b
	if err := cmd.Run(); err != nil && b.Len() == 0 {
		return "", run.Error("docker", []string{"logs", id}, err, "")
	}
	return b.String(), nil
}

// Inspect is docker inspect's JSON of a container, image, volume or network.
func Inspect(ctx context.Context, kind, id string) (string, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if out, err := cl.InspectAPI(ctx, kind, id); err == nil {
			return out, nil
		} else if !cliFallback(cl, err) {
			return "", err
		}
	}
	switch kind {
	case "container", "image", "volume", "network":
	default:
		return "", fmt.Errorf("unknown kind %q", kind)
	}
	return output(ctx, kind, "inspect", id)
}

// --- images, volumes and the build cache -------------------------------------------------------

type Image struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Created    string `json:"created"`
	Since      string `json:"since"`
	Size       int64  `json:"size"`
	Unique     int64  `json:"unique"`
	Shared     int64  `json:"shared"`
	Containers int    `json:"containers"`
	Dangling   bool   `json:"dangling"`
	// Tags are all its names where it has several; Repository and Tag are the first.
	Tags []string `json:"tags,omitempty"`
	// Digests are the names by digest (repo@sha256:…): all an image pulled that way has.
	Digests []string `json:"digests,omitempty"`
}

type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	Size       int64  `json:"size"`
	Links      int    `json:"links"`
	Anonymous  bool   `json:"anonymous"`
	Project    string `json:"project"`
}

type BuildCache struct {
	Count       int   `json:"count"`
	Size        int64 `json:"size"`
	Reclaimable int64 `json:"reclaimable"`
	InUse       int   `json:"inUse"`
}

// Objects are the engine's images, volumes and build cache with their sizes. docker system df -v
// measures every volume: a few seconds on a busy engine.
type Objects struct {
	Images     []Image    `json:"images"`
	Volumes    []Volume   `json:"volumes"`
	BuildCache BuildCache `json:"buildCache"`
}

// GetObjects lists the engine's images and volumes; with none, the lists are empty and not nil (null
// for the screens, which count them).
func GetObjects(ctx context.Context) (Objects, error) {
	o, err := getObjects(ctx)
	if o.Images == nil {
		o.Images = []Image{}
	}
	if o.Volumes == nil {
		o.Volumes = []Volume{}
	}
	return o, err
}

func getObjects(ctx context.Context) (Objects, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if _, obj, err := cl.DiskUsageAPI(ctx); err == nil {
			sort.SliceStable(obj.Images, func(i, j int) bool { return obj.Images[i].Size > obj.Images[j].Size })
			sort.SliceStable(obj.Volumes, func(i, j int) bool { return obj.Volumes[i].Size > obj.Volumes[j].Size })
			return obj, nil
		} else if !cliFallback(cl, err) {
			return Objects{}, err
		}
	}
	out, err := output(ctx, "system", "df", "-v", "--format", "{{json .}}")
	if err != nil {
		return Objects{}, err
	}
	var raw struct {
		Images []struct {
			ID, Repository, Tag, CreatedAt, CreatedSince, Size, UniqueSize, SharedSize, Containers string
		}
		Volumes []struct {
			Name, Driver, Mountpoint, Size, Links, Labels string
		}
		BuildCache []struct {
			Size, InUse, Shared string
		}
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return Objects{}, fmt.Errorf("docker system df: %w", err)
	}
	var o Objects
	for _, r := range raw.Images {
		o.Images = append(o.Images, Image{
			ID: r.ID, Repository: r.Repository, Tag: r.Tag, Created: r.CreatedAt, Since: r.CreatedSince,
			Size: ParseSize(r.Size), Unique: ParseSize(r.UniqueSize), Shared: ParseSize(r.SharedSize),
			Containers: atoi(r.Containers), Dangling: r.Repository == "<none>" && r.Tag == "<none>",
		})
	}
	sort.SliceStable(o.Images, func(i, j int) bool { return o.Images[i].Size > o.Images[j].Size })
	for _, r := range raw.Volumes {
		labels := parseLabels(r.Labels)
		_, anonymous := labels["com.docker.volume.anonymous"]
		o.Volumes = append(o.Volumes, Volume{
			Name: r.Name, Driver: r.Driver, Mountpoint: r.Mountpoint, Size: ParseSize(r.Size), Links: atoi(r.Links),
			Anonymous: anonymous || len(r.Name) == 64 && isHex(r.Name), Project: labels["com.docker.compose.project"],
		})
	}
	sort.SliceStable(o.Volumes, func(i, j int) bool { return o.Volumes[i].Size > o.Volumes[j].Size })
	for _, r := range raw.BuildCache {
		size := ParseSize(r.Size)
		o.BuildCache.Count++
		o.BuildCache.Size += size
		if r.InUse == "true" {
			o.BuildCache.InUse++
		} else if r.Shared != "true" {
			o.BuildCache.Reclaimable += size
		}
	}
	return o, nil
}

// RemoveImage removes an image by its ID or reference; forced, it untags one that other tags or
// stopped containers still use.
func RemoveImage(ctx context.Context, ref string, force bool) error {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if err := cl.RemoveImageAPI(ctx, ref, force); err == nil {
			return nil
		} else if !cliFallback(cl, err) {
			return err
		}
	}
	args := []string{"image", "rm"}
	if force {
		args = append(args, "-f")
	}
	_, err := output(ctx, append(args, ref)...)
	return err
}

// ProjectVolumes are the volumes docker compose made for a compose project (by its label).
func ProjectVolumes(ctx context.Context, project string) ([]string, error) {
	out, err := output(ctx, "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+project)
	if err != nil {
		return nil, err
	}
	names := strings.Fields(out)
	sort.Strings(names)
	return names, nil
}

func RemoveVolume(ctx context.Context, name string) error {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if err := cl.RemoveVolumeAPI(ctx, name); err == nil {
			return nil
		} else if !cliFallback(cl, err) {
			return err
		}
	}
	_, err := output(ctx, "volume", "rm", name)
	return err
}

// Pull pulls an image again, its progress going to out.
func Pull(ctx context.Context, out io.Writer, ref string) error {
	return run.Stream(ctx, "", out, "docker", "pull", ref)
}

// --- networks ------------------------------------------------------------------------------------

type Network struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Scope    string `json:"scope"`
	Created  string `json:"created"`
	Internal bool   `json:"internal"`
	Project  string `json:"project"`
	// Docker's own: bridge, host and none cannot be removed.
	Builtin bool `json:"builtin"`
}

func Networks(ctx context.Context) ([]Network, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if list, err := cl.NetworksAPI(ctx); err == nil {
			sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
			return list, nil
		} else if !cliFallback(cl, err) {
			return nil, err
		}
	}
	out, err := output(ctx, "network", "ls", "--no-trunc", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	rows, err := jsonLines[struct{ ID, Name, Driver, Scope, CreatedAt, Internal, Labels string }](out)
	if err != nil {
		return nil, err
	}
	list := make([]Network, 0, len(rows))
	for _, r := range rows {
		list = append(list, Network{
			ID: r.ID, Name: r.Name, Driver: r.Driver, Scope: r.Scope, Created: r.CreatedAt, Internal: r.Internal == "true",
			Project: parseLabels(r.Labels)["com.docker.compose.project"],
			Builtin: r.Name == "bridge" || r.Name == "host" || r.Name == "none",
		})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

func RemoveNetwork(ctx context.Context, id string) error {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if err := cl.RemoveNetworkAPI(ctx, id); err == nil {
			return nil
		} else if !cliFallback(cl, err) {
			return err
		}
	}
	_, err := output(ctx, "network", "rm", id)
	return err
}

// --- clean-up --------------------------------------------------------------------------------------

// Prune removes what nothing uses, and returns docker's report (the space reclaimed):
//
//	containers   stopped containers
//	images       dangling images (untagged layers left by builds)
//	images-all   every image no container uses
//	volumes      volumes no container uses, named ones too
//	networks     networks no container uses
//	build-cache  the build cache
//	system       all of the above but volumes and images in use
func Prune(ctx context.Context, what string) (string, error) {
	if cl := DefaultManager().ActiveClient(); cl != nil {
		if reclaimed, err := cl.PruneAPI(ctx, what); err == nil {
			return fmt.Sprintf("Total reclaimed space: %s\n", FormatBytes(reclaimed)), nil
		} else if !cliFallback(cl, err) {
			return "", err
		}
	}
	var args []string
	switch what {
	case "containers":
		args = []string{"container", "prune", "-f"}
	case "images":
		args = []string{"image", "prune", "-f"}
	case "images-all":
		args = []string{"image", "prune", "-a", "-f"}
	case "volumes":
		args = []string{"volume", "prune", "-a", "-f"}
	case "networks":
		args = []string{"network", "prune", "-f"}
	case "build-cache":
		args = []string{"builder", "prune", "-a", "-f"}
	case "system":
		args = []string{"system", "prune", "-f"}
	default:
		return "", fmt.Errorf("unknown prune %q", what)
	}
	out, err := output(ctx, args...)
	if err != nil && what == "volumes" && strings.Contains(err.Error(), "unknown shorthand flag: 'a'") {
		// Engines before 23 have no -a: they prune every unused volume already.
		return output(ctx, "volume", "prune", "-f")
	}
	return out, err
}

// --- parsing -------------------------------------------------------------------------------------

var sizeRe = regexp.MustCompile(`^([0-9.]+)\s*([a-zA-Z]*)`)

// ParseSize reads docker's sizes: 460MB, 1.431GB, 632KiB, 0B, "2.7GB (43%)".
func ParseSize(s string) int64 {
	m := sizeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	unit := map[string]float64{
		"": 1, "b": 1,
		"kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, "pb": 1e15,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	}[strings.ToLower(m[2])]
	if unit == 0 {
		unit = 1
	}
	return int64(math.Round(n * unit))
}

// pair reads "a / b".
func pair(s string) (int64, int64) {
	a, b, _ := strings.Cut(s, "/")
	return ParseSize(a), ParseSize(b)
}

func percent(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "%"), 64)
	return f
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// parseLabels reads docker's a=b,c=d. A value with a comma in it is cut there; the labels read
// here (compose's) have none.
func parseLabels(s string) map[string]string {
	labels := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		k, v, _ := strings.Cut(kv, "=")
		if k = strings.TrimSpace(k); k != "" {
			labels[k] = v
		}
	}
	return labels
}

var portRe = regexp.MustCompile(`^(?:(.+):(\d+)(?:-\d+)?->)?(\d+)(?:-\d+)?/(\w+)$`)

// parsePorts reads "0.0.0.0:8080->80/tcp, [::]:8080->80/tcp, 5432/tcp"; a port published on both
// IPv4 and IPv6 is listed once.
func parsePorts(s string) []Port {
	var ports []Port
	seen := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		m := portRe.FindStringSubmatch(strings.TrimSpace(p))
		if m == nil {
			continue
		}
		port := Port{Host: m[1], Public: atoi(m[2]), Private: atoi(m[3]), Protocol: m[4]}
		key := fmt.Sprintf("%d>%d/%s", port.Public, port.Private, port.Protocol)
		if seen[key] {
			continue
		}
		seen[key] = true
		ports = append(ports, port)
	}
	return ports
}

// FormatBytes renders byte counts in human-readable units.
func FormatBytes(n int64) string {
	if n <= 0 {
		return "0B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if i == 0 || v >= 100 {
		return fmt.Sprintf("%.0f%s", v, units[i])
	}
	return fmt.Sprintf("%.2f%s", v, units[i])
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// VolumeExists tells whether a volume of that name is there.
func VolumeExists(ctx context.Context, name string) bool {
	_, err := output(ctx, "volume", "inspect", name)
	return err == nil
}
