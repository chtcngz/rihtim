package lab

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

type engine struct{ env []string }

// query runs a short docker command; one that is stuck ends after a while whatever its caller allows.
func (d engine) query(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := run.Command(ctx, "docker", args...)
	cmd.Env = d.env
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker %s failed: %w", args[0], err)
	}
	return strings.TrimSpace(string(b)), nil
}

var volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$`)

// Outside is data a container of the project uses that a snapshot of the volumes does not hold: a
// folder of the machine, an external or an anonymous volume.
type Outside struct {
	Service, Type, Source, Path string
	Writable                    bool
}

// offline names the project's volumes, with what its containers use besides them. It fails unless all
// of them are stopped and nothing else uses the volumes.
func (d engine) offline(ctx context.Context, c *config.Config, fingerprint *strings.Builder) ([]string, []Outside, error) {
	label := "label=com.docker.compose.project=" + c.Project
	ids, err := d.query(ctx, "ps", "-aq", "--no-trunc", "--filter", label)
	if err != nil {
		return nil, nil, err
	}
	if ids == "" {
		return nil, nil, errors.New("keep the project containers stopped, not removed, to verify ownership")
	}
	volumes, err := d.query(ctx, "volume", "ls", "-q", "--filter", label)
	if err != nil {
		return nil, nil, err
	}
	names := strings.Fields(volumes)
	if len(names) == 0 {
		return nil, nil, errors.New("no Compose project volumes found")
	}
	slices.Sort(names)
	used, outside := map[string]bool{}, []Outside{}
	containers := strings.Fields(ids)
	slices.Sort(containers)
	for _, id := range containers {
		raw, err := d.query(ctx, "inspect", "--format", `{{json .State.Status}} {{json (index .Config.Labels "com.docker.compose.project.working_dir")}} {{json (index .Config.Labels "com.docker.compose.service")}} {{json .Mounts}} {{.State.StartedAt}} {{.State.FinishedAt}} {{.Image}}`, id)
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintln(fingerprint, id, raw)
		var status, root, service string
		var mounts []struct {
			Type, Name, Source, Destination string
			RW                              bool
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		if dec.Decode(&status) != nil || dec.Decode(&root) != nil || dec.Decode(&service) != nil || dec.Decode(&mounts) != nil || (status != "exited" && status != "created") || filepath.Clean(root) != filepath.Clean(c.Root) {
			return nil, nil, errors.New("all project containers must be stopped and belong to this workspace")
		}
		for _, mount := range mounts {
			if mount.Type == "volume" {
				used[mount.Name] = true
				if slices.Contains(names, mount.Name) {
					continue
				}
				mount.Source = mount.Name
			}
			if mount.Type != "tmpfs" {
				outside = append(outside, Outside{service, mount.Type, mount.Source, mount.Destination, mount.RW})
			}
		}
	}
	for _, n := range names {
		if !volumeName.MatchString(n) || !used[n] {
			return nil, nil, errors.New("cannot verify project volume ownership")
		}
		metadata, err := d.query(ctx, "volume", "inspect", "--format", `{{.Driver}} {{json .Options}} {{.CreatedAt}} {{index .Labels "com.docker.compose.volume"}}`, n)
		if err != nil || !(strings.HasPrefix(metadata, "local null ") || strings.HasPrefix(metadata, "local {} ")) || len(strings.Fields(metadata)) != 4 {
			return nil, nil, fmt.Errorf("cannot confirm local Compose volume %s", n)
		}
		if n != c.Project+"_"+strings.Fields(metadata)[3] {
			return nil, nil, fmt.Errorf("custom volume %s requires a manual backup", n)
		}
		fmt.Fprintln(fingerprint, n, metadata)
		users, err := d.query(ctx, "ps", "-aq", "--no-trunc", "--filter", "volume="+n)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range strings.Fields(users) {
			if !slices.Contains(containers, id) {
				return nil, nil, fmt.Errorf("shared volume %s is in use outside this workspace", n)
			}
		}
	}
	slices.SortFunc(outside, func(a, b Outside) int {
		return cmp.Or(strings.Compare(a.Service, b.Service), strings.Compare(a.Path, b.Path))
	})
	return names, slices.Compact(outside), nil
}

// checkVolume reads a captured archive through. One that is sound but holds what a restore refuses is
// kept, as a raw copy, and named in Manual.
func (m *Snapshot) checkVolume(path, name string) (tree, error) {
	f, err := os.Open(path)
	if err != nil {
		return tree{}, err
	}
	defer f.Close()
	got, err := readTree(f)
	if err != nil {
		return tree{}, err
	}
	m.Bytes += got.size
	if got.manual != "" {
		if m.Manual == nil {
			m.Manual = map[string]string{}
		}
		m.Manual[name] = got.manual
	}
	return got, nil
}

// restorable refuses a snapshot whose volumes can only be unpacked by hand.
func (m Snapshot) restorable() error {
	for _, n := range slices.Sorted(maps.Keys(m.Manual)) {
		return fmt.Errorf("volume %s: %w", n, manualEntry(m.Manual[n]))
	}
	return nil
}

func captureVolumes(ctx context.Context, c *config.Config, tmp string, m *Snapshot) error {
	d := engine{run.DockerEnv()}
	id, err := d.query(ctx, "info", "--format", "{{.ID}}")
	if err != nil || id == "" {
		return errors.New("cannot verify Docker engine")
	}
	var before, end strings.Builder
	names, outside, err := d.offline(ctx, c, &before)
	if err != nil {
		return err
	}
	image, err := d.helper(ctx)
	if err != nil {
		return err
	}
	size, err := d.size(ctx, image, names)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, patience(size))
	defer cancel()
	if err = os.Mkdir(filepath.Join(tmp, "volumes"), 0700); err != nil {
		return err
	}
	dir, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer dir.Close()
	taken := map[string]tree{}
	stamps, err := d.stamps(ctx, image, names)
	if err != nil {
		return err
	}
	for _, n := range names {
		path := "volumes/" + n + ".tar.gz"
		f, err := dir.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		helper := helperName()
		cmd := run.Command(ctx, "docker", "run", "--rm", "--name", helper, "--network=none", "--read-only", "--mount", "type=volume,src="+n+",dst=/data,readonly,volume-nocopy", image, "tar", "czf", "-", "-C", "/data", ".")
		cmd.Env = d.env
		cmd.Stdout = f
		if err = errors.Join(cmd.Run(), f.Sync(), f.Close()); err != nil {
			return errors.Join(fmt.Errorf("volume %s: %w", n, err), d.discard(helper))
		}
		if taken[n], err = m.checkVolume(filepath.Join(tmp, path), n); err != nil {
			return err
		}
		sum, e := digest(dir, path, nil)
		if e != nil {
			return e
		}
		m.Files[path] = sum
	}
	// All are read once more after the last was archived, and no file may have a change time other than
	// before the first: what holds on both sides of that moment is what they all held at it. The
	// times tell a write that left, or put back, the same bytes; the bytes tell one through a memory
	// map, whose time may come late.
	for _, n := range names {
		again, err := d.readVolume(ctx, image, n)
		if err != nil {
			return fmt.Errorf("cannot read volume %s again: %w", n, err)
		}
		if again != taken[n] {
			return fmt.Errorf("volume %s changed during capture: something outside the project writes to it", n)
		}
	}
	now, err := d.stamps(ctx, image, names)
	if err != nil {
		return err
	}
	for _, n := range names {
		if now[n] != stamps[n] {
			return fmt.Errorf("volume %s changed during capture: something outside the project writes to it", n)
		}
	}
	after, _, err := d.offline(ctx, c, &end)
	if err != nil {
		return err
	}
	last, err := d.query(ctx, "info", "--format", "{{.ID}}")
	if err != nil || last != id || !slices.Equal(names, after) || before.String() != end.String() {
		return errors.New("engine or volume set changed during capture")
	}
	m.Volumes, m.Outside, m.Engine, m.stamps = names, outside, id, stamps
	return nil
}
