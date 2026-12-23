package main

import (
	"sort"

	"github.com/chtcngz/rihtim/internal/docker"
)

// ServiceCandidate is a running container the Extensions page can open a built-in browser on.
type ServiceCandidate struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Engine    string `json:"engine"`
	Workspace bool   `json:"workspace"` // of the open workspace
}

// ServiceCandidates lists the running containers of a kind ("redis", "kafka") on the active engine,
// the open workspace's first.
func (a *App) ServiceCandidates(kind string) []ServiceCandidate {
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return nil
	}
	return serviceCandidates(a.collector.Latest().Containers, kind, cl.Context().ID, a.projectName())
}

func serviceCandidates(containers []docker.Container, kind, engine, project string) []ServiceCandidate {
	list := []ServiceCandidate{}
	for _, c := range containers {
		if c.State == "running" && kind != "" && c.ExplorerType == kind {
			list = append(list, ServiceCandidate{c.ID, c.Name, engine, project != "" && c.Project == project})
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Workspace != list[j].Workspace {
			return list[i].Workspace
		}
		return list[i].Name < list[j].Name
	})
	return list
}

// projectName is the compose project of the open workspace; "" with none.
func (a *App) projectName() string {
	s, err := a.current()
	if err != nil {
		return ""
	}
	c, _, err := s.Load()
	if err != nil {
		return ""
	}
	return c.Project
}
