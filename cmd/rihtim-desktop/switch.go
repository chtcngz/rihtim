package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/stack"
)

// SwitchCheck is what to know before switching workspaces: whether the one open now still runs
// (it keeps running after the switch: Rıhtım only shows another), and which running containers
// hold ports the next one publishes (its services would not start).
type SwitchCheck struct {
	Same bool `json:"same"`

	Target        string `json:"target"`
	TargetProject string `json:"targetProject"`

	Current        string `json:"current"`
	CurrentProject string `json:"currentProject"`
	CurrentRunning int    `json:"currentRunning"`
	CurrentTotal   int    `json:"currentTotal"`

	Clashes []PortClash `json:"clashes"`
	// Why the ports could not be read; the switch is still allowed.
	Error string `json:"error"`
}

// PortClash: Port, which the next workspace's Service publishes, is held by a running container.
type PortClash struct {
	Port        int    `json:"port"`
	Service     string `json:"service"`
	Container   string `json:"container"`
	ContainerID string `json:"containerId"`
	Project     string `json:"project"`
}

func (a *App) CheckSwitch(root string) (SwitchCheck, error) {
	target, err := stack.Find(root)
	if err != nil {
		return SwitchCheck{}, err
	}
	chk := SwitchCheck{Target: target}
	if s, err := a.current(); err == nil {
		chk.Current = s.Root
		if c, _, err := s.Load(); err == nil {
			chk.CurrentProject = c.Project
		}
	}
	if chk.Current != "" && samePath(chk.Current, target) {
		chk.Same = true
		return chk, nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	project, ports, err := stack.HostPorts(target)
	chk.TargetProject = project
	if err != nil {
		chk.Error = err.Error()
	}
	containers, err := docker.Containers(ctx)
	if err != nil {
		if chk.Error == "" {
			chk.Error = err.Error()
		}
		return chk, nil
	}
	seen := map[string]bool{}
	for _, ct := range containers {
		running := ct.State == "running" || ct.State == "restarting"
		if chk.CurrentProject != "" && ct.Project == chk.CurrentProject {
			chk.CurrentTotal++
			if running {
				chk.CurrentRunning++
			}
		}
		if !running || (project != "" && ct.Project == project) {
			continue
		}
		for _, p := range ct.Ports {
			svc, taken := ports[p.Public]
			key := fmt.Sprint(p.Public, ct.ID)
			if !taken || seen[key] {
				continue
			}
			seen[key] = true
			chk.Clashes = append(chk.Clashes, PortClash{Port: p.Public, Service: svc, Container: ct.Name, ContainerID: ct.ID, Project: ct.Project})
		}
	}
	sort.Slice(chk.Clashes, func(i, j int) bool { return chk.Clashes[i].Port < chk.Clashes[j].Port })
	return chk, nil
}

// SwitchWorkspace opens another workspace; first, as a task, it stops the one open now (its
// containers are kept: they start again as they were) and the containers listed (those holding the
// next one's ports).
func (a *App) SwitchWorkspace(root string, stopCurrent bool, stopContainers []string) (WorkspaceInfo, error) {
	found, err := stack.Find(root)
	if err != nil {
		return a.Workspace(), err
	}
	if stopCurrent || len(stopContainers) > 0 {
		var old *stack.Stack
		if stopCurrent {
			old, _ = a.current()
		}
		title := "Stop for the switch"
		if old != nil {
			title = "Stop " + filepath.Base(old.Root)
		}
		_, err := a.startTask(title, "*", false, func(ctx context.Context, out *eventWriter) error {
			var failed []string
			if old != nil {
				fmt.Fprintf(out, "Stopping %s: its containers are kept and start again as they were.\n", old.Root)
				if err := old.StopAll(ctx, out); err != nil {
					failed = append(failed, err.Error())
				}
			}
			for _, id := range stopContainers {
				fmt.Fprintf(out, "Stopping %s, which holds a port the next workspace uses\n", shortID(id))
				if err := docker.ContainerAction(ctx, "stop", id); err != nil {
					failed = append(failed, err.Error())
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("%s", strings.Join(failed, "; "))
			}
			return nil
		})
		if err != nil {
			return a.Workspace(), err
		}
	}
	if err := a.open(found); err != nil {
		return a.Workspace(), err
	}
	a.watcher.poke()
	return a.Workspace(), nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
