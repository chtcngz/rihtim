package lab

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

type member struct {
	ID, Name, Started string
	IP                map[string]string
}
type Observation struct {
	Source, Target string
	Port           int
}

func (d engine) members(ctx context.Context, c *config.Config) ([]member, error) {
	ids, e := d.query(ctx, "ps", "-q", "--no-trunc", "--filter", "label=com.docker.compose.project="+c.Project)
	if e != nil || ids == "" {
		return nil, errors.New("no running project containers")
	}
	raw, e := d.query(ctx, append([]string{"inspect", "--format", `{{json .Id}} {{json .Config.Labels}} {{json .NetworkSettings.Networks}} {{json .State.StartedAt}} {{json .State.Status}} {{json .HostConfig.NetworkMode}}`}, strings.Fields(ids)...)...)
	if e != nil {
		return nil, e
	}
	var out []member
	dec := json.NewDecoder(strings.NewReader(raw))
	for _, id := range strings.Fields(ids) {
		var m member
		var status, mode string
		var labels map[string]string
		var nets map[string]struct{ IPAddress, NetworkID string }
		if dec.Decode(&m.ID) != nil || dec.Decode(&labels) != nil || dec.Decode(&nets) != nil || dec.Decode(&m.Started) != nil || dec.Decode(&status) != nil || dec.Decode(&mode) != nil || m.ID != id || status != "running" || filepath.Clean(labels["com.docker.compose.project.working_dir"]) != filepath.Clean(c.Root) {
			return nil, errors.New("container or workspace changed")
		}
		if strings.EqualFold(labels["com.docker.compose.oneoff"], "true") || mode == "host" || strings.HasPrefix(mode, "container:") {
			continue
		}
		m.Name = labels["com.docker.compose.service"]
		if svc := c.Service(m.Name); svc == nil || svc.Name != m.Name {
			continue
		}
		m.IP = map[string]string{}
		for _, n := range nets {
			if n.IPAddress != "" && n.NetworkID != "" {
				m.IP[n.NetworkID] = n.IPAddress
			}
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b member) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func unique(ms []member, name string) (member, error) {
	var found member
	for _, m := range ms {
		if m.Name == name {
			if found.ID != "" {
				return member{}, errors.New("multiple replicas")
			}
			found = m
		}
	}
	if found.ID == "" {
		return member{}, errors.New("service is not running in an independent container")
	}
	return found, nil
}

func endpoint(raw string) (netip.AddrPort, bool) {
	ip, port, ok := strings.Cut(raw, ":")
	if !ok || len(ip) != 8 && len(ip) != 32 {
		return netip.AddrPort{}, false
	}
	b, e := hex.DecodeString(ip)
	if e != nil {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	a, ok := netip.AddrFromSlice(b)
	p, e := strconv.ParseUint(port, 16, 16)
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), ok && e == nil
}

func connections(data string, m member, ms []member) []Observation {
	listeners := map[uint16]bool{}
	lines := strings.Split(data, "\n")
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) > 3 && f[3] == "0A" {
			if local, ok := endpoint(f[1]); ok {
				listeners[local.Port()] = true
			}
		}
	}
	seen := map[Observation]bool{}
	var result []Observation
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "01" {
			continue
		}
		local, ok := endpoint(f[1])
		if !ok || listeners[local.Port()] {
			continue
		}
		remote, ok := endpoint(f[2])
		if !ok {
			continue
		}
		for network, ip := range m.IP {
			if local.Addr().String() != ip {
				continue
			}
			for _, peer := range ms {
				if peer.ID == m.ID || peer.IP[network] != remote.Addr().String() {
					continue
				}
				o := Observation{m.Name, peer.Name, int(remote.Port())}
				if !seen[o] {
					seen[o] = true
					result = append(result, o)
				}
			}
		}
	}
	return result
}

func Observe(ctx context.Context, c *config.Config, source string) ([]Observation, error) {
	d := engine{run.DockerEnv()}
	ms, e := d.members(ctx, c)
	if e != nil {
		return nil, e
	}
	m, e := unique(ms, source)
	if e != nil {
		return nil, e
	}
	raw, e := d.query(ctx, "exec", m.ID, "cat", "/proc/net/tcp")
	if e != nil {
		return nil, errors.New("container needs readable Linux TCP tables and cat")
	}
	if extra, err := d.query(ctx, "exec", m.ID, "cat", "/proc/net/tcp6"); err == nil {
		raw += "\n" + extra
	}
	after, e := d.members(ctx, c)
	if e != nil || !reflect.DeepEqual(ms, after) {
		return nil, errors.New("network changed during observation")
	}
	return connections(raw, m, ms), nil
}

// A cooperating process publishes a fresh JSON snapshot on a container-local file.
// /proc/PID/environ does not reliably reflect changes made after exec.
func Report(ctx context.Context, c *config.Config, st state.State, name string) ([]Variable, error) {
	d := engine{run.DockerEnv()}
	ms, e := d.members(ctx, c)
	if e != nil {
		return nil, e
	}
	m, e := unique(ms, name)
	if e != nil {
		return nil, e
	}
	raw, e := d.query(ctx, "exec", m.ID, "head", "-c", "1048577", "/run/rihtim/environment.json")
	if e != nil || len(raw) > 1<<20 {
		return nil, errors.New("no process report at /run/rihtim/environment.json")
	}
	var report struct {
		Service string
		At      time.Time
		Values  map[string]string
		Missing []string
	}
	start, e := time.Parse(time.RFC3339Nano, m.Started)
	if e != nil || json.Unmarshal([]byte(raw), &report) != nil || report.Service != name || report.At.Before(start) || time.Since(report.At) > 30*time.Second || time.Until(report.At) > 2*time.Second || report.Values == nil {
		return nil, errors.New("invalid, stale or mismatched process report")
	}
	after, e := d.members(ctx, c)
	if e != nil {
		return nil, e
	}
	current, e := unique(after, name)
	if e != nil || current.ID != m.ID || current.Started != m.Started {
		return nil, errors.New("process restarted")
	}
	var actual, declared config.Pairs
	for k, v := range report.Values {
		if k == "" || strings.ContainsAny(k, "=\r\n") {
			return nil, errors.New("invalid reported key")
		}
		actual = append(actual, config.Pair{Key: k, Value: v})
	}
	missing := map[string]bool{}
	for _, key := range report.Missing {
		if _, ok := report.Values[key]; ok || missing[key] || key == "" || strings.ContainsAny(key, "=\r\n") {
			return nil, errors.New("invalid missing report key")
		}
		missing[key] = true
	}
	for _, p := range c.Service(name).Env.With(st.Env[name]) {
		if _, ok := report.Values[p.Key]; ok || missing[p.Key] {
			declared = append(declared, p)
			delete(missing, p.Key)
		}
	}
	rows, e := comparePairs(c, declared, actual)
	if e != nil {
		return nil, e
	}
	for key := range missing {
		rows = append(rows, Variable{Key: key, Docker: "absent", IDE: "absent", Comparison: "equal"})
	}
	slices.SortFunc(rows, func(a, b Variable) int { return strings.Compare(a.Key, b.Key) })
	return rows, nil
}
