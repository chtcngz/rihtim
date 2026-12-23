package stack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

var studioMu sync.Mutex

func writeStudioStore(c *config.Config, store generate.StudioStore) error {
	b, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	path := generate.StudioPath(c)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".studio-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

type StudioSettings struct {
	Store                      generate.StudioStore
	Targets, Entries, Warnings []string
	// What is saved but not in effect: route names, "JSON access log", "tracing".
	LeftOut   []string
	Dynamic   string
	Dashboard bool
}

func (s *Stack) StudioSettings() (StudioSettings, error) {
	var out StudioSettings
	c, st, err := s.Load()
	if err != nil {
		return out, err
	}
	if c.Gateway.Kind != config.Traefik {
		return out, errors.New("Traefik required")
	}
	out.Store, err = generate.ReadStudio(c)
	if err != nil {
		return out, err
	}
	plan, err := generate.PlanTraefik(c)
	if err != nil {
		return out, err
	}
	if out.Store.Current.Access && !plan.Policy.Access {
		out.LeftOut = append(out.LeftOut, "JSON access log")
	}
	if out.Store.Current.Trace && !plan.Policy.Trace {
		out.LeftOut = append(out.LeftOut, "tracing")
	}
	for i, r := range out.Store.Current.Rules {
		if !r.Disabled && (i >= len(plan.Policy.Rules) || plan.Policy.Rules[i].Disabled) {
			out.LeftOut = append(out.LeftOut, r.Name)
		}
	}
	out.Dynamic = plan.Studio.Dynamic
	out.Dashboard = c.Gateway.DashboardPort > 0
	out.Warnings = append(out.Warnings, plan.Warnings...)
	out.Warnings = append(out.Warnings, plan.Studio.Warnings...)
	out.Warnings = append(out.Warnings, generate.StudioOffWarnings(c, st, plan.Policy)...)
	for _, svc := range c.Services {
		if svc.Port > 0 && svc.Name != c.GatewayName() {
			out.Targets = append(out.Targets, svc.Name)
		}
	}
	for key, value := range plan.Static {
		if strings.EqualFold(key, "entryPoints") {
			entries, _ := value.(map[string]any)
			for name := range entries {
				if name != generate.APIEntryPoint {
					out.Entries = append(out.Entries, name)
				}
			}
		}
	}
	slices.Sort(out.Entries)
	return out, nil
}

func verifyStudio(info TraefikInfo, store generate.StudioStore) error {
	if info.Error != "" {
		return errors.New(info.Error)
	}
	wanted := map[string]string{}
	for _, r := range store.Current.Rules {
		timed := r.Mode == "inspect" || r.Mode == "mock" || r.Mode == "chaos"
		if !r.Disabled && (!timed || store.Revision/1000+int64(r.Seconds) > time.Now().Unix()) {
			wanted["studio-"+r.Name+"@file"] = fmt.Sprintf("studio-%s-%d", r.Name, store.Revision)
		}
	}
	for _, r := range info.Routers {
		if !strings.HasPrefix(r.Name, "studio-") || !strings.HasSuffix(r.Name, "@file") {
			continue
		}
		if service, ok := wanted[r.Name]; ok {
			if strings.TrimSuffix(r.Service, "@file") != service || r.Status != "enabled" {
				return fmt.Errorf("%s: %s %v", r.Name, r.Status, r.Error)
			}
			delete(wanted, r.Name)
		} else if strings.HasPrefix(r.Service, "studio-") {
			return fmt.Errorf("stale router %s", r.Name)
		}
	}
	if len(wanted) > 0 {
		return fmt.Errorf("missing routers: %v", wanted)
	}
	return nil
}

func (s *Stack) applyStudio(ctx context.Context, c *config.Config, st state.State, store generate.StudioStore) error {
	if err := writeStudioStore(c, store); err != nil {
		return err
	}
	// What is in effect: a restored rule may no longer fit rihtim.yaml.
	plan, err := generate.PlanTraefik(c)
	if err != nil {
		return err
	}
	store.Current = plan.Policy
	args := []string{"up", "-d", "--no-deps", c.SwitchName(), c.GatewayName()}
	args = append(args, store.Current.Helpers()...)
	var log bytes.Buffer
	if err := s.compose(ctx, c, st, &log, args...); err != nil {
		return fmt.Errorf("%w: %.1200s", err, log.String())
	}
	if c.Gateway.DashboardPort == 0 {
		return nil
	}
	return awaitStudio(ctx, studioPatience(store.Current), 800*time.Millisecond, func() error {
		info, err := s.Traefik(ctx)
		if err != nil {
			return err
		}
		return verifyStudio(info, store)
	})
}

// studioPatience is how long, at least, the routes are waited for. Traefik's Docker provider
// starts its scan over at each Docker event: on a busy engine a middleware from a label comes late.
func studioPatience(p generate.StudioPolicy) time.Duration {
	for _, r := range p.Rules {
		for _, m := range strings.Fields(r.Chain) {
			if !r.Disabled && strings.HasSuffix(m, "@docker") {
				return 30 * time.Second
			}
		}
	}
	return 0
}

// awaitStudio checks every interval, 15 times and until patience is over, and returns the last error.
func awaitStudio(ctx context.Context, patience, interval time.Duration, check func() error) error {
	var last error
	start := time.Now()
	for attempt := 0; attempt < 15 || time.Since(start) < patience; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		if last = check(); last == nil {
			return nil
		}
	}
	return last
}

func removeStudioHelpers(ctx context.Context, c *config.Config, old, next generate.StudioPolicy) error {
	for _, name := range old.Helpers() {
		if slices.Contains(next.Helpers(), name) || c.Service(name) != nil {
			continue
		}
		ids, err := run.Output(ctx, "", "docker", "ps", "-aq", "--filter", "label=com.docker.compose.project="+c.Project, "--filter", "label=com.docker.compose.service="+name, "--filter", "label=rihtim.studio=true")
		if err != nil {
			return err
		}
		for _, id := range strings.Fields(ids) {
			if _, err = run.Output(ctx, "", "docker", "rm", "-f", id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Stack) SaveStudio(ctx context.Context, revision int64, policy generate.StudioPolicy) error {
	// Applying takes many docker commands, the rollback included: all on one engine, even when the
	// app is switched to another Docker context meanwhile.
	ctx = run.PinDocker(ctx)
	studioMu.Lock()
	defer studioMu.Unlock()
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	if st.Fresh || c.Gateway.Kind != config.Traefik {
		return errors.New("start the Traefik workspace before applying Studio")
	}
	old, err := generate.ReadStudio(c)
	if err != nil {
		return err
	}
	if old.Revision != revision {
		return errors.New("Studio changed, reload before saving")
	}
	if len(policy.Rules) > 64 {
		return errors.New("too many routes")
	}
	if err = generate.CheckStudio(c, policy); err != nil {
		return err
	}
	if containerOf(ctx, c.Project, c.GatewayName()) == "" {
		return errors.New("start the gateway before applying Studio")
	}
	next := old.Next(policy)
	if err = s.applyStudio(ctx, c, st, next); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second+studioPatience(old.Current))
		defer cancel()
		restore := s.applyStudio(undo, c, st, old)
		clean := removeStudioHelpers(undo, c, policy, old.Current)
		if restore != nil || clean != nil {
			return fmt.Errorf("apply: %w, rollback: %v", err, errors.Join(restore, clean))
		}
		return fmt.Errorf("previous settings restored: %w", err)
	}
	if err = removeStudioHelpers(ctx, c, old.Current, policy); err != nil {
		return fmt.Errorf("settings applied, but an unused Studio helper was not removed; reopen Studio: %w", err)
	}
	return nil
}

// clearStudio takes the rules off a stack that is down: one left on would go on sending requests
// elsewhere after the next start. The routes' volume goes with them, since it holds them as they
// were last written; the switch fills a new one. The rules stay in Studio's history. The access log
// and tracing, which send nothing elsewhere, stay on.
func (s *Stack) clearStudio(ctx context.Context, c *config.Config, st state.State, out io.Writer) error {
	if c.Gateway.Kind != config.Traefik {
		return nil
	}
	store, err := generate.ReadStudio(c)
	if err != nil || len(store.Current.Rules) == 0 {
		// A file that cannot be read has no rule in effect either (prepareStudio says so).
		return nil
	}
	n := len(store.Current.Rules)
	next := store.Current
	next.Rules = nil
	store = store.Next(next)
	if err := writeStudioStore(c, store); err != nil {
		return fmt.Errorf("Traefik Studio's routes are still on: %w", err)
	}
	if _, err := generate.Write(c, st); err != nil {
		return err
	}
	fmt.Fprintf(out, "Traefik Studio: %d routes taken off; its History has them\n", n)
	volumes, err := run.Output(ctx, "", "docker", "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+c.Project, "--filter", "label=com.docker.compose.volume="+generate.RoutesVolume)
	if err != nil {
		return err
	}
	for _, v := range strings.Fields(volumes) {
		if err := docker.RemoveVolume(ctx, v); err != nil {
			fmt.Fprintf(out, "warning: %s is kept until the next start: %v\n", v, err)
		}
	}
	return nil
}

func (s *Stack) StudioEvents(ctx context.Context, clear bool) (string, error) {
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	id := containerOf(ctx, c.Project, generate.StudioAgent)
	if id == "" || c.Service(generate.StudioAgent) != nil {
		return "", errors.New("inspection agent is not running")
	}
	method := "GET"
	if clear {
		method = "DELETE"
	}
	return run.Output(ctx, "", "docker", "exec", id, "node", "-e", "fetch('http://127.0.0.1:8099/',{method:'"+method+"'}).then(r=>r.text()).then(console.log)")
}

func (s *Stack) StudioTracePort(ctx context.Context) (string, error) {
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	id := containerOf(ctx, c.Project, generate.StudioTrace)
	if id == "" || c.Service(generate.StudioTrace) != nil {
		return "", errors.New("Jaeger is not running")
	}
	out, err := run.Output(ctx, "", "docker", "port", id, "16686/tcp")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}
