package lab

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/state"
)

// The words of a comparison; the window translates them.
const (
	absent, empty, masked       = "absent", "empty", "••••"
	equal, different, oneSided  = "equal", "different", "one side only"
	warnUnresolved, warnPort    = "possible unresolved variable", "expected a TCP/UDP port"
	warnURL, warnEmptyHost      = "invalid HTTP URL", "empty host"
	warnLoopback, warnOtherHost = "loopback inside container", "host outside known services"
)

// reportFile is where a process may write its own environment, for the live comparison.
const reportFile = "/run/rihtim/environment.json"

func mask(value string, present bool) string {
	if !present {
		return absent
	}
	if value == "" {
		return empty
	}
	return masked
}

// diagnostics is a hint on a container's variable; "" when nothing looks wrong.
func diagnostics(hosts map[string]string, key, value string) string {
	key, val := strings.ToUpper(key), strings.TrimSpace(value)
	if strings.Contains(val, "${") {
		return warnUnresolved
	}
	if key == "PORT" || strings.HasSuffix(key, "_PORT") {
		if n, err := strconv.Atoi(val); err != nil || n < 1 || n > 65535 {
			return warnPort
		}
	}
	if strings.HasSuffix(key, "_URL") && (strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://")) {
		u, err := url.Parse(val)
		if err != nil || u.Hostname() == "" {
			return warnURL
		}
		val = u.Hostname()
	} else if !strings.HasSuffix(key, "_HOST") {
		return ""
	}
	switch {
	case val == "":
		return warnEmptyHost
	case val == "localhost" || val == "127.0.0.1" || val == "::1":
		return warnLoopback
	case !strings.ContainsAny(val, ".:/") && hosts[val] == "":
		return warnOtherHost
	}
	return ""
}

// comparePairs compares by key, in key order. Of a key given twice the last counts, as in a
// container.
func comparePairs(hosts map[string]string, left, right config.Pairs) []Variable {
	a, b := valuesOf(left), valuesOf(right)
	rows := make([]Variable, 0, len(a))
	for k, v := range a {
		other, there := b[k]
		how := different
		if !there {
			how = oneSided
		} else if v == other {
			how = equal
		}
		rows = append(rows, Variable{k, mask(v, true), mask(other, there), how, diagnostics(hosts, k, v)})
	}
	for k, v := range b {
		if _, there := a[k]; !there {
			rows = append(rows, Variable{Key: k, Docker: absent, IDE: mask(v, true), Comparison: oneSided})
		}
	}
	slices.SortFunc(rows, func(a, b Variable) int { return strings.Compare(a.Key, b.Key) })
	return rows
}

func valuesOf(pairs config.Pairs) map[string]string {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		out[p.Key] = p.Value
	}
	return out
}

func declared(c *config.Config, st state.State, name string) (config.Pairs, error) {
	for _, s := range c.Services {
		if s.Name == name {
			return s.Env.With(st.Env[name]), nil
		}
	}
	return nil, errors.New(i18n.F("%s is not a service of this workspace", name))
}

// CompareServices compares what two services are configured with.
func CompareServices(c *config.Config, st state.State, name, other string) ([]Variable, error) {
	left, err := declared(c, st, name)
	if err != nil {
		return nil, err
	}
	right, err := declared(c, st, other)
	if err != nil {
		return nil, err
	}
	return comparePairs(c.HostNames(), left, right), nil
}

// CompareContainer compares a service's configuration with what its running container was started
// with. What the image itself sets (PATH, JAVA_HOME…) and nobody configured is left out.
func CompareContainer(ctx context.Context, c *config.Config, st state.State, name string) ([]Variable, error) {
	left, err := declared(c, st, name)
	if err != nil {
		return nil, err
	}
	m, err := running(ctx, c, name)
	if err != nil {
		return nil, err
	}
	configured, image := valuesOf(left), map[string]string{}
	if raw, err := run.Output(ctx, "", "docker", "image", "inspect", "--format", "{{json .Config.Env}}", m.Image); err == nil {
		var env []string
		_ = json.Unmarshal([]byte(raw), &env)
		image = valuesOf(pairsOf(env))
	}
	var actual config.Pairs
	for _, p := range pairsOf(m.Env) {
		_, wanted := configured[p.Key]
		if base, ok := image[p.Key]; wanted || !ok || base != p.Value {
			actual = append(actual, p)
		}
	}
	return comparePairs(c.HostNames(), left, actual), nil
}

func pairsOf(env []string) config.Pairs {
	out := make(config.Pairs, 0, len(env))
	for _, e := range env {
		if k, v, _ := strings.Cut(e, "="); k != "" {
			out = append(out, config.Pair{Key: k, Value: v})
		}
	}
	return out
}

// report is what a process writes to reportFile about itself, at least every 30 seconds: a change
// made after it started is seen nowhere else.
type report struct {
	Service string
	At      time.Time
	Values  map[string]string
	Missing []string
}

const reportLimit = 1 << 20

// CompareReport compares a service's configuration with what its process reports, for the keys it
// reports.
func CompareReport(ctx context.Context, c *config.Config, st state.State, name string) ([]Variable, error) {
	left, err := declared(c, st, name)
	if err != nil {
		return nil, err
	}
	m, err := running(ctx, c, name)
	if err != nil {
		return nil, err
	}
	raw, err := run.Output(ctx, "", "docker", "exec", m.ID, "head", "-c", strconv.Itoa(reportLimit+1), reportFile)
	if err != nil {
		return nil, errors.New(i18n.F("The process writes no report to %s in its container", reportFile))
	}
	r, err := readReport(raw, name, m.Started, time.Now())
	if err != nil {
		return nil, err
	}
	// The process that wrote it is still the one that runs.
	if now, err := running(ctx, c, name); err != nil || now.ID != m.ID || !now.Started.Equal(m.Started) {
		return nil, errors.New(i18n.F("%s was restarted meanwhile, try again", name))
	}
	return compareReport(c.HostNames(), left, r), nil
}

func readReport(raw, name string, started, now time.Time) (report, error) {
	var r report
	switch err := json.Unmarshal([]byte(raw), &r); {
	case len(raw) > reportLimit:
		return r, errors.New(i18n.T("The process's report is larger than 1 MiB"))
	case err != nil || r.Values == nil:
		return r, errors.New(i18n.T("The process's report is not in the expected form"))
	case r.Service != name:
		return r, errors.New(i18n.F("The process's report is for another service: %s", r.Service))
	case r.At.Before(started) || now.Sub(r.At) > 30*time.Second:
		return r, errors.New(i18n.T("The process's report is out of date"))
	case r.At.Sub(now) > 2*time.Second:
		return r, errors.New(i18n.T("The process's report is dated in the future"))
	}
	return r, nil
}

func compareReport(hosts map[string]string, left config.Pairs, r report) []Variable {
	configured := valuesOf(left)
	var ours, actual config.Pairs
	take := func(key string) {
		if v, ok := configured[key]; ok {
			ours = append(ours, config.Pair{Key: key, Value: v})
		}
	}
	for k, v := range r.Values {
		actual = append(actual, config.Pair{Key: k, Value: v})
		take(k)
	}
	var nowhere []Variable
	for _, k := range r.Missing {
		if _, ok := r.Values[k]; ok {
			continue
		}
		if _, ok := configured[k]; ok {
			take(k)
		} else {
			nowhere = append(nowhere, Variable{Key: k, Docker: absent, IDE: absent, Comparison: equal})
		}
	}
	rows := append(comparePairs(hosts, ours, actual), nowhere...)
	slices.SortFunc(rows, func(a, b Variable) int { return strings.Compare(a.Key, b.Key) })
	return rows
}
