package docker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// ProjectRemoved is what RemoveProject removed.
type ProjectRemoved struct {
	Containers []string `json:"containers"`
	Networks   []string `json:"networks"`
}

// RemoveProject does what docker compose down does, without the compose file: it stops compose
// project's containers, each given the time it is set to end in, removes them with their anonymous
// volumes, then removes the project's networks. Named volumes and images are kept: compose up makes
// the rest again. before is told each container first (a stop asked for is not a crash). What could
// not be removed is in the error; the rest is removed all the same.
func RemoveProject(ctx context.Context, project string, before func(id string)) (ProjectRemoved, error) {
	var res ProjectRemoved
	if project == "" {
		return res, errors.New("no project named")
	}
	list, err := Containers(ctx)
	if err != nil {
		return res, err
	}
	var mine []Container
	for _, c := range list {
		if c.Project == project {
			mine = append(mine, c)
			if before != nil {
				before(c.ID)
			}
		}
	}
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	for _, c := range mine {
		wg.Add(1)
		go func(c Container) {
			defer wg.Done()
			// A stop that fails is not waited on: the removal forces it.
			if c.State == "running" || c.State == "restarting" {
				_ = ContainerAction(ctx, "stop", c.ID)
			}
			err := ContainerAction(ctx, "remove", c.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && !strings.Contains(err.Error(), "No such container") {
				errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
				return
			}
			res.Containers = append(res.Containers, c.Name)
		}(c)
	}
	wg.Wait()
	sort.Strings(res.Containers)
	if len(errs) > 0 {
		// Its networks are still in use.
		return res, errors.Join(errs...)
	}
	nets, err := Networks(ctx)
	if err != nil {
		return res, err
	}
	// An extension (AKHQ) on one of them would keep it.
	var own []string
	for _, n := range nets {
		if n.Project == project && !n.Builtin {
			own = append(own, n.Name)
		}
	}
	DetachPlugins(ctx, own)
	for _, n := range nets {
		if n.Project != project || n.Builtin {
			continue
		}
		err := RemoveNetwork(ctx, n.ID)
		if err != nil && detachHelpers(ctx, n.ID) {
			err = RemoveNetwork(ctx, n.ID)
		}
		if err != nil && !strings.Contains(err.Error(), "No such network") {
			errs = append(errs, fmt.Errorf("network %s: %w", n.Name, err))
			continue
		}
		res.Networks = append(res.Networks, n.Name)
	}
	return res, errors.Join(errs...)
}

// detachHelpers takes Rıhtım's own helpers off a network, such as a datacc that a killed Rıhtım left
// running, and tells whether there were any.
func detachHelpers(ctx context.Context, network string) bool {
	cl := DefaultManager().ActiveClient()
	if cl == nil {
		return false
	}
	var on struct{ Containers map[string]any }
	if err := cl.DoJSON(ctx, http.MethodGet, "/networks/"+network, nil, &on); err != nil {
		return false
	}
	did := false
	for id := range on.Containers {
		var ct struct {
			Config struct{ Labels map[string]string }
		}
		if err := cl.DoJSON(ctx, http.MethodGet, "/containers/"+id+"/json", nil, &ct); err != nil || !isInternal(ct.Config.Labels) {
			continue
		}
		err := cl.DoJSON(ctx, http.MethodPost, "/networks/"+network+"/disconnect", map[string]any{"Container": id, "Force": true}, nil)
		did = did || err == nil
	}
	return did
}

// ProjectPurged is what PurgeProject removed.
type ProjectPurged struct {
	ProjectRemoved
	Volumes []string `json:"volumes"`
	Images  []string `json:"images"`
}

// PurgeProject removes all a compose project left in Docker: what RemoveProject removes, then its
// named volumes and the images docker compose built for it (by their compose label). Pulled images
// are kept: other projects may use them. What could not be removed is in the error; the rest is
// removed all the same.
func PurgeProject(ctx context.Context, project string, before func(id string)) (ProjectPurged, error) {
	var res ProjectPurged
	removed, err := RemoveProject(ctx, project, before)
	res.ProjectRemoved = removed
	errs := []error{err}
	if err != nil && len(removed.Containers) == 0 && len(removed.Networks) == 0 {
		if _, gone := Networks(ctx); gone != nil {
			return res, err // Docker cannot be reached at all
		}
	}
	vols, verr := ProjectVolumes(ctx, project)
	errs = append(errs, verr)
	for _, v := range vols {
		if err := RemoveVolume(ctx, v); err != nil && !strings.Contains(err.Error(), "No such volume") {
			errs = append(errs, fmt.Errorf("volume %s: %w", v, err))
			continue
		}
		res.Volumes = append(res.Volumes, v)
	}
	imgs, ierr := projectImages(ctx, project)
	errs = append(errs, ierr)
	for _, img := range imgs {
		if err := RemoveImage(ctx, img, false); err != nil && !strings.Contains(err.Error(), "No such image") {
			errs = append(errs, fmt.Errorf("image %s: %w", img, err))
			continue
		}
		res.Images = append(res.Images, img)
	}
	return res, errors.Join(errs...)
}

// projectImages are the images docker compose built for a project (by their label).
func projectImages(ctx context.Context, project string) ([]string, error) {
	out, err := output(ctx, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}", "--filter", "label=com.docker.compose.project="+project)
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, ref := range strings.Fields(out) {
		if !strings.Contains(ref, "<none>") {
			refs = append(refs, ref)
		}
	}
	sort.Strings(refs)
	return refs, nil
}
