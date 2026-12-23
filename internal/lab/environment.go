package lab

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

func diagnostics(c *config.Config, p config.Pair) string {
	key := strings.ToUpper(p.Key)
	val := strings.TrimSpace(p.Value)
	if strings.Contains(val, "${") {
		return "possible unresolved variable"
	}
	if key == "PORT" || strings.HasSuffix(key, "_PORT") {
		n, e := strconv.Atoi(val)
		if e != nil || n < 1 || n > 65535 {
			return "expected a TCP/UDP port"
		}
	}
	if strings.HasSuffix(key, "_URL") && (strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://")) {
		u, e := url.Parse(val)
		if e != nil || u.Hostname() == "" {
			return "invalid HTTP URL"
		}
		val = u.Hostname()
	} else if !strings.HasSuffix(key, "_HOST") {
		return ""
	}
	if val == "" {
		return "empty host"
	}
	if val == "localhost" || val == "127.0.0.1" || val == "::1" {
		return "loopback inside container"
	}
	if !strings.ContainsAny(val, ".:/") && c.HostNames()[val] == "" {
		return "host outside known services"
	}
	return ""
}

func comparePairs(c *config.Config, left, right config.Pairs) ([]Variable, error) {
	values := [2]map[string]string{{}, {}}
	keys := map[string]bool{}
	for i, pairs := range []config.Pairs{left, right} {
		for _, p := range pairs {
			if _, ok := values[i][p.Key]; ok {
				return nil, errors.New("duplicate environment key")
			}
			values[i][p.Key] = p.Value
			keys[p.Key] = true
		}
	}
	rows := []Variable{}
	for k := range keys {
		a, x := values[0][k]
		b, y := values[1][k]
		how := "different"
		if !x || !y {
			how = "one side only"
		} else if a == b {
			how = "equal"
		}
		v := Variable{Key: k, Docker: mask(a, x), IDE: mask(b, y), Comparison: how}
		if x {
			v.Warning = diagnostics(c, config.Pair{Key: k, Value: a})
		}
		rows = append(rows, v)
	}
	slices.SortFunc(rows, func(a, b Variable) int { return strings.Compare(a.Key, b.Key) })
	return rows, nil
}

func Compare(ctx context.Context, c *config.Config, st state.State, name, other string, runtime bool) ([]Variable, error) {
	find := func(name string) (config.Pairs, error) {
		for _, s := range c.Services {
			if s.Name == name {
				return s.Env.With(st.Env[name]), nil
			}
		}
		return nil, errors.New("unknown service")
	}
	left, e := find(name)
	if e != nil {
		return nil, e
	}
	if !runtime {
		right, e := find(other)
		if e != nil {
			return nil, e
		}
		return comparePairs(c, left, right)
	}
	d := engine{run.DockerEnv()}
	ids, e := d.query(ctx, "ps", "--no-trunc", "-q", "--filter", "label=com.docker.compose.project="+c.Project, "--filter", "label=com.docker.compose.service="+name)
	if e != nil || len(strings.Fields(ids)) != 1 {
		return nil, errors.New("expected exactly one running container for this service")
	}
	raw, e := d.query(ctx, "inspect", "--format", `{{json .Config.Env}} {{json (index .Config.Labels "com.docker.compose.project.working_dir")}} {{json .State.Status}} {{json (index .Config.Labels "com.docker.compose.oneoff")}}`, ids)
	if e != nil {
		return nil, e
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	var env []string
	var root, status, oneoff string
	if dec.Decode(&env) != nil || dec.Decode(&root) != nil || dec.Decode(&status) != nil || dec.Decode(&oneoff) != nil || status != "running" || strings.EqualFold(oneoff, "true") || filepath.Clean(root) != filepath.Clean(c.Root) {
		return nil, errors.New("container workspace or state mismatch")
	}
	var actual config.Pairs
	for _, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			return nil, errors.New("invalid container environment")
		}
		actual = append(actual, config.Pair{Key: k, Value: v})
	}
	return comparePairs(c, left, actual)
}
