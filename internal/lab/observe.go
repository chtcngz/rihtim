package lab

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
)

// member is a running container of a service.
type member struct {
	ID, Name, Image string
	Started         time.Time
	Env             []string
	Shared          bool              // its network is the host's or another container's
	IP              map[string]string // by network id
}

// Observation is an open TCP connection from one service to another.
type Observation struct {
	Source, Target string
	Port           int
}

// members are the running containers of the workspace's services, in the order of their ids. A
// container that is paused or restarts in a loop is not one of them.
func members(ctx context.Context, c *config.Config) ([]member, error) {
	ids, err := run.Output(ctx, "", "docker", "ps", "-q", "--no-trunc", "--filter", "status=running",
		"--filter", "label=com.docker.compose.project="+c.Project)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ids) == "" {
		return nil, nil
	}
	raw, err := run.Output(ctx, "", "docker", append([]string{"inspect", "--type", "container"}, strings.Fields(ids)...)...)
	if err != nil {
		return nil, err
	}
	return readMembers(raw, c)
}

func readMembers(raw string, c *config.Config) ([]member, error) {
	var list []struct {
		ID, Image string
		State     struct {
			Status    string
			StartedAt time.Time
		}
		Config struct {
			Env    []string
			Labels map[string]string
		}
		HostConfig      struct{ NetworkMode string }
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress, NetworkID string }
		}
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	var out []member
	for _, x := range list {
		name := x.Config.Labels["com.docker.compose.service"]
		known := slices.ContainsFunc(c.Services, func(s *config.Service) bool { return s.Name == name })
		if !known || x.State.Status != "running" || strings.EqualFold(x.Config.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		mode := x.HostConfig.NetworkMode
		m := member{ID: x.ID, Name: name, Image: x.Image, Started: x.State.StartedAt, Env: x.Config.Env, IP: map[string]string{},
			Shared: mode == "host" || strings.HasPrefix(mode, "container:")}
		for _, n := range x.NetworkSettings.Networks {
			if n.IPAddress != "" && n.NetworkID != "" && !m.Shared {
				m.IP[n.NetworkID] = n.IPAddress
			}
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b member) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// only is the one container of a service.
func only(ms []member, name string) (member, error) {
	var found []member
	for _, m := range ms {
		if m.Name == name {
			found = append(found, m)
		}
	}
	switch len(found) {
	case 0:
		return member{}, errors.New(i18n.F("%s has no running container", name))
	case 1:
		return found[0], nil
	}
	return member{}, errors.New(i18n.F("%s runs in several containers, this works with one", name))
}

func running(ctx context.Context, c *config.Config, name string) (member, error) {
	ms, err := members(ctx, c)
	if err != nil {
		return member{}, err
	}
	return only(ms, name)
}

// endpoint reads an address as /proc/net/tcp writes it: hex, each 4 bytes in the machine's order.
func endpoint(raw string) (netip.AddrPort, bool) {
	ip, port, ok := strings.Cut(raw, ":")
	if !ok || len(ip) != 8 && len(ip) != 32 {
		return netip.AddrPort{}, false
	}
	b, err := hex.DecodeString(ip)
	if err != nil {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	a, ok := netip.AddrFromSlice(b)
	p, err := strconv.ParseUint(port, 16, 16)
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), ok && err == nil
}

// connections are those m opened to another member, from its /proc/net/tcp. One at a port it
// listens on was opened by the other side.
func connections(table string, m member, ms []member) []Observation {
	const listening, established = "0A", "01"
	listeners := map[uint16]bool{}
	lines := strings.Split(table, "\n")
	for _, line := range lines {
		if f := strings.Fields(line); len(f) > 3 && f[3] == listening {
			if local, ok := endpoint(f[1]); ok {
				listeners[local.Port()] = true
			}
		}
	}
	type address struct{ network, ip string }
	peers := map[address]string{}
	for _, p := range ms {
		if p.ID == m.ID {
			continue
		}
		for network, ip := range p.IP {
			peers[address{network, ip}] = p.Name
		}
	}
	out := []Observation{}
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != established {
			continue
		}
		local, ok := endpoint(f[1])
		remote, ok2 := endpoint(f[2])
		if !ok || !ok2 || listeners[local.Port()] {
			continue
		}
		for network, ip := range m.IP {
			target := peers[address{network, remote.Addr().String()}]
			o := Observation{m.Name, target, int(remote.Port())}
			if local.Addr().String() == ip && target != "" && target != m.Name && !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
	}
	return out
}

// Observe samples once the TCP connections a service's container has open to the others.
func Observe(ctx context.Context, c *config.Config, source string) ([]Observation, error) {
	ms, err := members(ctx, c)
	if err != nil {
		return nil, err
	}
	m, err := only(ms, source)
	if err != nil {
		return nil, err
	}
	if m.Shared {
		return nil, errors.New(i18n.F("%s has no network of its own, its connections cannot be told apart", source))
	}
	table, err := run.Output(ctx, "", "docker", "exec", m.ID, "cat", "/proc/net/tcp")
	if err != nil {
		return nil, errors.New(i18n.F("The connections of %s cannot be read: its image has no cat command, or it is not a Linux container", source))
	}
	// IPv4 connections of a dual-stack socket are listed here. There is no such file without IPv6.
	if more, err := run.Output(ctx, "", "docker", "exec", m.ID, "cat", "/proc/net/tcp6"); err == nil {
		table += "\n" + more
	}
	// An address may have gone to another container meanwhile.
	if after, err := members(ctx, c); err != nil || !reflect.DeepEqual(ms, after) {
		return nil, errors.New(i18n.T("Containers were started or stopped meanwhile, try again"))
	}
	return connections(table, m, ms), nil
}
