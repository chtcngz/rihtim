package stack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// RestartAll restarts the stack. Its containers are created again and every service on is started
// (docker compose up --force-recreate): their volumes are kept, anonymous ones too (an image's
// VOLUME), which a down and up would leave behind, unused, with their data. With wipe, the stack is
// removed with every volume first, and installed afresh: its database empty, its init scripts run
// once more.
func (s *Stack) RestartAll(ctx context.Context, out io.Writer, wipe bool) error {
	if wipe {
		if err := s.Reset(ctx, out); err != nil {
			return err
		}
		fmt.Fprintln(out, "Volumes deleted; starting the stack afresh.")
		return s.Up(ctx, out)
	}
	return s.up(ctx, out, true)
}

// VolumePlan is what deleting the data deletes and keeps, for the Restart dialog to show before
// anything is deleted. Only volumes that exist are listed.
type VolumePlan struct {
	Delete []string     `json:"delete"`
	Kept   []KeptVolume `json:"kept"`
}

// KeptVolume is a volume deleting the data keeps, and why.
type KeptVolume struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// ServiceVolumePlan: the volumes ResetService would delete and keep.
func (s *Stack) ServiceVolumePlan(ctx context.Context, name string) (VolumePlan, error) {
	c, st, err := s.Load()
	if err != nil {
		return VolumePlan{}, err
	}
	svc, err := service(c, name)
	if err != nil {
		return VolumePlan{}, err
	}
	plan, err := s.servicePlan(ctx, c, st, svc.Name)
	if err != nil {
		return VolumePlan{}, err
	}
	return plan.existing(ctx), nil
}

// StackVolumePlan: the volumes a restart of the stack with its data deleted (docker compose down
// -v) would delete and keep: those the project declares, and the anonymous ones its containers
// mount, go; one declared external stays.
func (s *Stack) StackVolumePlan(ctx context.Context) (VolumePlan, error) {
	c, st, err := s.Load()
	if err != nil {
		return VolumePlan{}, err
	}
	data, err := s.composeConfig(ctx, c, st)
	if err != nil {
		return VolumePlan{}, err
	}
	plan, err := stackPlanOf(data)
	if err != nil {
		return VolumePlan{}, err
	}
	if cs, err := containers(ctx, c.Project); err == nil {
		for _, ct := range cs {
			plan.add(mountedVolumes(ctx, ct.ID))
		}
	}
	return plan.existing(ctx), nil
}

// servicePlan: the volumes of a service, from the project and from its container's own mounts (an
// anonymous volume, one declared since).
func (s *Stack) servicePlan(ctx context.Context, c *config.Config, st state.State, name string) (volumePlan, error) {
	plan, err := s.serviceVolumes(ctx, c, st, name)
	if err != nil {
		return plan, err
	}
	if cs, err := containers(ctx, c.Project); err == nil && cs[name] != nil {
		plan.add(mountedVolumes(ctx, cs[name].ID))
	}
	sort.Strings(plan.remove)
	return plan, nil
}

// ResetService removes a service's container with the volumes it mounts and starts it again, so it
// is installed afresh. A volume another service mounts too, and one declared external, is kept:
// its data is not this service's alone.
func (s *Stack) ResetService(ctx context.Context, out io.Writer, name string) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	svc, err := service(c, name)
	if err != nil {
		return err
	}
	if IsLocal(svc, st) {
		return fmt.Errorf("%s runs on your machine: its container is stopped, its data is yours to reset", svc.Name)
	}
	plan, err := s.servicePlan(ctx, c, st, svc.Name)
	if err != nil {
		return err
	}

	if err := s.compose(ctx, c, st, out, "rm", "-s", "-f", "-v", svc.Name); err != nil {
		return err
	}
	deleted := 0
	for _, v := range plan.remove {
		if !docker.VolumeExists(ctx, v) {
			continue
		}
		if err := docker.RemoveVolume(ctx, v); err != nil {
			fmt.Fprintf(out, "warning: %s is kept: %v\n", v, err)
			continue
		}
		deleted++
		fmt.Fprintf(out, "Deleted the volume %s.\n", v)
	}
	if deleted == 0 {
		fmt.Fprintf(out, "%s has no volume of its own to delete: no data was deleted.\n", svc.Name)
	}
	for _, v := range keptNames(plan.why) {
		fmt.Fprintf(out, "Kept the volume %s: %s.\n", v, plan.why[v])
	}
	fmt.Fprintf(out, "Starting %s afresh.\n", svc.Name)
	return s.Up(ctx, out, svc.Name)
}

type volumePlan struct {
	remove []string
	// Volumes kept, and why.
	why map[string]string
}

// add puts the volumes mounted that the plan does not know yet among those deleted.
func (p *volumePlan) add(mounted []string) {
	for _, v := range mounted {
		if _, kept := p.why[v]; !kept && !slices.Contains(p.remove, v) {
			p.remove = append(p.remove, v)
		}
	}
}

// existing is the plan as the dialog shows it: only the volumes that are there, sorted.
func (p volumePlan) existing(ctx context.Context) VolumePlan {
	there := volumeNames(ctx)
	out := VolumePlan{Delete: []string{}, Kept: []KeptVolume{}}
	for _, v := range p.remove {
		if there == nil || there[v] {
			out.Delete = append(out.Delete, v)
		}
	}
	sort.Strings(out.Delete)
	for _, v := range keptNames(p.why) {
		if there == nil || there[v] {
			out.Kept = append(out.Kept, KeptVolume{Name: v, Why: p.why[v]})
		}
	}
	return out
}

// volumeNames are the volumes there, by name; nil when docker could not list them.
func volumeNames(ctx context.Context) map[string]bool {
	out, err := run.Output(ctx, "", "docker", "volume", "ls", "-q")
	if err != nil {
		return nil
	}
	names := map[string]bool{}
	for _, v := range strings.Fields(out) {
		names[v] = true
	}
	return names
}

// serviceVolumes reads the named volumes a service mounts from the project as docker compose reads
// it, so a compose workspace's and rihtim.yaml's are read alike.
func (s *Stack) serviceVolumes(ctx context.Context, c *config.Config, st state.State, name string) (volumePlan, error) {
	data, err := s.composeConfig(ctx, c, st)
	if err != nil {
		return volumePlan{why: map[string]string{}}, err
	}
	return planOf(data, name)
}

// composeConfig is the project as docker compose reads it, in JSON.
func (s *Stack) composeConfig(ctx context.Context, c *config.Config, st state.State) ([]byte, error) {
	args, err := s.composeArgs(ctx, c, st, io.Discard, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := run.Command(ctx, "docker", args...)
	cmd.Dir = s.Root
	cmd.Env = composeEnv(ctx, c)
	data, err := cmd.Output()
	if err != nil {
		return nil, run.Error("docker compose", []string{"config"}, err, stderrOf(err))
	}
	return data, nil
}

type composeProject struct {
	Services map[string]struct {
		Volumes []struct {
			Type   string `json:"type"`
			Source string `json:"source"`
		} `json:"volumes"`
	} `json:"services"`
	Volumes map[string]struct {
		Name     string `json:"name"`
		External any    `json:"external"`
	} `json:"volumes"`
}

// planOf: the volumes of a service in docker compose config's JSON, those to delete and those kept.
func planOf(data []byte, name string) (volumePlan, error) {
	plan := volumePlan{why: map[string]string{}}
	var p composeProject
	if err := json.Unmarshal(data, &p); err != nil {
		return plan, fmt.Errorf("docker compose config: %w", err)
	}
	svc, ok := p.Services[name]
	if !ok {
		return plan, nil
	}
	users := map[string][]string{}
	for other, o := range p.Services {
		if other == name {
			continue
		}
		for _, m := range o.Volumes {
			if m.Type == "volume" && m.Source != "" {
				users[m.Source] = append(users[m.Source], other)
			}
		}
	}
	seen := map[string]bool{}
	for _, m := range svc.Volumes {
		if m.Type != "volume" || m.Source == "" || seen[m.Source] {
			continue
		}
		seen[m.Source] = true
		real := m.Source
		decl, declared := p.Volumes[m.Source]
		if declared && decl.Name != "" {
			real = decl.Name
		}
		switch {
		case declared && isExternal(decl.External):
			plan.why[real] = i18n.T("declared external, it is not the project's")
		case len(users[m.Source]) > 0:
			others := users[m.Source]
			sort.Strings(others)
			plan.why[real] = i18n.F("mounted by %s too", strings.Join(others, ", "))
		default:
			plan.remove = append(plan.remove, real)
		}
	}
	return plan, nil
}

// stackPlanOf: the volumes the project declares in docker compose config's JSON, those docker
// compose down -v deletes and the external ones it keeps.
func stackPlanOf(data []byte) (volumePlan, error) {
	plan := volumePlan{why: map[string]string{}}
	var p composeProject
	if err := json.Unmarshal(data, &p); err != nil {
		return plan, fmt.Errorf("docker compose config: %w", err)
	}
	for key, decl := range p.Volumes {
		real := key
		if decl.Name != "" {
			real = decl.Name
		}
		if isExternal(decl.External) {
			plan.why[real] = i18n.T("declared external, it is not the project's")
		} else {
			plan.remove = append(plan.remove, real)
		}
	}
	sort.Strings(plan.remove)
	return plan, nil
}

func isExternal(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case map[string]any:
		return true
	}
	return false
}

// mountedVolumes are the volumes a container mounts, by name.
func mountedVolumes(ctx context.Context, id string) []string {
	out, err := run.Output(ctx, "", "docker", "inspect", "-f",
		`{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}} {{end}}{{end}}`, id)
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

func stderrOf(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return string(ee.Stderr)
	}
	return ""
}

func keptNames(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
