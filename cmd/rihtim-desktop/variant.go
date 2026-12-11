package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/importer"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/state"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// VariantDraft is what a new variant starts from: the base (the open workspace, or its base when
// it is a variant itself), its profiles and the images that can be given another version.
type VariantDraft struct {
	Base        string          `json:"base"`
	BaseProject string          `json:"baseProject"`
	Name        string          `json:"name"`
	Folder      string          `json:"folder"`
	Home        string          `json:"home"`
	Profiles    []stack.Profile `json:"profiles"`
	Images      []VariantImage  `json:"images"`
}

type VariantImage struct {
	Service string `json:"service"`
	Group   string `json:"group"`
	// The base's image, and the variant's when it is another one (editing a variant).
	Image   string   `json:"image"`
	Profile []string `json:"profiles"`
}

// VariantOptions make a variant.
type VariantOptions struct {
	Base     string            `json:"base"`
	Name     string            `json:"name"`
	Folder   string            `json:"folder"`
	Profiles []string          `json:"profiles"`
	Images   map[string]string `json:"images"`
}

func (a *App) VariantDraft() (VariantDraft, error) {
	s, err := a.current()
	if err != nil {
		return VariantDraft{}, err
	}
	c, st, err := s.Load()
	if err != nil {
		return VariantDraft{}, err
	}
	base := s.Root
	if c.IsVariant() {
		base = c.Base
	}
	bs, err := stack.Open(base)
	if err != nil {
		return VariantDraft{}, err
	}
	bc, _, err := bs.Load()
	if err != nil {
		return VariantDraft{}, err
	}
	d := VariantDraft{Base: base, BaseProject: bc.Project, Home: workspaces.Home()}
	d.Name = freeProject(bc.Project + "-2")
	d.Folder = workspaces.FreeFolder(d.Home, d.Name)
	if profiles, err := bs.Profiles(); err == nil {
		// The open workspace's profiles are where a new one starts.
		on := map[string]bool{}
		for _, p := range st.Profiles {
			on[p] = true
		}
		for i := range profiles {
			if len(st.Profiles) > 0 {
				profiles[i].On = on[profiles[i].Name]
			}
		}
		d.Profiles = profiles
	}
	for _, svc := range bc.Services {
		if svc.Build != nil || svc.Image == "" {
			continue
		}
		d.Images = append(d.Images, VariantImage{Service: svc.Name, Group: svc.Group, Image: svc.Image, Profile: svc.Profiles})
	}
	return d, nil
}

// freeProject is name, or name with a number when a known workspace has it.
func freeProject(name string) string {
	taken := map[string]bool{}
	for _, e := range workspaces.List() {
		taken[e.Name] = true
	}
	if !taken[name] {
		return name
	}
	stem := strings.TrimRightFunc(name, func(r rune) bool { return r >= '0' && r <= '9' })
	for i := 2; ; i++ {
		if n := fmt.Sprintf("%s%d", stem, i); !taken[n] {
			return n
		}
	}
}

// CreateVariant writes a variant's folder (rihtim.yaml with base:, and its state with the profiles
// on) and lists it. It is opened as any workspace is, so the switch can ask first.
func (a *App) CreateVariant(o VariantOptions) (string, error) {
	o.Name = importer.ProjectName(strings.TrimSpace(o.Name))
	if o.Name == "" {
		return "", errors.New("give the workspace a name")
	}
	if o.Folder == "" {
		o.Folder = workspaces.FreeFolder(workspaces.Home(), o.Name)
	}
	folder, err := filepath.Abs(o.Folder)
	if err != nil {
		return "", err
	}
	if config.FileIn(folder) != "" {
		return "", fmt.Errorf("%s is a workspace already", folder)
	}
	base, err := stack.Find(o.Base)
	if err != nil {
		return "", err
	}
	images := map[string]string{}
	bc, err := config.Load(base)
	if err != nil {
		return "", err
	}
	for svc, image := range o.Images {
		image = strings.TrimSpace(image)
		if s := bc.Service(svc); s != nil && image != "" && image != s.Image {
			images[svc] = image
		}
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	v := config.Variant{Base: base, Project: o.Name, Images: images}
	if err := config.WriteVariant(folder, v); err != nil {
		return "", err
	}
	if _, err := config.Load(folder); err != nil {
		os.Remove(filepath.Join(folder, config.FileName))
		return "", err
	}
	profiles := append([]string(nil), o.Profiles...)
	sort.Strings(profiles)
	// Its own data: the first start installs it afresh.
	if _, err := state.NewStore(folder).Update(func(st *state.State) { st.Profiles, st.Fresh = profiles, true }); err != nil {
		return "", err
	}
	_ = workspaces.Add("", folder, false)
	return folder, nil
}

// --- starting: ports held by other containers ------------------------------------------------------

// CheckStart is what holds the ports the open workspace publishes: running containers of other
// projects (another workspace, its base or a variant of it, anything else).
func (a *App) CheckStart() ([]PortClash, error) {
	s, err := a.current()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	project, ports, err := stack.HostPorts(s.Root)
	if err != nil {
		return nil, err
	}
	return portClashes(ctx, project, ports)
}

// UpStopping stops the containers given (those holding the ports), then starts the stack, as one task.
func (a *App) UpStopping(ids []string) (string, error) {
	return a.start("Start the stack", "*", true, func(ctx context.Context, s *stack.Stack, out *eventWriter) error {
		for _, id := range ids {
			fmt.Fprintf(out, "Stopping %s, which holds a port this workspace uses\n", shortID(id))
			if err := docker.ContainerAction(ctx, "stop", id); err != nil {
				return err
			}
		}
		return s.Up(ctx, out)
	})
}

func portClashes(ctx context.Context, project string, ports map[int]string) ([]PortClash, error) {
	containers, err := docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	var out []PortClash
	seen := map[string]bool{}
	for _, ct := range containers {
		running := ct.State == "running" || ct.State == "restarting"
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
			out = append(out, PortClash{Port: p.Public, Service: svc, Container: ct.Name, ContainerID: ct.ID, Project: ct.Project})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out, nil
}
