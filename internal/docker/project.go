package docker

import (
	"context"
	"errors"
	"fmt"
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
		if err := RemoveNetwork(ctx, n.ID); err != nil && !strings.Contains(err.Error(), "No such network") {
			errs = append(errs, fmt.Errorf("network %s: %w", n.Name, err))
			continue
		}
		res.Networks = append(res.Networks, n.Name)
	}
	return res, errors.Join(errs...)
}
