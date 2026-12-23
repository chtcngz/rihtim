package docker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// Looking into a container from outside it: its processes, the files it changed, a shell with tools
// beside one whose image has none, and a volume's files through a helper that mounts it.

// The image the helpers are made from: a shell and busybox's tools.
const toolImage = "alpine:latest"

// Processes is docker top's table.
type Processes struct {
	Titles []string   `json:"titles"`
	Rows   [][]string `json:"rows"`
}

func Top(ctx context.Context, id string) (Processes, error) {
	c, err := engineClient(ctx)
	if err != nil {
		return Processes{}, err
	}
	var raw struct {
		Titles    []string
		Processes [][]string
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/top", nil, &raw); err != nil {
		return Processes{}, err
	}
	if raw.Processes == nil {
		raw.Processes = [][]string{}
	}
	return Processes{Titles: orEmpty(raw.Titles), Rows: raw.Processes}, nil
}

// FileChange is a path that differs from the container's image.
type FileChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // changed | added | deleted
}

// Changes are the paths, the first maxChanges of them, and how many there are.
type Changes struct {
	List  []FileChange `json:"list"`
	Total int          `json:"total"`
}

const maxChanges = 5000

func ContainerChanges(ctx context.Context, id string) (Changes, error) {
	c, err := engineClient(ctx)
	if err != nil {
		return Changes{}, err
	}
	var raw []struct {
		Path string
		Kind int
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/changes", nil, &raw); err != nil {
		return Changes{}, err
	}
	sort.Slice(raw, func(i, j int) bool { return raw[i].Path < raw[j].Path })
	out := Changes{Total: len(raw), List: []FileChange{}}
	for _, r := range raw[:min(len(raw), maxChanges)] {
		kind := "changed"
		switch r.Kind {
		case 1:
			kind = "added"
		case 2:
			kind = "deleted"
		}
		out.List = append(out.List, FileChange{Path: r.Path, Kind: kind})
	}
	return out, nil
}

// ensureTool pulls a helper's image when it is not there, through the registries Rıhtım pulls from.
func (c *Client) ensureTool(ctx context.Context, image string) error {
	if c.ImageExists(ctx, image) {
		return nil
	}
	if imageEnsurer != nil {
		return imageEnsurer(ctx, c, image, "container and volume helpers")
	}
	return c.ImagePull(ctx, image, nil)
}

// runTool makes and starts a helper container that only waits to be used (InternalLabel: in no list,
// removed at the next start when a crash left it), from toolImage, pulled when it is not there.
func (c *Client) runTool(ctx context.Context, host map[string]any, workDir string) (string, error) {
	if err := c.ensureTool(ctx, toolImage); err != nil {
		return "", err
	}
	host["AutoRemove"] = true
	body := map[string]any{
		"Image": toolImage, "Entrypoint": []string{"sleep"}, "Cmd": []string{"2147483647"}, "WorkingDir": workDir,
		"Labels": map[string]string{InternalLabel: "true"}, "HostConfig": host,
		"StopSignal": "SIGKILL", // sleep, as a container's first process, ignores the others
	}
	var made struct {
		ID string `json:"Id"`
	}
	if err := c.DoJSON(ctx, http.MethodPost, "/containers/create", body, &made); err != nil {
		return "", err
	}
	if err := c.DoJSON(ctx, http.MethodPost, "/containers/"+made.ID+"/start", nil, nil); err != nil {
		c.RemoveHelper(context.WithoutCancel(ctx), made.ID)
		return "", err
	}
	return made.ID, nil
}

// DebugShell is what a terminal in a debug helper runs: a shell in the target's own files.
const DebugShell = promptPrelude + `cd /proc/1/root 2>/dev/null || echo "Its files cannot be reached: only its processes and its network are here."
exec sh`

// StartDebug makes a container that shares the running container's processes and network: a shell in
// it sees them with tools of its own, and the container's files under /proc/1/root. The container
// itself is not touched. RemoveTool ends it.
func StartDebug(ctx context.Context, id string) (string, error) {
	c, err := engineClient(ctx)
	if err != nil {
		return "", err
	}
	d, err := c.ContainerDetailsAPI(ctx, id)
	if err != nil {
		return "", err
	}
	if !d.Running {
		return "", fmt.Errorf("%s does not run: start it first (its files can be browsed as it is)", d.Name)
	}
	return c.runTool(ctx, map[string]any{
		"PidMode": "container:" + d.ID, "NetworkMode": "container:" + d.ID,
		// To read /proc/1/root of a process of another container.
		"CapAdd": []string{"SYS_PTRACE"}, "SecurityOpt": []string{"apparmor=unconfined"},
	}, "/")
}

// volumeDir is where a browsed volume is in its helper.
const volumeDir = "/volume"

// OpenVolume makes a container with the volume mounted in its working directory, so that its files
// are browsed as a container's are, whether or not one uses it. RemoveTool ends it.
func OpenVolume(ctx context.Context, name string) (string, error) {
	c, err := engineClient(ctx)
	if err != nil {
		return "", err
	}
	// Mounting a volume that is not there would make it.
	if err := c.DoJSON(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, nil); err != nil {
		return "", err
	}
	return c.runTool(ctx, map[string]any{
		"NetworkMode": "none",
		"Mounts":      []mountSpec{{Type: "volume", Source: name, Target: volumeDir}},
	}, volumeDir)
}

// RemoveTool removes a helper of StartDebug or OpenVolume; a container that is not Rıhtım's own is
// refused.
func RemoveTool(ctx context.Context, id string) error {
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	d, err := c.ContainerDetailsAPI(ctx, id)
	var refused *APIError
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if d.Labels[InternalLabel] != "true" {
		return errors.New("not a container of Rıhtım's own")
	}
	// Not v=1: a browsed volume without a name would go with its helper.
	err = c.DoJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(d.ID)+"?force=1", nil, nil)
	// 409: AutoRemove is at it already.
	if errors.As(err, &refused) && (refused.Status == http.StatusNotFound || refused.Status == http.StatusConflict) {
		return nil
	}
	return err
}
