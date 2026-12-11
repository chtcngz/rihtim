package stack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/generate"
)

// A service's own part of rihtim.yaml, and of the compose file generated from it.
type ServiceYAML struct {
	Service string `json:"service"`
	// The config file's name and the entry in it: services.api, or gateway.
	File    string `json:"file"`
	Path    string `json:"path"`
	Config  string `json:"config"`
	Missing bool   `json:"missing"` // not in the file yet (the gateway's defaults)
	// What docker compose gets for it, read-only; empty before the stack was first generated.
	Compose string `json:"compose"`
}

func sectionPath(c *config.Config, name string) ([]string, error) {
	switch name {
	case Gateway:
		return []string{"gateway"}, nil
	case Switch:
		return []string{"switch"}, nil
	}
	svc := c.Service(name)
	if svc == nil {
		return nil, fmt.Errorf("unknown service %q", name)
	}
	return []string{"services", svc.Name}, nil
}

// YAML is the service's entry of rihtim.yaml, and of the generated compose file.
func (s *Stack) YAML(name string) (ServiceYAML, error) {
	c, st, err := s.Load()
	if err != nil {
		return ServiceYAML{}, err
	}
	path, err := sectionPath(c, name)
	if err != nil {
		return ServiceYAML{}, err
	}
	out := ServiceYAML{Service: name, File: filepath.Base(c.File), Path: strings.Join(path, ".")}
	data, err := os.ReadFile(c.File)
	if err != nil {
		return out, err
	}
	out.Config, err = config.Section(data, path...)
	if errors.Is(err, config.ErrNoSection) {
		out.Missing, err = true, nil
		out.Config = path[len(path)-1] + ":\n"
	}
	if err != nil {
		return out, err
	}
	// Written afresh, so it is what the next start uses.
	if _, err := generate.Write(c, st); err == nil {
		if data, err := os.ReadFile(generate.FilesOf(c.HomeDir()).Compose); err == nil {
			service := name
			if p := path; p[0] == "services" {
				service = p[1]
			}
			out.Compose, _ = config.Section(data, "services", service)
		}
	}
	return out, nil
}

// SaveYAML puts the service's entry back into rihtim.yaml, once the whole file loads with it;
// check only: it is not written.
func (s *Stack) SaveYAML(name, text string, check bool) error {
	c, _, err := s.Load()
	if err != nil {
		return err
	}
	path, err := sectionPath(c, name)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	out, err := config.ReplaceSection(data, text, path...)
	if err != nil {
		return err
	}
	if _, err := config.Parse(out, c.Root, c.Vars); err != nil {
		return err
	}
	if check {
		return nil
	}
	return os.WriteFile(c.File, out, 0o644)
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
	return s.compose(ctx, c, st, out, "up", "-d", "--no-deps", "--force-recreate", Gateway)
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
	c, _, err := s.Load()
	if err != nil {
		return TraefikInfo{}, err
	}
	if c.Gateway.Kind != config.Traefik {
		return TraefikInfo{}, errors.New("the gateway is not Traefik")
	}
	var info TraefikInfo
	traefikFiles(c, &info)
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
		info.Error = "Traefik does not answer on its dashboard port: is the stack running? (" + err.Error() + ")"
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
