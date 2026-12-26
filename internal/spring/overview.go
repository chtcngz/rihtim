package spring

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/i18n"
)

// Overview is how a service does now. What it does not tell is left out: a nil number, no rows.
type Overview struct {
	Health  string   `json:"health"`  // UP | DOWN | OUT_OF_SERVICE | UNKNOWN | its own; "" when it does not tell
	Slow    bool     `json:"slow"`    // its health did not answer in time: a check in it hangs
	Metrics bool     `json:"metrics"` // it shows them
	Checks  []Check  `json:"checks"`
	Java    string   `json:"java"`
	Started *float64 `json:"started"` // seconds it took

	Heap        *float64 `json:"heap"` // bytes
	HeapMax     *float64 `json:"heapMax"`
	Connections *float64 `json:"connections"` // of the database pools, in use
	Pool        *float64 `json:"pool"`
	Waiting     *float64 `json:"waiting"` // for a connection
	Threads     *float64 `json:"threads"`
	Blocked     *float64 `json:"blocked"`

	Requests []Requests `json:"requests"`
	More     int        `json:"more"` // addresses not read
	Jobs     []Job      `json:"jobs"`
}

// Check is a part of the service's health.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// Requests are those one address answered since the service started.
type Requests struct {
	Method string  `json:"method"`
	URI    string  `json:"uri"`
	Count  float64 `json:"count"`
	Mean   float64 `json:"mean"` // seconds
	Max    float64 `json:"max"`  // of the last minutes: Micrometer forgets older ones
	Errors float64 `json:"errors"`
}

// Job is a scheduled one.
type Job struct {
	Name   string     `json:"name"`
	Cron   string     `json:"cron"`
	Every  int64      `json:"every"` // milliseconds
	Last   *time.Time `json:"last"`
	Status string     `json:"status"` // of the last run: SUCCESS | ERROR | STARTED
	Error  string     `json:"error"`
	Next   *time.Time `json:"next"`
}

// mostAddresses are read of a service: each is some requests to it. Spring Boot itself counts no more.
const mostAddresses = 100

// Overview reads how the service does.
func (m *Manager) Overview(ctx context.Context, key string) (Overview, error) {
	s, ctx, done := m.service(ctx, key)
	defer done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil || s.at == (endpoint{}) {
		return Overview{}, errors.New(i18n.T("The service is not read yet"))
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return s.client.overview(ctx, s.at)
}

func (c *client) overview(ctx context.Context, e endpoint) (Overview, error) {
	o := Overview{Checks: []Check{}, Requests: []Requests{}, Jobs: []Job{}}
	// The answer is also a sign of life: without one the rest is not asked.
	code, body, err := c.call(ctx, e, http.MethodGet, "/metrics", nil)
	if err != nil {
		return o, err
	}
	// Beside the rest: with a database that is gone it may take long, or never come.
	told := make(chan func(), 1)
	go func() {
		_, body, err := c.call(ctx, e, http.MethodGet, "/health", nil)
		told <- func() {
			if o.Slow = err != nil; !o.Slow {
				o.Health, o.Checks = health(body)
			}
		}
	}()
	var all struct{ Names []string }
	if code == http.StatusOK {
		_ = json.Unmarshal(body, &all)
	}
	o.Metrics = len(all.Names) > 0
	value := func(name string, tags ...string) *float64 {
		if !slices.Contains(all.Names, name) {
			return nil
		}
		if m, ok := c.metric(ctx, e, name, tags...); ok {
			return m.get("VALUE")
		}
		return nil
	}
	o.Heap, o.HeapMax = value("jvm.memory.used", "area:heap"), value("jvm.memory.max", "area:heap")
	if o.HeapMax != nil && *o.HeapMax <= 0 { // no limit
		o.HeapMax = nil
	}
	o.Connections, o.Pool = value("hikaricp.connections.active"), value("hikaricp.connections.max")
	o.Waiting = value("hikaricp.connections.pending")
	if o.Pool == nil {
		o.Connections, o.Pool = value("jdbc.connections.active"), value("jdbc.connections.max")
	}
	o.Threads, o.Blocked = value("jvm.threads.live"), value("jvm.threads.states", "state:blocked")
	o.Started = value("application.started.time")
	if slices.Contains(all.Names, "jvm.info") {
		if m, ok := c.metric(ctx, e, "jvm.info"); ok {
			if v := m.tag("version"); len(v) > 0 {
				o.Java = v[0]
			}
		}
	}
	if slices.Contains(all.Names, "http.server.requests") {
		o.Requests, o.More = c.requests(ctx, e)
	}
	if code, body, err = c.call(ctx, e, http.MethodGet, "/scheduledtasks", nil); err == nil && code == http.StatusOK {
		o.Jobs = jobs(body)
	}
	(<-told)()
	return o, ctx.Err()
}

type metric struct {
	BaseUnit     string
	Measurements []struct {
		Statistic string
		Value     float64
	}
	AvailableTags []struct {
		Tag    string
		Values []string
	}
}

func (m metric) get(statistic string) *float64 {
	for _, x := range m.Measurements {
		if x.Statistic == statistic {
			return &x.Value
		}
	}
	return nil
}

func (m metric) tag(name string) []string {
	for _, t := range m.AvailableTags {
		if t.Tag == name {
			return t.Values
		}
	}
	return nil
}

// metric reads one; tags are "name:value". Not found: nothing has these tags.
func (c *client) metric(ctx context.Context, e endpoint, name string, tags ...string) (metric, bool) {
	q := url.Values{}
	for _, t := range tags {
		q.Add("tag", t)
	}
	p := "/metrics/" + name
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	var m metric
	code, body, err := c.call(ctx, e, http.MethodGet, p, nil)
	return m, err == nil && code == http.StatusOK && json.Unmarshal(body, &m) == nil
}

// requests are the addresses with the most first.
func (c *client) requests(ctx context.Context, e endpoint) ([]Requests, int) {
	const name = "http.server.requests"
	out := []Requests{}
	whole, ok := c.metric(ctx, e, name)
	if !ok {
		return out, 0
	}
	// Those of the Actuator are Rıhtım's own, and any monitoring's.
	uris := slices.DeleteFunc(whole.tag("uri"), func(u string) bool { return actuators(e.base, u) })
	slices.Sort(uris)
	more := max(0, len(uris)-mostAddresses)
	for _, uri := range uris[:len(uris)-more] {
		of, ok := c.metric(ctx, e, name, "uri:"+uri)
		if !ok {
			continue
		}
		methods := of.tag("method")
		for _, method := range methods {
			m := of
			if len(methods) > 1 {
				if m, ok = c.metric(ctx, e, name, "uri:"+uri, "method:"+method); !ok {
					continue
				}
			}
			r := Requests{Method: method, URI: uri}
			if n := m.get("COUNT"); n != nil {
				r.Count = *n
			}
			if t := m.get("TOTAL_TIME"); t != nil && r.Count > 0 {
				r.Mean = *t / r.Count
			}
			if x := m.get("MAX"); x != nil {
				r.Max = *x
			}
			for _, outcome := range m.tag("outcome") {
				if outcome != "CLIENT_ERROR" && outcome != "SERVER_ERROR" {
					continue
				}
				if bad, ok := c.metric(ctx, e, name, "uri:"+uri, "method:"+method, "outcome:"+outcome); ok {
					if n := bad.get("COUNT"); n != nil {
						r.Errors += *n
					}
				}
			}
			if r.Count > 0 {
				out = append(out, r)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Requests) int { return cmp.Compare(b.Count, a.Count) })
	return out, more
}

// actuators: the address is one of the Actuator at base. The metrics leave out the context path, which
// base starts with.
func actuators(base, uri string) bool {
	for base != "" {
		if uri == base || strings.HasPrefix(uri, base+"/") {
			return true
		}
		i := strings.Index(base[1:], "/")
		if i < 0 {
			break
		}
		base = base[i+1:]
	}
	return false
}

func health(body []byte) (string, []Check) {
	type part struct {
		Status     string
		Details    map[string]any
		Components map[string]json.RawMessage
	}
	out := []Check{}
	var top part
	if json.Unmarshal(body, &top) != nil {
		return "", out
	}
	var walk func(prefix string, parts map[string]json.RawMessage)
	walk = func(prefix string, parts map[string]json.RawMessage) {
		for name, raw := range parts {
			var p part
			if json.Unmarshal(raw, &p) != nil {
				continue
			}
			if len(p.Components) > 0 { // several databases, say
				walk(prefix+name+"/", p.Components)
				continue
			}
			why, _ := p.Details["error"].(string)
			out = append(out, Check{Name: prefix + name, Status: p.Status, Error: why})
		}
	}
	walk("", top.Components)
	slices.SortFunc(out, func(a, b Check) int { return strings.Compare(a.Name, b.Name) })
	return top.Status, out
}

func jobs(body []byte) []Job {
	type task struct {
		Runnable      struct{ Target string }
		Expression    string
		Interval      int64
		NextExecution *struct{ Time *time.Time }
		LastExecution *struct {
			Status    string
			Time      *time.Time
			Exception *struct{ Message, Type string }
		}
	}
	var raw struct{ Cron, FixedDelay, FixedRate, Custom []task }
	out := []Job{}
	if json.Unmarshal(body, &raw) != nil {
		return out
	}
	for _, t := range slices.Concat(raw.Cron, raw.FixedDelay, raw.FixedRate, raw.Custom) {
		j := Job{Name: t.Runnable.Target, Cron: t.Expression, Every: t.Interval}
		if t.NextExecution != nil {
			j.Next = t.NextExecution.Time
		}
		if l := t.LastExecution; l != nil {
			j.Last, j.Status = l.Time, l.Status
			if l.Exception != nil {
				j.Error = strings.TrimSpace(l.Exception.Type + ": " + l.Exception.Message)
			}
		}
		out = append(out, j)
	}
	slices.SortStableFunc(out, func(a, b Job) int { return strings.Compare(a.Name, b.Name) })
	return out
}
