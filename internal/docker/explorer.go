package docker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// What the service explorers (internal/explorer) need of the engine: a container's full settings,
// an image loaded from an archive, and Rıhtım's own helper containers, made, found and removed.

// InternalLabel marked the service explorers' containers of versions up to 0.37. Those versions remove
// every container that carries it when they start, another running Rıhtım's too: the explorers have
// HelperLabel instead (explorerHelper), which they leave out of their lists but do not remove.
const InternalLabel = "com.rihtim.internal"

// explorerHelper is HelperLabel's value on a service explorer's container: left out of every list,
// and removed at the next start where a crashed run left it behind.
const explorerHelper = "explorer"

// isInternal tells whether a container is one of Rıhtım's own (left out of the lists).
func isInternal(labels map[string]string) bool {
	return labels[HelperLabel] != "" || labels[InternalLabel] == "true"
}

// explorerDetector names the service explorer a listed container can open ("": none); set by the
// desktop app (explorer.Manager), so that this package needs not know the explorers.
var explorerDetector func(Container) string

// SetExplorerDetector sets what names a listed container's explorer (Container.ExplorerType).
func SetExplorerDetector(fn func(Container) string) { explorerDetector = fn }

func detectExplorer(c Container) string {
	if explorerDetector == nil || c.State != "running" {
		return ""
	}
	return explorerDetector(c)
}

// ContainerDetails is what a container runs and where it is reached: its image, environment,
// command line, exposed ports and the networks it is on.
type ContainerDetails struct {
	ID          string
	Name        string
	Image       string
	ImageID     string
	Running     bool
	Started     time.Time
	Restarts    int
	Env         map[string]string
	Entrypoint  []string
	Cmd         []string
	WorkDir     string
	Healthcheck []string // the command that checks it, the image's or the compose file's
	Labels      map[string]string
	ExposedPort []int // the container's own ports (tcp)
	NetworkMode string
	Networks    map[string]NetworkEndpoint
	Mounts      []string // where volumes and folders are mounted in it
	// Auth is the login found for the service it runs (internal/explorer); nil: its own settings say.
	Auth *ServiceLogin
}

// ServiceLogin is a login to the service a container runs.
type ServiceLogin struct{ User, Password string }

// String and GoString keep the login out of logs and messages.
func (ServiceLogin) String() string   { return "[login]" }
func (ServiceLogin) GoString() string { return "[login]" }

// NetworkEndpoint is a container on a network: its address and the names it answers to there.
type NetworkEndpoint struct {
	IP      string
	Aliases []string
}

// ContainerDetailsAPI inspects a container for what runs in it (GET /containers/{id}/json).
func (c *Client) ContainerDetailsAPI(ctx context.Context, id string) (ContainerDetails, error) {
	var raw struct {
		ID           string `json:"Id"`
		Image        string `json:"Image"`
		RestartCount int
		Name         string `json:"Name"`
		Config       struct {
			Image        string   `json:"Image"`
			Env          []string `json:"Env"`
			Entrypoint   []string `json:"Entrypoint"`
			Cmd          []string `json:"Cmd"`
			WorkingDir   string   `json:"WorkingDir"`
			Healthcheck  *struct{ Test []string }
			Labels       map[string]string   `json:"Labels"`
			ExposedPorts map[string]struct{} `json:"ExposedPorts"`
		} `json:"Config"`
		State struct {
			Running   bool      `json:"Running"`
			StartedAt time.Time `json:"StartedAt"`
		} `json:"State"`
		HostConfig struct {
			NetworkMode string `json:"NetworkMode"`
		} `json:"HostConfig"`
		Mounts []struct {
			Destination string `json:"Destination"`
		} `json:"Mounts"`
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress string   `json:"IPAddress"`
				Aliases   []string `json:"Aliases"`
				DNSNames  []string `json:"DNSNames"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, &raw); err != nil {
		return ContainerDetails{}, err
	}
	d := ContainerDetails{
		ID:          raw.ID,
		Name:        strings.TrimPrefix(raw.Name, "/"),
		Image:       raw.Config.Image,
		ImageID:     raw.Image,
		Running:     raw.State.Running,
		Started:     raw.State.StartedAt,
		Restarts:    raw.RestartCount,
		Env:         map[string]string{},
		Entrypoint:  raw.Config.Entrypoint,
		Cmd:         raw.Config.Cmd,
		WorkDir:     raw.Config.WorkingDir,
		Labels:      raw.Config.Labels,
		NetworkMode: raw.HostConfig.NetworkMode,
		Networks:    map[string]NetworkEndpoint{},
	}
	if h := raw.Config.Healthcheck; h != nil {
		d.Healthcheck = h.Test
	}
	for _, m := range raw.Mounts {
		d.Mounts = append(d.Mounts, m.Destination)
	}
	for _, kv := range raw.Config.Env {
		k, v, _ := strings.Cut(kv, "=")
		d.Env[k] = v
	}
	for key := range raw.Config.ExposedPorts {
		p, proto, _ := strings.Cut(key, "/")
		if proto != "" && proto != "tcp" {
			continue
		}
		if n, err := strconv.Atoi(p); err == nil {
			d.ExposedPort = append(d.ExposedPort, n)
		}
	}
	for name, ep := range raw.NetworkSettings.Networks {
		aliases := append([]string{}, ep.Aliases...)
		aliases = append(aliases, ep.DNSNames...)
		d.Networks[name] = NetworkEndpoint{IP: ep.IPAddress, Aliases: aliases}
	}
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	return d, nil
}

// ImageExists tells whether the engine has the image (name:tag or id).
func (c *Client) ImageExists(ctx context.Context, ref string) bool {
	return c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil) == nil
}

// ImageLoad loads an image archive (docker save's tar, gzip-compressed or not) into the engine as
// it is read: the archive is streamed to the engine, never held in memory. It returns the images
// the engine says it loaded.
func (c *Client) ImageLoad(ctx context.Context, archive io.Reader) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/images/load?quiet=1", archive)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, errors.New(refusal(http.MethodPost, "/images/load", resp, data))
	}
	var loaded []string
	dec := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return loaded, nil
			}
			return loaded, err
		}
		if msg.Error != "" {
			return loaded, errors.New(msg.Error)
		}
		for _, line := range strings.Split(msg.Stream, "\n") {
			for _, prefix := range []string{"Loaded image: ", "Loaded image ID: "} {
				if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
					loaded = append(loaded, strings.TrimSpace(rest))
				}
			}
		}
	}
}

// HelperSpec is a helper container to run: its image and settings, the network it joins and the
// one port of it published on the engine's loopback, on a port the engine picks.
type HelperSpec struct {
	Name       string
	Image      string
	Env        []string
	Cmd        []string
	Labels     map[string]string
	Network    string
	ExtraHosts []string // more names it knows ("host.docker.internal:host-gateway")
	Memory     int64    // bytes, 0: no limit
	NanoCPUs   int64    // billionths of a CPU, 0: no limit
	Port       string   // the container's port published on 127.0.0.1 ("8080")
}

// RunHelper creates and starts a helper container. It is removed by the engine once it stops
// (AutoRemove), carries HelperLabel, and its port is published on 127.0.0.1 only: never 0.0.0.0.
func (c *Client) RunHelper(ctx context.Context, spec HelperSpec) (string, error) {
	labels := map[string]string{HelperLabel: explorerHelper}
	for k, v := range spec.Labels {
		labels[k] = v
	}
	port := spec.Port + "/tcp"
	body := map[string]any{
		"Image":        spec.Image,
		"Env":          spec.Env,
		"Labels":       labels,
		"ExposedPorts": map[string]any{port: map[string]any{}},
		"HostConfig": map[string]any{
			"AutoRemove":   true,
			"NetworkMode":  spec.Network,
			"PortBindings": map[string]any{port: []map[string]string{{"HostIp": "127.0.0.1", "HostPort": ""}}},
			"LogConfig":    map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "5m", "max-file": "1"}},
		},
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{spec.Network: map[string]any{}},
		},
	}
	host := body["HostConfig"].(map[string]any)
	if spec.Memory > 0 {
		host["Memory"] = spec.Memory
	}
	if hosts := c.extraHosts(ctx, spec.ExtraHosts); len(hosts) > 0 {
		host["ExtraHosts"] = hosts
	}
	if spec.NanoCPUs > 0 {
		host["NanoCpus"] = spec.NanoCPUs
	}
	if len(spec.Cmd) > 0 {
		body["Cmd"] = spec.Cmd
	}
	path := "/containers/create"
	if spec.Name != "" {
		path += "?name=" + url.QueryEscape(spec.Name)
	}
	var created struct {
		ID string `json:"Id"`
	}
	// The engine finishes a create whose caller has gone, and only its answer
	// names the container. Wait for it, so that a tool closed meanwhile is
	// removed: the start below fails on the ended ctx.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if err := c.DoJSON(cctx, http.MethodPost, path, body, &created); err != nil {
		return "", err
	}
	if err := c.DoJSON(ctx, http.MethodPost, "/containers/"+created.ID+"/start", nil, nil); err != nil {
		c.RemoveHelper(context.Background(), created.ID)
		return "", err
	}
	return created.ID, nil
}

// HelperHostPort is the port on 127.0.0.1 the engine published the helper's port on.
func (c *Client) HelperHostPort(ctx context.Context, id, port string) (int, error) {
	var raw struct {
		NetworkSettings struct {
			Ports map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"Ports"`
		} `json:"NetworkSettings"`
	}
	for i := 0; i < 20; i++ {
		if err := c.DoJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, &raw); err != nil {
			return 0, err
		}
		for _, b := range raw.NetworkSettings.Ports[port+"/tcp"] {
			if n, err := strconv.Atoi(b.HostPort); err == nil && n > 0 && (b.HostIP == "127.0.0.1" || b.HostIP == "") {
				if c.OverSSH() { // published there: brought here, on a port that is free
					return c.Forward(0, "127.0.0.1:"+b.HostPort)
				}
				return n, nil
			}
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return 0, fmt.Errorf("the engine published no port for %s", port)
}

// RemoveHelper stops and removes a helper container (an AutoRemove one goes once stopped; a
// forced remove makes sure it does).
func (c *Client) RemoveHelper(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_ = c.DoJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop?t=3", nil, nil)
	_ = c.DoJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id)+"?force=1&v=1", nil, nil)
}

// InternalContainers are the ids of the service explorers' containers, running or not: this
// version's and those of versions that marked them with InternalLabel.
func (c *Client) InternalContainers(ctx context.Context) ([]string, error) {
	ids := []string{}
	for _, label := range []string{HelperLabel + "=" + explorerHelper, InternalLabel + "=true"} { // the engine's label filters are all to hold
		filters, _ := json.Marshal(map[string][]string{"label": {label}})
		var raw []struct {
			ID string `json:"Id"`
		}
		if err := c.DoJSON(ctx, http.MethodGet, "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), nil, &raw); err != nil {
			return nil, err
		}
		for _, r := range raw {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

// ImageTags are the repository's tags the engine has, as "repo:tag".
func (c *Client) ImageTags(ctx context.Context, repo string) ([]string, error) {
	filters, _ := json.Marshal(map[string][]string{"reference": {repo}})
	var raw []struct{ RepoTags []string }
	if err := c.DoJSON(ctx, http.MethodGet, "/images/json?filters="+url.QueryEscape(string(filters)), nil, &raw); err != nil {
		return nil, err
	}
	var tags []string
	for _, img := range raw {
		for _, tag := range img.RepoTags {
			if strings.HasPrefix(tag, repo+":") {
				tags = append(tags, tag)
			}
		}
	}
	return tags, nil
}

// HelperLogs follows a helper's output (stdout and stderr, demultiplexed) until it stops or ctx
// ends: read while it starts, so that why it stopped is known even once AutoRemove took it.
func (c *Client) HelperLogs(ctx context.Context, id string) (io.ReadCloser, error) {
	resp, err := c.DoRaw(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs?follow=1&stdout=1&stderr=1", nil)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		defer resp.Body.Close()
		hdr := make([]byte, 8)
		for {
			if _, err := io.ReadFull(resp.Body, hdr); err != nil {
				pw.CloseWithError(err)
				return
			}
			n := int64(binary.BigEndian.Uint32(hdr[4:8]))
			if _, err := io.CopyN(pw, resp.Body, n); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	return pr, nil
}

// ImageSize is the size of an image the engine has (0, false: it has not).
func (c *Client) ImageSize(ctx context.Context, ref string) (int64, bool) {
	var raw struct {
		Size int64 `json:"Size"`
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/json", nil, &raw); err != nil {
		return 0, false
	}
	return raw.Size, true
}

// ImageInfo is what an image says of itself.
type ImageInfo struct {
	ID      string
	Version string   // its org.opencontainers.image.version label
	Tags    []string // the names it has
	Digests []string // the digests it was pulled by (repo@sha256:…)
}

// ImageInfoAPI inspects an image.
func (c *Client) ImageInfoAPI(ctx context.Context, ref string) (ImageInfo, error) {
	var raw struct {
		ID          string `json:"Id"`
		RepoTags    []string
		RepoDigests []string
		Config      struct{ Labels map[string]string }
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/json", nil, &raw); err != nil {
		return ImageInfo{}, err
	}
	return ImageInfo{ID: raw.ID, Version: raw.Config.Labels["org.opencontainers.image.version"], Tags: raw.RepoTags, Digests: raw.RepoDigests}, nil
}

// ExplorerIPs are the addresses of the running service explorers on Docker's networks: the lists leave
// those containers out.
func (c *Client) ExplorerIPs(ctx context.Context) ([]string, error) {
	filters, _ := json.Marshal(map[string][]string{"label": {HelperLabel + "=" + explorerHelper}})
	var raw []struct {
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress string }
		}
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/containers/json?filters="+url.QueryEscape(string(filters)), nil, &raw); err != nil {
		return nil, err
	}
	var ips []string
	for _, r := range raw {
		for _, n := range r.NetworkSettings.Networks {
			if n.IPAddress != "" {
				ips = append(ips, n.IPAddress)
			}
		}
	}
	return ips, nil
}
