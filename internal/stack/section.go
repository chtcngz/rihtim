package stack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/files"
	"github.com/chtcngz/rihtim/internal/generate"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// ServiceYAML is what a service is written as: its entry in its compose file (a compose workspace)
// and in rihtim.yaml, each editable on its own; and, read-only, what docker compose runs for it.
type ServiceYAML struct {
	Service  string        `json:"service"`
	Sections []YAMLSection `json:"sections"`
	// What docker compose gets for it, read-only; empty before the stack was first generated.
	Compose string `json:"compose"`
}

// YAMLSection is one entry of one file: services.api of docker-compose.yml, say.
type YAMLSection struct {
	// compose: the compose file the service is written in; rihtim: rihtim.yaml.
	ID   string `json:"id"`
	File string `json:"file"` // relative to the workspace
	Path string `json:"path"`
	Text string `json:"text"`
	// Not in the file yet: saving adds it.
	Missing bool `json:"missing"`
}

// sections are where a service is written: its compose file's entry (a compose workspace), then
// its rihtim.yaml entry.
func sections(c *config.Config, name string) ([]YAMLSection, error) {
	var out []YAMLSection
	gateway := name == c.GatewayName() && c.Gateway.Kind != config.NoGateway
	switch {
	case gateway:
		if f := c.ServiceFiles[name]; f != "" {
			out = append(out, YAMLSection{ID: "compose", File: f, Path: "services." + name})
		}
		out = append(out, YAMLSection{ID: "rihtim", File: c.File, Path: "gateway"})
	case name == c.SwitchName():
		out = append(out, YAMLSection{ID: "rihtim", File: c.File, Path: "switch"})
	default:
		svc := c.Service(name)
		if svc == nil {
			return nil, fmt.Errorf("unknown service %q", name)
		}
		if svc.File != "" {
			out = append(out, YAMLSection{ID: "compose", File: svc.File, Path: "services." + svc.Name})
		}
		out = append(out, YAMLSection{ID: "rihtim", File: c.File, Path: "services." + svc.Name})
	}
	return out, nil
}

// YAML is the service's entries, and what docker compose gets for it.
func (s *Stack) YAML(name string) (ServiceYAML, error) {
	c, st, err := s.Load()
	if err != nil {
		return ServiceYAML{}, err
	}
	secs, err := sections(c, name)
	if err != nil {
		return ServiceYAML{}, err
	}
	out, err := entriesOf(c, name, secs)
	if err != nil {
		return out, err
	}
	// Written afresh, so it is what the next start uses.
	if _, err := generate.Write(c, st); err != nil {
		return out, nil
	}
	if c.IsCompose() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		args, err := s.composeArgs(c, st, io.Discard, "config", name)
		if err != nil {
			return out, nil
		}
		cmd := run.Command(ctx, "docker", args...)
		cmd.Dir = c.Root
		cmd.Env = composeEnv(ctx, c)
		data, err := cmd.Output()
		if err == nil {
			out.Compose, _ = config.Section(data, "services", name)
		}
		return out, nil
	}
	if data, err := os.ReadFile(generate.FilesOf(c.HomeDir()).Compose); err == nil {
		service := name
		if secs[0].Path != "services."+name {
			service = c.GatewayName()
		}
		out.Compose, _ = config.Section(data, "services", service)
	}
	return out, nil
}

// Entries is YAML without what docker compose gets: files are read, nothing is run.
func (s *Stack) Entries(name string) (ServiceYAML, error) {
	c, _, err := s.Load()
	if err != nil {
		return ServiceYAML{}, err
	}
	secs, err := sections(c, name)
	if err != nil {
		return ServiceYAML{}, err
	}
	return entriesOf(c, name, secs)
}

func entriesOf(c *config.Config, name string, secs []YAMLSection) (ServiceYAML, error) {
	out := ServiceYAML{Service: name}
	for _, sec := range secs {
		data, err := os.ReadFile(sec.File)
		if err != nil && !(sec.ID == "rihtim" && errors.Is(err, os.ErrNotExist)) {
			return out, err
		}
		path := strings.Split(sec.Path, ".")
		sec.Text, err = config.Section(data, path...)
		if errors.Is(err, config.ErrNoSection) || len(data) == 0 {
			sec.Missing, err = true, nil
			sec.Text = path[len(path)-1] + ":\n"
		}
		if err != nil {
			return out, err
		}
		sec.File = relOf(c.Root, sec.File)
		out.Sections = append(out.Sections, sec)
	}
	return out, nil
}

// SaveYAML puts one of the service's entries back into its file (id: compose or rihtim), once the
// workspace loads with it; check only: it is not kept. The rest of the file stays as it is.
func (s *Stack) SaveYAML(name, id, text string, check bool) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	secs, err := sections(c, name)
	if err != nil {
		return err
	}
	var sec *YAMLSection
	for i := range secs {
		if secs[i].ID == id || (id == "" && i == len(secs)-1) {
			sec = &secs[i]
		}
	}
	if sec == nil {
		return fmt.Errorf("%s has no %s entry", name, id)
	}
	data, err := os.ReadFile(sec.File)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := config.ReplaceSection(data, text, strings.Split(sec.Path, ".")...)
	if err != nil {
		return err
	}
	if sec.ID == "rihtim" {
		if _, err := config.Parse(out, c.FileDir(), c.Vars); err != nil {
			return err
		}
		if check {
			return nil
		}
		return files.Overwrite(sec.File, out, 0o644)
	}
	if !within(c.Root, sec.File) {
		return errOutside(sec.File)
	}
	return replaceChecked(c.FileDir(), sec.File, data, out, check)
}

// CheckYAMLText tells whether text reads as YAML in place of one of the service's entries (id:
// compose or rihtim), with the anchors of its file in reach; quick: docker compose is not asked.
func (s *Stack) CheckYAMLText(name, id, text string) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	secs, err := sections(c, name)
	if err != nil {
		return err
	}
	for _, sec := range secs {
		if sec.ID != id {
			continue
		}
		data, err := os.ReadFile(sec.File)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_, err = config.ReplaceSection(data, text, strings.Split(sec.Path, ".")...)
		return err
	}
	return fmt.Errorf("%s has no %s entry", name, id)
}

// replaceChecked writes a compose file of the workspace and keeps it once docker compose reads the
// project with it (check: puts the old one back either way).
func replaceChecked(root, file string, old, data []byte, check bool) error {
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	if err := files.Overwrite(file, data, info.Mode().Perm()); err != nil {
		return err
	}
	config.ForgetModel()
	_, loadErr := config.Load(root)
	if loadErr != nil || check {
		if err := files.Overwrite(file, old, info.Mode().Perm()); err != nil {
			return err
		}
		config.ForgetModel()
	}
	return loadErr
}

// RecreateGateway writes the gateway's configuration afresh and starts a new gateway container:
// for a change of its static configuration, ports or mounts. Dynamic files apply by themselves.
func (s *Stack) RecreateGateway(ctx context.Context, out io.Writer) error {
	c, st, err := s.Load()
	if err != nil {
		return err
	}
	if c.Gateway.Kind == config.NoGateway {
		return errors.New("this workspace has no gateway")
	}
	return s.compose(ctx, c, st, out, "up", "-d", "--no-deps", "--force-recreate", c.GatewayName())
}

// A router the running Traefik has, from its API (the dashboard's port).
type Router struct {
	Protocol    string   `json:"protocol"` // http, tcp, udp
	Name        string   `json:"name"`
	Rule        string   `json:"rule"`
	Service     string   `json:"service"`
	EntryPoints []string `json:"entryPoints"`
	Middlewares []string `json:"middlewares"`
	Status      string   `json:"status"`
	Provider    string   `json:"provider"`
	Priority    int64    `json:"priority"`
	TLS         bool     `json:"tls"`
	Error       []string `json:"error"`
}

type rawRouter struct {
	Name        string          `json:"name"`
	Rule        string          `json:"rule"`
	Service     string          `json:"service"`
	EntryPoints []string        `json:"entryPoints"`
	Middlewares []string        `json:"middlewares"`
	Status      string          `json:"status"`
	Provider    string          `json:"provider"`
	Priority    int64           `json:"priority"`
	TLS         json.RawMessage `json:"tls"`
	Error       []string        `json:"error"`
}

func decodeRouters(proto string, r io.Reader) ([]Router, error) {
	var raw []rawRouter
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, err
	}
	out := make([]Router, 0, len(raw))
	for _, x := range raw {
		tlsRaw := strings.TrimSpace(string(x.TLS))
		hasTLS := tlsRaw != "" && tlsRaw != "null" && tlsRaw != "false"
		out = append(out, Router{
			Protocol:    proto,
			Name:        x.Name,
			Rule:        x.Rule,
			Service:     x.Service,
			EntryPoints: x.EntryPoints,
			Middlewares: x.Middlewares,
			Status:      x.Status,
			Provider:    x.Provider,
			Priority:    x.Priority,
			TLS:         hasTLS,
			Error:       x.Error,
		})
	}
	return out, nil
}

type EntryPoint struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

type TraefikInfo struct {
	// Off: no dashboard port, the API is not reachable.
	API         bool         `json:"api"`
	Error       string       `json:"error"`
	Version     string       `json:"version"`
	Routers     []Router     `json:"routers"`
	EntryPoints []EntryPoint `json:"entryPoints"`
	// From the workspace, Traefik running or not; the running Traefik's word added.
	Routes       []RouteInfo   `json:"routes"`
	Middlewares  []Middleware  `json:"middlewares"`
	Certificates []Certificate `json:"certificates"`
	Warnings     []string      `json:"warnings"`
}

// Traefik tells what the gateway has: the routes' routers, the project's middlewares and
// certificates (from the workspace), and the running Traefik's routers and entry points.
func (s *Stack) Traefik(ctx context.Context) (TraefikInfo, error) {
	info, err := s.traefik(ctx)
	if err == nil {
		missingMiddlewares(&info)
	}
	return info, err
}

func (s *Stack) traefik(ctx context.Context) (TraefikInfo, error) {
	c, st, err := s.Load()
	if err != nil {
		return TraefikInfo{}, err
	}
	if c.Gateway.Kind != config.Traefik {
		return TraefikInfo{}, errors.New("the gateway is not Traefik")
	}
	var info TraefikInfo
	traefikFiles(c, st, &info)
	if c.Gateway.DashboardPort == 0 {
		return info, nil
	}
	info.API = true
	base := fmt.Sprintf("http://127.0.0.1:%d/api/", c.Gateway.DashboardPort)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	get := func(path string, v any) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", path, resp.Status)
		}
		return json.NewDecoder(resp.Body).Decode(v)
	}
	var version struct{ Version string }
	if err := get("version", &version); err != nil {
		info.Error = i18n.F("Traefik does not answer on its dashboard port: is the stack running? (%s)", i18n.Error(err.Error()))
		return info, nil
	}
	info.Version = version.Version
	for _, proto := range []string{"http", "tcp", "udp"} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+proto+"/routers", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusOK {
			if routers, err := decodeRouters(proto, resp.Body); err == nil {
				info.Routers = append(info.Routers, routers...)
			}
		}
		_ = resp.Body.Close()
	}
	sort.SliceStable(info.Routers, func(i, j int) bool {
		if info.Routers[i].Protocol != info.Routers[j].Protocol {
			return info.Routers[i].Protocol < info.Routers[j].Protocol
		}
		return info.Routers[i].Name < info.Routers[j].Name
	})
	_ = get("entrypoints", &info.EntryPoints)
	var mws []map[string]any
	if get("http/middlewares", &mws) == nil {
		mergeAPIMiddlewares(&info, mws)
	}
	return info, nil
}
